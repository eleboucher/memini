package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
)

const regrowthFact = "The staging cluster runs three replicas of the queue worker."

// newRegrowthFixture is the shared fixture: corroboration on and a promotion
// threshold of one access, with no distiller so promotion is heuristic.
func newRegrowthFixture(t *testing.T) contradictFixture {
	t.Helper()
	return newContradictFixture(t, service.WithCorroboration(0.8), service.WithPromoteMinAccess(1))
}

// invalidate advances the clock 25 hours and marks id refuted, returning the
// row the verdict left.
func (f contradictFixture) invalidate(t *testing.T, id string) *memory.Memory {
	t.Helper()
	*f.now = f.now.Add(25 * time.Hour)
	got, err := f.svc.Validate(context.Background(), service.ValidateInput{
		Namespace: "n", ID: id, Verdict: memory.ValidationInvalid, Reason: "refuted",
	})
	if err != nil {
		t.Fatalf("validate %s: %v", id, err)
	}
	return got
}

func assertClosedInvalid(t *testing.T, m *memory.Memory) {
	t.Helper()
	if m.ValidTo == nil {
		t.Fatalf("memory %s: valid_to cleared, want it still closed", m.ID)
	}
	if m.Validation != memory.ValidationInvalid {
		t.Fatalf("memory %s: validation = %q, want %q", m.ID, m.Validation, memory.ValidationInvalid)
	}
}

func TestInvalidatedMemoryDoesNotRegrow(t *testing.T) {
	ctx := context.Background()

	// promoteOnce remembers an episodic row, recalls it once so its access
	// count clears the threshold, optionally invalidates it, then promotes.
	promoteOnce := func(t *testing.T, invalidate bool) (contradictFixture, int) {
		t.Helper()
		f := newRegrowthFixture(t)
		ep := f.rememberTier(t, regrowthFact, memory.TierEpisodic)
		if _, err := f.svc.Recall(ctx, service.RecallInput{Namespace: "n", Query: regrowthFact, Limit: 5}); err != nil {
			t.Fatalf("recall: %v", err)
		}
		f.svc.WaitBackground()
		if invalidate {
			f.invalidate(t, ep.ID)
		}
		n, err := f.svc.Promote(ctx)
		if err != nil {
			t.Fatalf("promote: %v", err)
		}
		f.svc.WaitBackground()
		return f, n
	}

	t.Run("promotion", func(t *testing.T) {
		f, n := promoteOnce(t, true)
		if n != 0 {
			t.Fatalf("promoted %d facts from an invalid episodic row, want 0", n)
		}
		durable, err := f.svc.List(ctx, service.ListInput{
			Namespace: "n", Tiers: []memory.Tier{memory.TierSemantic, memory.TierProcedural},
		})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if len(durable) != 0 {
			t.Fatalf("durable rows after promoting an invalid source: %d, want 0", len(durable))
		}
	})

	t.Run("promotion control", func(t *testing.T) {
		if _, n := promoteOnce(t, false); n < 1 {
			t.Fatalf("control promoted %d facts, want >= 1: the fixture row is not promotable", n)
		}
	})

	t.Run("corroboration", func(t *testing.T) {
		f := newRegrowthFixture(t)
		x := f.remember(t, regrowthFact)
		after := f.invalidate(t, x.ID)
		f.rememberTier(t, regrowthFact, memory.TierEpisodic)
		f.svc.WaitBackground()

		got := f.get(t, x.ID)
		assertClosedInvalid(t, got)
		if (got.Confidence == nil) != (after.Confidence == nil) ||
			(got.Confidence != nil && *got.Confidence != *after.Confidence) {
			t.Fatalf("confidence moved after the verdict: %v -> %v", after.Confidence, got.Confidence)
		}
	})

	t.Run("exact restatement", func(t *testing.T) {
		f := newRegrowthFixture(t)
		x := f.remember(t, regrowthFact)
		f.invalidate(t, x.ID)
		y := f.remember(t, x.Content)
		if y.ID == x.ID {
			t.Fatalf("restatement folded into the invalid row %s", x.ID)
		}
		assertClosedInvalid(t, f.get(t, x.ID))
	})

	t.Run("dedup job", func(t *testing.T) {
		f := newRegrowthFixture(t)
		x := f.remember(t, regrowthFact)
		f.invalidate(t, x.ID)
		y := f.remember(t, x.Content)
		if y.ID == x.ID {
			t.Fatalf("restatement folded into the invalid row %s", x.ID)
		}
		rep, err := f.svc.Dedup(ctx, service.DedupInput{Namespaces: []string{"n"}})
		if err != nil {
			t.Fatalf("dedup: %v", err)
		}
		if rep.Tombstoned != 0 {
			t.Fatalf("dedup tombstoned %d rows, want 0: %+v", rep.Tombstoned, rep)
		}
		if got := f.get(t, y.ID); got.SupersededBy != nil {
			t.Fatalf("live restatement superseded by %s", *got.SupersededBy)
		}
		gotX := f.get(t, x.ID)
		if gotX.SupersededBy != nil {
			t.Fatalf("invalid row superseded by %s", *gotX.SupersededBy)
		}
		if gotX.ValidTo == nil {
			t.Fatal("invalid row reopened by dedup")
		}
	})

	t.Run("memory_update", func(t *testing.T) {
		f := newRegrowthFixture(t)
		x := f.remember(t, regrowthFact)
		f.invalidate(t, x.ID)
		if _, err := f.svc.Update(ctx, service.UpdateInput{Namespace: "n", ID: x.ID, Tags: []string{"pinned"}}); err != nil {
			t.Fatalf("update: %v", err)
		}
		f.svc.WaitBackground()
		assertClosedInvalid(t, f.get(t, x.ID))
		res, err := f.svc.Recall(ctx, service.RecallInput{Namespace: "n", Query: x.Content, Limit: 10})
		if err != nil {
			t.Fatalf("recall: %v", err)
		}
		for _, r := range res {
			if r.Memory.ID == x.ID {
				t.Fatalf("invalid row %s surfaced in live recall after an update", x.ID)
			}
		}
	})

	t.Run("as_of", func(t *testing.T) {
		f := newRegrowthFixture(t)
		x := f.remember(t, regrowthFact)
		f.invalidate(t, x.ID)
		res, err := f.svc.Recall(ctx, service.RecallInput{
			Namespace: "n", Query: x.Content, Limit: 10, AsOf: f.now.Add(-time.Hour),
		})
		if err != nil {
			t.Fatalf("recall: %v", err)
		}
		for _, r := range res {
			if r.Memory.ID == x.ID {
				return
			}
		}
		t.Fatalf("as_of recall before the verdict did not return %s", x.ID)
	})
}
