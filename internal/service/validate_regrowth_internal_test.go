package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// These tests close a row between the moment a background path selects it and
// the moment it acts on it: the selection filter alone cannot stop that, so
// each path must re-read before it writes.

var regrowthNow = time.Unix(1_700_000_000, 0).UTC()

func refute(t *testing.T, st store.Store, id string) {
	t.Helper()
	err := st.ApplyVerdict(context.Background(), "ns", id, store.Verdict{
		State: memory.ValidationInvalid, Reason: invalidReasonRefuted, At: regrowthNow,
	})
	if err != nil {
		t.Fatalf("apply verdict %s: %v", id, err)
	}
}

func mustGet(t *testing.T, st store.Store, id string) *memory.Memory {
	t.Helper()
	m, err := st.Get(context.Background(), "ns", id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	return m
}

func TestPromoteSkipsSourceInvalidatedAfterSelection(t *testing.T) {
	for _, tc := range []struct {
		name       string
		invalidate bool
	}{{"invalidated", true}, {"control", false}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "p.db"), testDims)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })
			emb := embedtest.New(testDims)
			svc := New(st, emb, WithSyncReinforce(), WithPromoteMinAccess(1),
				WithClock(func() time.Time { return regrowthNow }))

			src := put(t, st, emb, "ep", "the queue worker runs three replicas")
			src.Tier = memory.TierEpisodic
			src.AccessCount = 1
			if err := st.Upsert(ctx, src); err != nil {
				t.Fatalf("upsert episodic: %v", err)
			}
			// The promoter's selection: a snapshot taken while the row was live.
			batch, err := st.List(ctx, "ns", store.Filter{Tiers: []memory.Tier{memory.TierEpisodic}, Now: regrowthNow}, 0)
			if err != nil || len(batch) != 1 {
				t.Fatalf("list = %d rows, %v; want the live source", len(batch), err)
			}
			if tc.invalidate {
				refute(t, st, src.ID)
			}

			n, err := svc.promote(ctx, "ns", batch, regrowthNow)
			if err != nil {
				t.Fatalf("promote: %v", err)
			}
			durable, err := st.List(ctx, "ns", store.Filter{Tiers: []memory.Tier{memory.TierSemantic, memory.TierProcedural}}, 0)
			if err != nil {
				t.Fatalf("list durable: %v", err)
			}
			if !tc.invalidate {
				if n < 1 || len(durable) == 0 {
					t.Fatalf("control promoted %d facts (%d durable rows), want >= 1", n, len(durable))
				}
				return
			}
			if n != 0 || len(durable) != 0 {
				t.Fatalf("promoted %d facts (%d durable rows) from a source invalidated after selection, want 0", n, len(durable))
			}
			got := mustGet(t, st, src.ID)
			if alreadyPromoted(got) {
				t.Fatal("an invalidated source was stamped as promoted")
			}
			if got.Validation != memory.ValidationInvalid || got.ValidTo == nil {
				t.Fatalf("source reopened: validation %q, valid_to %v", got.Validation, got.ValidTo)
			}
		})
	}
}

// hookConsolidator returns a scripted decision after running before, which
// lets a test change the store while the LLM call is in flight.
type hookConsolidator struct {
	dec    llm.Decision
	before func()
	called int
}

func (h *hookConsolidator) Consolidate(_ context.Context, _ llm.Input) (llm.Decision, error) {
	h.called++
	if h.before != nil {
		h.before()
	}
	return h.dec, nil
}

func TestAsyncConsolidateSkipsClosedSource(t *testing.T) {
	for _, tc := range []struct {
		name       string
		invalidate bool
	}{{"invalidated", true}, {"control", false}} {
		t.Run(tc.name, func(t *testing.T) {
			fc := &hookConsolidator{}
			svc, st := newAsyncSvc(t, fc, 0, nil)
			e := embedtest.New(testDims)
			put(t, st, e, "a", "the sky is blue")
			put(t, st, e, "b", "the sky is azure")
			fc.dec = llm.Decision{Action: llm.ActionUpdate, Target: "a", Content: "the sky is azure"}
			if tc.invalidate {
				refute(t, st, "b")
			}

			svc.consolidateOne(context.Background(), consolidateJob{namespace: "ns", id: "b"})

			a, b := mustGet(t, st, "a"), mustGet(t, st, "b")
			if !tc.invalidate {
				if a.Content != "the sky is azure" || b.SupersededBy == nil {
					t.Fatalf("control did not merge: a=%q b.superseded_by=%v", a.Content, b.SupersededBy)
				}
				return
			}
			if fc.called != 0 {
				t.Fatalf("consolidator called %d times for a closed source, want 0", fc.called)
			}
			if a.Content != "the sky is blue" {
				t.Fatalf("closed source rewrote its neighbour: %q", a.Content)
			}
			if b.SupersededBy != nil {
				t.Fatalf("closed source tombstoned onto %s", *b.SupersededBy)
			}
		})
	}
}

