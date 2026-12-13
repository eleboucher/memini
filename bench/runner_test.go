package bench_test

import (
	"context"
	"math"
	"reflect"
	"testing"

	"github.com/eleboucher/memini/bench"
)

type cannedSystem map[string][]string // query -> returned item IDs, best first

func (c cannedSystem) Name() string                               { return "canned" }
func (c cannedSystem) Ingest(context.Context, []bench.Item) error { return nil }
func (c cannedSystem) Recall(_ context.Context, _, q string, k int) ([]bench.RecallHit, error) {
	ids := c[q][:min(k, len(c[q]))]
	out := make([]bench.RecallHit, 0, len(ids))
	for _, id := range ids {
		out = append(out, bench.RecallHit{IDs: []string{id}})
	}
	return out, nil
}

func TestRunRanksMetrics(t *testing.T) {
	sys := cannedSystem{
		"q1": {"g1", "x"},
		"q2": {"x", "y", "g2"},
		"q3": {"x", "s1", "s2", "y", "s3"},
		"q4": {"x", "y"},
	}
	ds := &bench.Dataset{Name: "t", Questions: []bench.Question{
		{Query: "q1", Gold: []string{"g1"}, Category: "a"},
		{Query: "q2", Gold: []string{"g2"}, Category: "a"},
		{Query: "q3", Gold: []string{"s1"}, GoldAll: []string{"s1", "s2", "s3"}, Category: "synthesis"},
		{Query: "q4", Category: "abstention"},
	}}
	rs, ranks, err := bench.RunRanks(context.Background(), sys, ds, []int{1, 3, 5})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ranks, []int{0, 2, 1, -1}) {
		t.Fatalf("ranks %v", ranks)
	}
	near := func(got, want float64) bool { return math.Abs(got-want) < 1e-9 }
	want := []struct {
		k                              int
		recall, mrr, catA, catSyn, cov float64
	}{
		{1, 0.25, 0.25, 0.5, 0, 0},
		{3, 0.75, (1 + 1.0/3 + 0.5) / 4, (1 + 1.0/3) / 2, 0.5, 2.0 / 3},
		{5, 0.75, (1 + 1.0/3 + 0.5) / 4, (1 + 1.0/3) / 2, 0.5, 1},
	}
	for i, w := range want {
		r := rs[i]
		if r.K != w.k || !near(r.RecallAtK, w.recall) || !near(r.MRR, w.mrr) ||
			!near(r.PerCategoryMRR["a"], w.catA) || !near(r.PerCategoryMRR["synthesis"], w.catSyn) ||
			!near(r.PerCategoryMRR["abstention"], 0) || !near(r.SynthesisCoverage, w.cov) || r.SynthesisQuestions != 1 {
			t.Errorf("k=%d got %+v", w.k, r)
		}
	}
}
