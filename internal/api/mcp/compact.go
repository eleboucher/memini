package mcp

import (
	"fmt"
	"strings"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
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

// date shortens an RFC3339 timestamp to its day.
func date(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

func kv(b *strings.Builder, key, value string) {
	if value != "" {
		fmt.Fprintf(b, " %s=%s", key, value)
	}
}

func writeNotices(b *strings.Builder, omitted int, what, degraded, note string) {
	if omitted > 0 {
		fmt.Fprintf(b, "omitted: %d %s\n", omitted, what)
	}
	if degraded != "" {
		fmt.Fprintf(b, "degraded: %s\n", degraded)
	}
	if note != "" {
		fmt.Fprintf(b, "note: %s\n", note)
	}
}

func writeRecallItem(b *strings.Builder, it recallItem, withScore bool) {
	fmt.Fprintf(b, "- id=%s tier=%s created=%s", it.ID, it.Tier, date(it.CreatedAt))
	if withScore {
		fmt.Fprintf(b, " score=%.2f", it.Score)
	}
	if it.From != "" {
		// Outside the session's namespace: the namespace is what
		// memory_get/update/forget need to address it.
		kv(b, "namespace", it.Namespace)
		kv(b, "from", it.From)
	}
	kv(b, "tags", strings.Join(it.Tags, ","))
	if it.ContentTruncated {
		b.WriteString(" truncated")
	}
	fmt.Fprintf(b, "\n  %s\n", strings.TrimSpace(it.Content))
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
		b.WriteString(out.ScopeHeader + "\n")
	} else {
		fmt.Fprintf(b, "Scope: %s\n", out.Namespace)
	}
	writeNotices(b, out.Omitted, "items dropped by the token budget", strings.Join(out.Degraded, ","), out.Note)
	if len(out.Handoffs) > 0 {
		b.WriteString("Handoffs (resume plans, not loaded; fetch with memory_get):\n")
	}
	for _, p := range out.Handoffs {
		fmt.Fprintf(b, "- id=%s slot=%s created=%s", p.ID, p.Slot, p.CreatedAt.Format("2006-01-02"))
		kv(b, "harness", p.Harness)
		if p.Lines > 0 {
			fmt.Fprintf(b, " lines=%d", p.Lines)
		}
		kv(b, "author", p.Author)
		kv(b, "author_kind", p.AuthorKind)
		fmt.Fprintf(b, " author_is_caller=%t", p.AuthorIsCaller)
		kv(b, "consumed_at", p.ConsumedAt)
		kv(b, "consumed_by", p.ConsumedBy)
		if p.Summary != "" {
			fmt.Fprintf(b, "\n  %s", p.Summary)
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
		fmt.Fprintf(b, "- %s total=%d", c.Namespace, c.Total)
		if len(c.Pinned) > 0 {
			fmt.Fprintf(b, " pinned: %s", strings.Join(c.Pinned, "; "))
		}
		if len(c.Recent) > 0 {
			fmt.Fprintf(b, " recent: %s", strings.Join(c.Recent, "; "))
		}
		b.WriteString("\n")
	}
	if out.ChildrenNote != "" {
		b.WriteString(out.ChildrenNote + "\n")
	}
}

// compactList renders memory_list and memory_history. namespace is the one the
// call addressed, which every returned memory lives in.
func compactList(b *strings.Builder, out listResult, namespace, omittedWhat string) {
	fmt.Fprintf(b, "%d memories in namespace %s\n", len(out.Memories), namespace)
	writeNotices(b, out.Omitted, omittedWhat, "", out.Note)
	for _, it := range out.Memories {
		fmt.Fprintf(b, "- id=%s tier=%s created=%s", it.ID, it.Tier, date(it.CreatedAt))
		kv(b, "tags", strings.Join(it.Tags, ","))
		kv(b, "valid_from", it.ValidFrom)
		kv(b, "valid_to", it.ValidTo)
		kv(b, "superseded_by", it.SupersededBy)
		kv(b, "expires_at", it.ExpiresAt)
		if it.ContentTruncated {
			b.WriteString(" truncated")
		}
		if it.Summary != "" && it.Summary != it.Content {
			fmt.Fprintf(b, "\n  summary: %s", it.Summary)
		}
		fmt.Fprintf(b, "\n  %s\n", strings.TrimSpace(it.Content))
	}
}
