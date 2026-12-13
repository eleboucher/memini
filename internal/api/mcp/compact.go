package mcp

import (
	"fmt"
	"strings"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eleboucher/memini/internal/memory"
)

// Compact text (WithCompactText). Every tool result carries the structured
// output twice: as structuredContent and, because the handlers set no content
// of their own, as the SDK's JSON serialization of it in a text block. With
// the option on, the read tools that return lists of memories put a plain-text
// rendering in that text block instead; structuredContent is untouched.
//
// A host may show the model only one of the two, so the text has to stand on
// its own: it carries every full id (mutations reject prefixes), the namespace
// and from of anything outside the session's own namespace, the degraded and
// omitted notices, and the handoff pointers with author_is_caller. What it
// leaves out is what an agent rarely acts on: content hashes, levels,
// confidence, access counts and JSON punctuation.
//
// Stored text is caller-supplied, so it must not be able to pass for the
// renderer's own lines: an item line starts at column 0 with "- id=", and a
// handoff line carries author_is_caller. Every one-line field is flattened
// (oneLine) and every line of content is indented (body), so nothing a memory
// contains can start a line at column 0. Within an item's first line the
// fields the server vouches for come before any the writer supplied.

// compact returns the tool result carrying render's text, or nil (the SDK's
// JSON text) when compact text is off.
func (t *tools) compact(render func(b *strings.Builder)) *mcpsdk.CallToolResult {
	if !t.compactText {
		return nil
	}
	var b strings.Builder
	render(&b)
	return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{
		&mcpsdk.TextContent{Text: strings.TrimRight(b.String(), "\n")},
	}}
}

// oneLine collapses s onto a single line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// body indents every line of s, so stored text never reaches column 0.
func body(s string) string {
	return "  " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n  ")
}

