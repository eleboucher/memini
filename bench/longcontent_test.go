package bench_test

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/eleboucher/memini/bench"
)

func TestLongContentFixtureShape(t *testing.T) {
	ds, meta := bench.LongContent()
	if len(ds.Items) != 16 || len(ds.Questions) != 16 || len(meta.SupersededBy) != 0 {
		t.Fatalf("%d items, %d questions", len(ds.Items), len(ds.Questions))
	}
	bounds := map[string][2]int{ // answer offset must be >= [0]; total length must be <= [1]
		"control": {0, 400}, "past-classify": {401, 1200}, "past-chunk": {1201, 8000}, "past-embed": {8001, 12000},
	}
	queries := map[string]bool{}
	for i, it := range ds.Items {
		q := ds.Questions[i]
		b := bounds[q.Category]
		at := strings.Index(it.Content, "We decided the ")
		if at < b[0] || utf8.RuneCountInString(it.Content) > b[1] || q.Gold[0] != it.ID {
			t.Errorf("%s (%s): answer at %d, length %d", it.ID, q.Category, at, utf8.RuneCountInString(it.Content))
		}
		if queries[q.Query] || strings.Count(it.Content, "rollout token") != 1 {
			t.Errorf("%s: query %q is not unique, or the answer sentence is not written exactly once", it.ID, q.Query)
		}
		queries[q.Query] = true
	}
	a, _ := bench.LongContent()
	if bench.DatasetHash(ds, nil) != bench.DatasetHash(a, nil) {
		t.Fatal("generator is not deterministic")
	}
}

// Pins what the caps do today. Values measured with this exact
// generator, 256 dimensions, fusion 0.5, Ks 1,3,5,10. A change to the caps is measured against them.
func TestLongContentPinsTodaysCaps(t *testing.T) {
	requireGate(t)
	t.Setenv("MEMINI_EMBED_QUERY_PREFIX", "")
	t.Setenv("MEMINI_EMBED_DOC_PREFIX", "")
	ctx := context.Background()
	ds, _ := bench.LongContent()
	cat := func(mode bench.IngestMode) (map[string]map[int]map[string]float64, map[string]int) {
		systems := bench.MeminiSystemsOpts(gateStore(t), bench.OfflineEmbedder(256), bench.SystemOpts{
			FusionAlpha: 0.5, Mode: mode, Dated: true, RecallNow: bench.LatestNow(ds), Deterministic: true,
		})
		out := map[string]map[int]map[string]float64{}
		for _, s := range systems {
			rs, _, err := bench.RunRanks(ctx, s, ds, []int{1, 3, 5, 10})
			if err != nil {
				t.Fatal(err)
			}
			out[s.Name()] = map[int]map[string]float64{}
			for _, r := range rs {
				out[s.Name()][r.K] = r.PerCategory
			}
		}
		tiers, err := systems[0].(bench.TierCounter).TierCounts(ctx, ds)
		if err != nil {
			t.Fatal(err)
		}
		return out, tiers
	}
	up, _ := cat(bench.IngestUpsert)
	for _, c := range []string{"control", "past-classify", "past-chunk", "past-embed"} {
		if up["memini-hybrid"][3][c] != 1 {
			t.Errorf("hybrid recall@3 %s = %v, want 1", c, up["memini-hybrid"][3][c])
		}
	}
	// Past the embed cap the answer is invisible to the vector leg (nothing in its top 5);
	// the keyword leg ranks it first, and that is what carries the hybrid result.
	if up["memini-vector"][5]["past-embed"] != 0 || up["memini-keyword"][1]["past-embed"] != 1 {
		t.Errorf("past-embed: vector@5 %v keyword@1 %v, want 0, 1",
			up["memini-vector"][5]["past-embed"], up["memini-keyword"][1]["past-embed"])
	}
	// Write path: the four control items classify as durable; the twelve over the classify
	// limit land in working, and extract-on-write derives one semantic row from each.
	_, tiers := cat(bench.IngestWrite)
	if tiers["semantic"] != 16 || tiers["working"] != 12 || len(tiers) != 2 {
		t.Errorf("stored tiers %v, want semantic 16, working 12", tiers)
	}
}
