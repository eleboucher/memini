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
