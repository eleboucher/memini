package bench_test

import (
	"context"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/eleboucher/memini/bench"
)

// gateWriteRun ingests the coding-agent set through the write path with
// deterministic ingest, then runs the plugin-request pass before the rank pass
// (a recall reinforces the rows it returns) and counts stored tiers last.
func gateWriteRun(t *testing.T) ([]int, []bench.PluginOutcome, *bench.PluginResult, map[string]int) {
	t.Helper()
	ctx := context.Background()
	ds, meta := gateV1(t)
	hybrid := bench.MeminiSystemsOpts(gateStore(t, 256), bench.OfflineEmbedder(256), bench.SystemOpts{
		FusionAlpha: 0.5, Mode: bench.IngestWrite, Dated: true, RecallNow: bench.LatestNow(ds), Deterministic: true,
	})[0]
	if err := hybrid.Ingest(ctx, ds.Items); err != nil {
		t.Fatal(err)
	}
	res, per, err := bench.RunPlugin(ctx, hybrid.(bench.PluginRecaller), ds, meta.SupersededBy, bench.DefaultPluginRequest())
	if err != nil {
		t.Fatal(err)
	}
	_, ranks, err := bench.RunRanks(ctx, hybrid, ds, []int{1, 3, 5, 10})
	if err != nil {
		t.Fatal(err)
	}
	tiers, err := hybrid.(bench.TierCounter).TierCounts(ctx, ds)
	if err != nil {
		t.Fatal(err)
	}
	return ranks, per, res, tiers
}

func TestDeterministicWriteIngest(t *testing.T) {
	r1, p1, res1, t1 := gateWriteRun(t)
	r2, p2, res2, t2 := gateWriteRun(t)
	if !reflect.DeepEqual(r1, r2) || !reflect.DeepEqual(p1, p2) || *res1 != *res2 || !reflect.DeepEqual(t1, t2) {
		t.Fatal("two write-path runs differ")
	}
	if res1.EmptyAnswerable != 0 { // the floor decision holds on the write path too
		t.Fatalf("floor empties %d answerable questions on the write path", res1.EmptyAnswerable)
	}
	total := 0
	for _, n := range t1 {
		total += n
	}
	if total == 0 {
		t.Fatal("no stored rows counted")
	}
	// Rows the write path derived keep their memory ID; it must be a sequential one.
	seq := regexp.MustCompile(`^bench-\d{8}$`)
	for _, o := range p1 {
		for _, id := range o.IDs {
			for part := range strings.SplitSeq(id, "+") {
				if strings.HasPrefix(part, "bench-") && !seq.MatchString(part) {
					t.Fatalf("unexpected generated id %q", part)
				}
			}
		}
	}
}
