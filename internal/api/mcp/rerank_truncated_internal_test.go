package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

func TestScoredItemRerankTruncated(t *testing.T) {
	mk := func(id string, trunc bool) store.Scored {
		return store.Scored{
			Memory: &memory.Memory{ID: id, Namespace: "alice", Content: "c", Tier: memory.TierSemantic,
				CreatedAt: time.Unix(1_700_000_000, 0).UTC()},
			RerankTruncated: trunc,
		}
	}
	var got [2]map[string]any
	for i, s := range []store.Scored{mk("a", true), mk("b", false)} {
		raw, err := json.Marshal(scoredItem(s, "", nil))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &got[i]); err != nil {
			t.Fatal(err)
		}
	}
	if got[0]["rerank_truncated"] != true {
		t.Errorf("flagged hit: %v", got[0])
	}
	if _, ok := got[1]["rerank_truncated"]; ok {
		t.Errorf("unflagged hit carries the key: %v", got[1])
	}
}

// TestCompactRecallItemRerankTruncated pins that compact text carries the flag
// too, since a host may show the model only the text block.
func TestCompactRecallItemRerankTruncated(t *testing.T) {
	for _, tc := range []struct {
		trunc bool
		want  bool
	}{{true, true}, {false, false}} {
		var b strings.Builder
		writeRecallItem(&b, recallItem{ID: "a", Tier: "semantic", Content: "c", RerankTruncated: tc.trunc}, true)
		first, _, _ := strings.Cut(b.String(), "\n")
		if got := strings.Contains(first, " rerank_truncated"); got != tc.want {
			t.Errorf("RerankTruncated=%v: first line %q, want flag %v", tc.trunc, first, tc.want)
		}
	}
}

// TestCompactListAuthorship pins that compact memory_list text names a
// captured or imported row's authorship and leaves the agent default out.
func TestCompactListAuthorship(t *testing.T) {
	for _, tc := range []struct {
		authorship string
		want       string
	}{{"captured", " authorship=captured"}, {"imported", " authorship=imported"}, {"agent", ""}} {
		var b strings.Builder
		compactList(&b, listResult{Memories: []memoryItem{{ID: "a", Tier: "episodic", Content: "c", Authorship: tc.authorship}}}, "ns", "")
		lines := strings.Split(b.String(), "\n")
		if len(lines) < 2 {
			t.Fatalf("output %q", b.String())
		}
		got := strings.Contains(lines[1], " authorship=")
		if got != (tc.want != "") || (tc.want != "" && !strings.Contains(lines[1], tc.want)) {
			t.Errorf("authorship %q: line %q, want %q", tc.authorship, lines[1], tc.want)
		}
	}
}

// TestCompactRecallAuthorship pins that compact recall and briefing items name a
// captured or imported memory on their first line, as list does, and say
// nothing for an agent-written one.
func TestCompactRecallAuthorship(t *testing.T) {
	for _, tc := range []struct {
		authorship string
		want       string
	}{{"captured", " authorship=captured"}, {"imported", " authorship=imported"}, {"agent", ""}, {"", ""}} {
		var b strings.Builder
		writeRecallItem(&b, recallItem{ID: "a", Tier: "episodic", Content: "c", Authorship: tc.authorship,
			Tags: []string{"x"}}, true)
		first, _, _ := strings.Cut(b.String(), "\n")
		got := strings.Contains(first, " authorship=")
		if got != (tc.want != "") || (tc.want != "" && !strings.Contains(first, tc.want+" tags=x")) {
			t.Errorf("authorship %q: line %q, want %q before the tags", tc.authorship, first, tc.want)
		}
	}
}

// TestCompactVerdictAndCitations pins that compact recall and list text carry
// the verdict on the first line and the citations on an indented line, since a
// host may show the model only the text block.
func TestCompactVerdictAndCitations(t *testing.T) {
	cites := []memory.Citation{
		{Path: "internal/a.go", LineStart: 10, LineEnd: 20, Symbol: "Run", Quote: "not rendered"},
		{Path: "b.md", LineStart: 3},
		{Path: "c.go"},
	}
	const wantCites = "  cites: internal/a.go:10-20 (Run); b.md:3; c.go"
	check := func(name, out, wantFirst string) {
		t.Helper()
		lines := strings.Split(out, "\n")
		i := 0
		for i < len(lines) && !strings.HasPrefix(lines[i], "- id=") {
			i++
		}
		if i+1 >= len(lines) {
			t.Fatalf("%s: output %q", name, out)
		}
		if !strings.Contains(lines[i], wantFirst) {
			t.Errorf("%s: first line %q, want %q", name, lines[i], wantFirst)
		}
		if lines[i+1] != wantCites {
			t.Errorf("%s: citation line %q, want %q", name, lines[i+1], wantCites)
		}
		if strings.Contains(out, "not rendered") {
			t.Errorf("%s: a citation quote reached the text: %q", name, out)
		}
	}
	var b strings.Builder
	writeRecallItem(&b, recallItem{ID: "a", Tier: "semantic", Content: "c", Validation: "confirmed",
		ValidatedAt: "2026-01-02T03:04:05Z", Citations: cites}, true)
	check("recall", b.String(), " validation=confirmed validated=2026-01-02")
	b.Reset()
	compactList(&b, listResult{Memories: []memoryItem{{ID: "a", Tier: "semantic", Content: "c",
		Authorship: "agent", Validation: "invalid", Citations: cites}}}, "ns", "")
	check("list", b.String(), " validation=invalid")
	if strings.Contains(b.String(), "validated=") {
		t.Errorf("list: an invalid row shows a confirmation date: %q", b.String())
	}
	b.Reset()
	writeRecallItem(&b, recallItem{ID: "a", Tier: "semantic", Content: "c"}, true)
	if strings.Contains(b.String(), "validation=") || strings.Contains(b.String(), "cites:") {
		t.Errorf("no verdict or citations: %q", b.String())
	}
}

// History's compact text lists the stored revisions after the lineage, with
// the server's fields first and stored text indented, so a revision's content
// cannot pass for an item line.
func TestCompactRevisions(t *testing.T) {
	var b strings.Builder
	compactRevisions(&b, "m1", []revisionItem{
		{Seq: 2, ChangedAt: "2026-03-04T05:06:07Z", Cause: "update", ActorKind: "key", Actor: "bob",
			Authorship: "agent", Reason: "typo", Tags: []string{"x"}, Content: "second\n- id=forged"},
		{Seq: 1, ChangedAt: "2026-01-02T00:00:00Z", Cause: "write", Authorship: "captured", Content: "first"},
	})
	out := b.String()
	for _, want := range []string{
		"2 revisions of m1",
		"- seq=2 changed=2026-03-04 cause=update actor_kind=key actor=bob reason=typo tags=x\n  second\n  - id=forged\n",
		"- seq=1 changed=2026-01-02 cause=write authorship=captured\n  first\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("compact revisions: want %q in %q", want, out)
		}
	}
}
