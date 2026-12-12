//go:build bench

package bench_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eleboucher/memini/bench"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// TestSmallPoolDataset checks the construction the small-pool arms rest on:
// every namespace holds 2-5 candidates, each question's gold sits in exactly
// one namespace of its read set, and the flat control holds the same items in
// one namespace.
func TestSmallPoolDataset(t *testing.T) {
	// One group large enough that no pool runs out of distractors.
	src := &bench.Dataset{Name: "pool-source"}
	for i := range 30 {
		src.Items = append(src.Items, bench.Item{ID: fmt.Sprintf("it-%02d", i), Content: fmt.Sprintf("fact number %d", i)})
	}
	for i := range 9 {
		src.Questions = append(src.Questions, bench.Question{Query: fmt.Sprintf("fact %d", i), Gold: []string{fmt.Sprintf("it-%02d", i)}})
	}
	for _, legs := range []int{1, 3} {
		ds := bench.SmallPoolDataset(src, legs, false)
		if len(ds.Questions) != len(src.Questions) {
			t.Fatalf("legs=%d: %d questions, want %d", legs, len(ds.Questions), len(src.Questions))
		}
		perNS := map[string]int{}
		nsOfItem := map[string]string{}
		for _, it := range ds.Items {
			if _, dup := nsOfItem[it.ID]; dup {
				t.Fatalf("legs=%d: duplicate item id %q", legs, it.ID)
			}
			nsOfItem[it.ID] = it.Group
			perNS[it.Group]++
		}
		for ns, n := range perNS {
			if n < 2 || n > 5 {
				t.Errorf("legs=%d: namespace %q holds %d candidates, want 2-5", legs, ns, n)
			}
		}
		if want := len(src.Questions) * legs; len(perNS) != want {
			t.Errorf("legs=%d: %d namespaces, want %d", legs, len(perNS), want)
		}
		goldLegs := map[string]bool{}
		for _, q := range ds.Questions {
			ns, ok := nsOfItem[q.Gold[0]]
			if !ok {
				t.Fatalf("legs=%d: gold %q is not an item", legs, q.Gold[0])
			}
			if legs == 1 && ns != q.Group {
				t.Errorf("legs=1: gold in %q, question asks %q", ns, q.Group)
			}
			goldLegs[q.Category] = true
		}
		if legs == 3 && len(goldLegs) != 3 {
			t.Errorf("legs=3: gold placed in legs %v, want all three", goldLegs)
		}

		flat := bench.SmallPoolDataset(src, legs, true)
		if len(flat.Items) != len(ds.Items) {
			t.Errorf("legs=%d: flat control has %d items, want %d", legs, len(flat.Items), len(ds.Items))
		}
		for _, it := range flat.Items {
			if !strings.HasSuffix(it.Group, "/agent") && legs == 3 {
				t.Errorf("legs=3: flat control item %q in %q, want the primary namespace", it.ID, it.Group)
			}
		}
	}
}

// TestReadSetArm runs the multi-namespace arm offline: gold placed in the
// ancestor or home namespace must be reachable through the primary namespace's
// default read set, and the result must carry a per-leg breakdown.
//
// Reachability is asserted at a cutoff as deep as the corpus on purpose. At a
// real cutoff the arm shows ancestor and home gold ranked below the primary
// namespace's best unrelated hit (plan item 2.1: scores are normalised per
// namespace, so each namespace's top hit ties); that is the behaviour the arm
// exists to measure, not something this smoke test may gate on.
func TestReadSetArm(t *testing.T) {
	ctx := context.Background()
	src, err := bench.Sample()
	if err != nil {
		t.Fatalf("sample: %v", err)
	}
	const dims = 256
	for name, ds := range map[string]*bench.Dataset{
		"readset":           bench.ReadSetDataset(src, false),
		"readset-smallpool": bench.SmallPoolDataset(src, 3, false),
	} {
		st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), name+".db"), dims)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })

		sys := bench.ReadSetSystem(st, embedtest.New(dims), bench.SystemOpts{FusionAlpha: 0.5})
		rs, err := bench.Run(ctx, sys, ds, []int{3, len(ds.Items)})
		if err != nil {
			t.Fatalf("%s: run: %v", name, err)
		}
		t.Logf("fake-embedder smoke, not a measurement: %s recall@3 %.2f MRR %.2f per-leg@3 %v",
			name, rs[0].RecallAtK, rs[0].MRR, rs[0].PerCategory)
		for _, leg := range []string{"gold-primary", "gold-ancestor", "gold-home"} {
			if got, ok := rs[1].PerCategory[leg]; !ok || got != 1 {
				t.Errorf("%s: %s recall@%d = %v (present %v), want 1: the leg is not being read", name, leg, rs[1].K, got, ok)
			}
		}
	}
}

// TestReadSetArmAnchored runs the same arm in the anchored ranking mode, with
// the store options and semantic floor the mode has in production. It checks
// only that the mode runs and scores; with the fake embedder the result is not
// a measurement.
func TestReadSetArmAnchored(t *testing.T) {
	ctx := context.Background()
	src, err := bench.Sample()
	if err != nil {
		t.Fatalf("sample: %v", err)
	}
	const dims = 256
	ds := bench.ReadSetDataset(src, false)
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "anchored.db"), dims, sqlitevec.WithStopwordFilter())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sys := bench.ReadSetSystem(st, embedtest.New(dims), bench.SystemOpts{FusionAlpha: 0.5, Anchored: true, SemanticFloor: 0.46})
	rs, err := bench.Run(ctx, sys, ds, []int{3})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	t.Logf("fake-embedder smoke, not a measurement: anchored readset per-leg@3 %v", rs[0].PerCategory)
	if len(rs[0].PerCategory) == 0 {
		t.Fatal("no per-leg breakdown")
	}
}
