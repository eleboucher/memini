package bench_test

import (
	"context"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/eleboucher/memini/bench"
	"github.com/eleboucher/memini/internal/store"
)

// storedRow is what a run left in the store, compared across runs.
type storedRow struct{ ID, Content, Tier string }

// gateWriteRun ingests the coding-agent set through the write path with
// deterministic ingest, then runs the plugin-request pass before the rank pass
// (a recall reinforces the rows it returns), counts stored tiers, and returns
// every stored row sorted by ID.
func gateWriteRun(t *testing.T) ([]int, []bench.PluginOutcome, *bench.PluginResult, map[string]int, []storedRow) {
	t.Helper()
	ctx := context.Background()
	ds, meta := gateV1(t)
	st := gateStore(t)
	hybrid := bench.MeminiSystemsOpts(st, bench.OfflineEmbedder(256), bench.SystemOpts{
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
	namespaces := map[string]bool{}
	for _, it := range ds.Items {
		namespaces[bench.NamespaceOf(it.Group)] = true
	}
	var rows []storedRow
	for ns := range namespaces {
		mems, err := st.List(ctx, ns, store.Filter{Now: bench.LatestNow(ds)}, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range mems {
			rows = append(rows, storedRow{ID: m.ID, Content: m.Content, Tier: string(m.Tier)})
		}
	}
	slices.SortFunc(rows, func(a, b storedRow) int { return strings.Compare(a.ID, b.ID) })
	return ranks, per, res, tiers, rows
}

func TestDeterministicWriteIngest(t *testing.T) {
	requireGate(t)
	r1, p1, res1, t1, rows1 := gateWriteRun(t)
	r2, p2, res2, t2, rows2 := gateWriteRun(t)
	if !reflect.DeepEqual(r1, r2) || !reflect.DeepEqual(p1, p2) || *res1 != *res2 || !reflect.DeepEqual(t1, t2) {
		t.Fatal("two write-path runs differ")
	}
	if !reflect.DeepEqual(rows1, rows2) {
		t.Fatal("two write-path runs stored different rows")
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
	// Every stored row, including any the write path derived in the
	// background, carries an ID from the sequential generator.
	seq := regexp.MustCompile(`^bench-\d{8}$`)
	for _, r := range rows1 {
		if !seq.MatchString(r.ID) {
			t.Fatalf("stored id %q is not sequential", r.ID)
		}
	}
	if len(rows1) != total {
		t.Fatalf("listed %d stored rows, tier counts sum to %d", len(rows1), total)
	}
}