// date shortens an RFC3339 timestamp to its day.
func date(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

func kv(b *strings.Builder, key, value string) {
	if value = oneLine(value); value != "" {
		fmt.Fprintf(b, " %s=%s", key, value)
	}
}

func writeNotices(b *strings.Builder, omitted int, what, degraded, note string) {
	if omitted > 0 {
		fmt.Fprintf(b, "omitted: %d %s\n", omitted, what)
	}
	if degraded != "" {
		fmt.Fprintf(b, "degraded: %s\n", oneLine(degraded))
	}
	if note != "" {
		fmt.Fprintf(b, "note: %s\n", oneLine(note))
	}
}

// writeVerdict renders the latest validation verdict, and the day of a
// confirmation while the confirmed text is still current. Both are server
// values, so they belong with the vouched-for fields of an item's first line.
func writeVerdict(b *strings.Builder, validation, validatedAt string) {
	kv(b, "validation", validation)
	kv(b, "validated", date(validatedAt))
}

// writeCitations renders the code locations a memory cites on an indented
// line of their own: path, line range and symbol, without the quote.
func writeCitations(b *strings.Builder, cs []memory.Citation) {
	if len(cs) == 0 {
		return
	}
	parts := make([]string, len(cs))
	for i, c := range cs {
		p := c.Path
		switch {
		case c.LineStart > 0 && c.LineEnd > c.LineStart:
			p += fmt.Sprintf(":%d-%d", c.LineStart, c.LineEnd)
		case c.LineStart > 0:
			p += fmt.Sprintf(":%d", c.LineStart)
		}
		if c.Symbol != "" {
			p += " (" + c.Symbol + ")"
		}
		parts[i] = p
	}
	fmt.Fprintf(b, "\n  cites: %s", oneLine(strings.Join(parts, "; ")))
}

func writeRecallItem(b *strings.Builder, it recallItem, withScore bool) {
	fmt.Fprintf(b, "- id=%s tier=%s created=%s", oneLine(it.ID), it.Tier, date(it.CreatedAt))
	if withScore {
		fmt.Fprintf(b, " score=%.2f", it.Score)
	}
	writeVerdict(b, it.Validation, it.ValidatedAt)
	if it.Authorship != "" && it.Authorship != string(memory.AuthorshipAgent) {
		// Only the less-trusted values are worth the tokens: agent is the default.
		kv(b, "authorship", it.Authorship)
	}
	if it.From != "" {
		// Outside the session's namespace: the namespace is what
		// memory_get/update/forget need to address it.
		kv(b, "namespace", it.Namespace)
		kv(b, "from", it.From)
	}
	if it.ContentTruncated {
		b.WriteString(" truncated")
	}
	if it.RerankTruncated {
		// The reranker judged a prefix, so the rank may not reflect the whole text.
		b.WriteString(" rerank_truncated")
	}
	kv(b, "tags", strings.Join(it.Tags, ",")) // caller-supplied, so last
	writeCitations(b, it.Citations)
	fmt.Fprintf(b, "\n%s\n", body(it.Content))
}

func compactRecall(b *strings.Builder, out recallResult) {
	fmt.Fprintf(b, "%d memories\n", len(out.Results))
	writeNotices(b, out.Omitted, "lower-ranked results dropped by the token budget", out.Degraded, out.Note)
	for _, it := range out.Results {
		writeRecallItem(b, it, true)
	}
}

func compactBriefing(b *strings.Builder, out briefingResult) {
	if out.ScopeHeader != "" {
		b.WriteString(oneLine(out.ScopeHeader) + "\n")
	} else {
		fmt.Fprintf(b, "Scope: %s\n", oneLine(out.Namespace))
	}
	writeNotices(b, out.Omitted, "items dropped by the token budget", strings.Join(out.Degraded, ","), out.Note)
	if len(out.Handoffs) > 0 {
		b.WriteString("Handoffs (resume plans, not loaded; fetch with memory_get):\n")
	}
	for _, p := range out.Handoffs {
		// What the server vouches for comes first; everything the writer
		// supplied (slot, harness, consumed stamps, summary) goes on the
		// indented lines, where it cannot be read as part of the first.
		fmt.Fprintf(b, "- id=%s author_is_caller=%t", oneLine(p.ID), p.AuthorIsCaller)
		kv(b, "author", p.Author)
		kv(b, "author_kind", p.AuthorKind)
		fmt.Fprintf(b, " created=%s", p.CreatedAt.Format("2006-01-02"))
		if p.Lines > 0 {
			fmt.Fprintf(b, " lines=%d", p.Lines)
		}
		b.WriteString("\n ")
		kv(b, "slot", p.Slot)
		kv(b, "harness", p.Harness)
		kv(b, "consumed_at", p.ConsumedAt)
		kv(b, "consumed_by", p.ConsumedBy)
		if p.Summary != "" {
			fmt.Fprintf(b, "\n  %s", oneLine(p.Summary))
		}
		b.WriteString("\n")
	}
	for _, sec := range []struct {
		title string
		items []recallItem
	}{
		{"Pinned", out.Pinned}, {"Facts", out.Facts}, {"Procedures", out.Procedures}, {"Recent", out.Recent},
	} {
		if len(sec.items) == 0 {
			continue
		}
		b.WriteString(sec.title + ":\n")
		for _, it := range sec.items {
			writeRecallItem(b, it, false)
		}
	}
	if len(out.Children) > 0 {
		b.WriteString("Children:\n")
	}
	for _, c := range out.Children {
		fmt.Fprintf(b, "- %s total=%d", oneLine(c.Namespace), c.Total)
		if len(c.Pinned) > 0 {
			fmt.Fprintf(b, " pinned: %s", oneLine(strings.Join(c.Pinned, "; ")))
		}
		if len(c.Recent) > 0 {
			fmt.Fprintf(b, " recent: %s", oneLine(strings.Join(c.Recent, "; ")))
		}
		b.WriteString("\n")
	}
	if out.ChildrenNote != "" {
		b.WriteString(oneLine(out.ChildrenNote) + "\n")
	}
}

// compactList renders memory_list and memory_history. namespace is the one the
// call addressed, which every returned memory lives in.
func compactList(b *strings.Builder, out listResult, namespace, omittedWhat string) {
	fmt.Fprintf(b, "%d memories in namespace %s\n", len(out.Memories), oneLine(namespace))
	writeNotices(b, out.Omitted, omittedWhat, "", out.Note)
	for _, it := range out.Memories {
		fmt.Fprintf(b, "- id=%s tier=%s created=%s", oneLine(it.ID), it.Tier, date(it.CreatedAt))
		kv(b, "valid_from", it.ValidFrom)
		kv(b, "valid_to", it.ValidTo)
		kv(b, "superseded_by", it.SupersededBy)
		kv(b, "expires_at", it.ExpiresAt)
		writeVerdict(b, it.Validation, it.ValidatedAt)
		if it.Authorship != string(memory.AuthorshipAgent) {
			// Only the less-trusted values are worth the tokens: agent is the default.
			kv(b, "authorship", it.Authorship)
		}
		if it.ContentTruncated {
			b.WriteString(" truncated")
		}
		kv(b, "tags", strings.Join(it.Tags, ",")) // caller-supplied, so last
		if it.Summary != "" && it.Summary != it.Content {
			fmt.Fprintf(b, "\n  summary: %s", oneLine(it.Summary))
		}
		writeCitations(b, it.Citations)
		fmt.Fprintf(b, "\n%s\n", body(it.Content))
	}
}

// compactRevisions renders memory_history's stored revisions of id, newest
// first, after the lineage. The server's fields (seq, time, cause, actor) come
// first; the reason and tags a writer supplied come last.
func compactRevisions(b *strings.Builder, id string, revs []revisionItem) {
	fmt.Fprintf(b, "%d revisions of %s (pass seq to memory_revert)\n", len(revs), oneLine(id))
	for _, r := range revs {
		fmt.Fprintf(b, "- seq=%d changed=%s", r.Seq, date(r.ChangedAt))
		kv(b, "cause", r.Cause)
		kv(b, "actor_kind", r.ActorKind)
		kv(b, "actor", r.Actor)
		writeVerdict(b, r.Validation, r.ValidatedAt)
		if r.Authorship != string(memory.AuthorshipAgent) {
			kv(b, "authorship", r.Authorship)
		}
		kv(b, "reason", r.Reason)
		kv(b, "tags", strings.Join(r.Tags, ","))
		if r.Summary != "" && r.Summary != r.Content {
			fmt.Fprintf(b, "\n  summary: %s", oneLine(r.Summary))
		}
		writeCitations(b, r.Citations)
		fmt.Fprintf(b, "\n%s\n", body(r.Content))
	}
}