func TestAsyncConsolidateSkipsTargetClosedMidJob(t *testing.T) {
	fc := &hookConsolidator{}
	svc, st := newAsyncSvc(t, fc, 0, nil)
	e := embedtest.New(testDims)
	put(t, st, e, "a", "the sky is blue")
	put(t, st, e, "b", "the sky is azure")
	fc.dec = llm.Decision{Action: llm.ActionUpdate, Target: "a", Content: "the sky is azure"}
	fc.before = func() { refute(t, st, "a") } // the verdict lands while the LLM decides

	svc.consolidateOne(context.Background(), consolidateJob{namespace: "ns", id: "b"})

	if fc.called != 1 {
		t.Fatalf("consolidator called %d times, want 1", fc.called)
	}
	a, b := mustGet(t, st, "a"), mustGet(t, st, "b")
	if a.Content != "the sky is blue" {
		t.Fatalf("invalidated target rewritten: %q", a.Content)
	}
	if a.Validation != memory.ValidationInvalid || a.ValidTo == nil {
		t.Fatalf("target reopened: validation %q, valid_to %v", a.Validation, a.ValidTo)
	}
	if b.SupersededBy != nil {
		t.Fatalf("live source folded into the invalidated target %s", *b.SupersededBy)
	}
}

func TestSyncConsolidateSkipsTargetClosedMidCall(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "s.db"), testDims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e := embedtest.New(testDims)
	fc := &hookConsolidator{}
	svc := New(st, e, WithConsolidator(fc), WithConsolidateMode(ConsolidateSync),
		WithConsolidateMinScore(0), WithSyncReinforce(),
		WithClock(func() time.Time { return regrowthNow }))
	put(t, st, e, "a", "the sky is blue")
	fc.dec = llm.Decision{Action: llm.ActionUpdate, Target: "a", Content: "the sky is azure"}
	fc.before = func() { refute(t, st, "a") }

	got, err := svc.Remember(ctx, RememberInput{Namespace: "ns", Content: "the sky is azure", Tier: memory.TierSemantic})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	if fc.called != 1 {
		t.Fatalf("consolidator called %d times, want 1", fc.called)
	}
	if got.ID == "a" {
		t.Fatal("write merged into a target invalidated mid-call")
	}
	if a := mustGet(t, st, "a"); a.Content != "the sky is blue" {
		t.Fatalf("invalidated target rewritten: %q", a.Content)
	}
}

func TestAsyncConsolidateSkipsRowClosedMidJob(t *testing.T) {
	for _, tc := range []struct {
		name    string
		action  llm.Action
		refuted string
	}{
		{"update, source refuted", llm.ActionUpdate, "b"},
		{"supersede, source refuted", llm.ActionSupersede, "b"},
		{"supersede, target refuted", llm.ActionSupersede, "a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fc := &hookConsolidator{}
			svc, st := newAsyncSvc(t, fc, 0, nil)
			e := embedtest.New(testDims)
			put(t, st, e, "a", "the sky is blue")
			put(t, st, e, "b", "the sky is azure")
			fc.dec = llm.Decision{Action: tc.action, Target: "a", Content: "the sky is azure"}
			fc.before = func() { refute(t, st, tc.refuted) } // the verdict lands while the LLM decides

			svc.consolidateOne(context.Background(), consolidateJob{namespace: "ns", id: "b"})

			if fc.called != 1 {
				t.Fatalf("consolidator called %d times, want 1", fc.called)
			}
			a, b := mustGet(t, st, "a"), mustGet(t, st, "b")
			if a.Content != "the sky is blue" {
				t.Fatalf("target rewritten: %q", a.Content)
			}
			if a.SupersededBy != nil || b.SupersededBy != nil {
				t.Fatalf("a row was tombstoned: a.superseded_by=%v b.superseded_by=%v", a.SupersededBy, b.SupersededBy)
			}
			closed := mustGet(t, st, tc.refuted)
			if closed.Validation != memory.ValidationInvalid || closed.ValidTo == nil {
				t.Fatalf("%s reopened: validation %q, valid_to %v", tc.refuted, closed.Validation, closed.ValidTo)
			}
		})
	}
}
