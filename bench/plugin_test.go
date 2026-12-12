package bench_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/eleboucher/memini/bench"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// cannedPlugin answers each query with a fixed hit list.
type cannedPlugin map[string][]bench.RecallHit

func (c cannedPlugin) RecallPlugin(_ context.Context, _, q string, _ bench.PluginRequest) ([]bench.RecallHit, error) {
	return c[q], nil
}

// gateStore opens a fresh 256-dimension sqlite-vec store for one test. The document prefix
// is cleared so an operator's environment cannot shift the offline numbers.
func gateStore(t *testing.T) store.Store {
	t.Helper()
	t.Setenv("MEMINI_EMBED_DOC_PREFIX", "")
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "gate.db"), 256)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func gateV1(t *testing.T) (*bench.Dataset, *bench.CodingAgentMeta) {
	t.Helper()
	ds, meta, err := bench.LoadCodingAgent("data/codingagent_v1.json")
	if err != nil {
		t.Fatalf("load coding-agent v1: %v", err)
	}
	return ds, meta
}

func TestRunPluginCountsHarm(t *testing.T) {
	sys := cannedPlugin{
		"q1": {{IDs: []string{"a"}, BudgetTokens: 20}, {IDs: []string{"old"}, BudgetTokens: 30}},
		"q2": {{IDs: []string{"old2"}, BudgetTokens: 15}},
		"q3": {{IDs: []string{"x"}, BudgetTokens: 10}, {IDs: []string{"y"}, BudgetTokens: 10}},
	}
	ds := &bench.Dataset{Questions: []bench.Question{
		{Query: "q1", Gold: []string{"a"}},
		{Query: "q2", Gold: []string{"old2"}},
		{Query: "q3", Gold: []string{}},
		{Query: "q4", Gold: []string{"b"}},
	}}
	sup := map[string]string{"old": "new", "old2": "new2"}
	got, per, err := bench.RunPlugin(context.Background(), sys, ds, sup, bench.DefaultPluginRequest())
	if err != nil {
		t.Fatal(err)
	}
	want := bench.PluginResult{
		Request:   bench.PluginRequest{Limit: 3, MaxTokens: 250, MinRankScore: 0.5},
		Questions: 4, RecallAtLimit: 0.5, TokensInjectedMean: 21.25, HitsReturned: 5,
		EmptyAnswerable: 1, StaleQuestions: 1,
		AbstentionQuestions: 1, AbstentionReturned: 1, AbstentionHits: 2,
	}
	if *got != want {
		t.Fatalf("got %+v\nwant %+v", *got, want)
	}
	if !reflect.DeepEqual(per[0], bench.PluginOutcome{IDs: []string{"a", "old"}, Tokens: 50, Hit: true, Stale: true}) {
		t.Fatalf("q1 outcome %+v", per[0])
	}
	if per[1].Stale || !per[1].Hit { // a superseded item that is the gold answer is not harm
		t.Fatalf("q2 outcome %+v", per[1])
	}
	if len(per[3].IDs) != 0 || per[3].Hit {
		t.Fatalf("q4 outcome %+v", per[3])
	}
}

// The 0.5 floor does not empty results on the bag-of-words embedder, and it
// changes what is returned, so the gate measures the plugin request with the
// floor.
func TestRankFloorKeepsResultsOffline(t *testing.T) {
	requireGate(t)
	ctx := context.Background()
	ds, meta := gateV1(t)
	hybrid := bench.MeminiSystemsOpts(gateStore(t), bench.OfflineEmbedder(256), bench.SystemOpts{
		Concurrency: 1, FusionAlpha: 0.5, Mode: bench.IngestUpsert, Dated: true, RecallNow: bench.LatestNow(ds),
	})[0]
	if err := hybrid.Ingest(ctx, ds.Items); err != nil {
		t.Fatal(err)
	}
	withFloor := bench.DefaultPluginRequest()
	noFloor := withFloor
	noFloor.MinRankScore = 0
	with, _, err := bench.RunPlugin(ctx, hybrid.(bench.PluginRecaller), ds, meta.SupersededBy, withFloor)
	if err != nil {
		t.Fatal(err)
	}
	without, _, err := bench.RunPlugin(ctx, hybrid.(bench.PluginRecaller), ds, meta.SupersededBy, noFloor)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("with floor: %+v", *with)
	t.Logf("without floor: %+v", *without)
	if with.Questions != 166 || with.AbstentionQuestions != 15 {
		t.Fatalf("dataset shape: %d questions, %d empty-gold", with.Questions, with.AbstentionQuestions)
	}
	if with.EmptyAnswerable != 0 || without.EmptyAnswerable != 0 {
		t.Fatalf("the floor empties results (with %d, without %d): record tokens and harm both ways and gate on the variant that carries signal",
			with.EmptyAnswerable, without.EmptyAnswerable)
	}
	if with.HitsReturned >= without.HitsReturned || with.TokensInjectedMean >= without.TokensInjectedMean {
		t.Fatalf("the floor no longer changes the result set: with %+v without %+v", with, without)
	}
	if with.RecallAtLimit != 111.0/166 || without.RecallAtLimit != 115.0/166 {
		t.Fatalf("recall at limit: with %.4f without %.4f, want 111/166 and 115/166 as first measured", with.RecallAtLimit, without.RecallAtLimit)
	}
	if with.AbstentionReturned != 15 {
		t.Fatalf("abstention returned %d, want 15 (saturated) as first measured", with.AbstentionReturned)
	}
}
