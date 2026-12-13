package service_test

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestValidateConfirmStampsAndCorroboratesUnderCooldown(t *testing.T) {
	f := newContradictFixture(t, service.WithEventLog(true), service.WithSyncEventLog())
	ctx := service.WithActor(context.Background(), "alice", "key")
	m := f.remember(t, oldFact) // semantic, confidence 0.4, updated_at = t0
	t0 := *f.now

	*f.now = t0.Add(time.Hour) // inside the 24h cooldown
	got, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationConfirmed})
	if err != nil {
		t.Fatal(err)
	}
	if got.Validation != memory.ValidationConfirmed || got.ValidatedAt == nil || !got.ValidatedAt.Equal(*f.now) ||
		got.ValidatedHash != memory.ValidationHash(got.Content, got.Summary) {
		t.Fatalf("stamp: %+v", got)
	}
	if !near(*got.Confidence, 0.4) || !got.UpdatedAt.Equal(t0) {
		t.Errorf("inside cooldown: confidence=%v updated_at=%v, want 0.4 and %v", *got.Confidence, got.UpdatedAt, t0)
	}

	*f.now = t0.Add(25 * time.Hour)
	got, _ = f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationConfirmed})
	if !near(*got.Confidence, 0.46) || !got.UpdatedAt.Equal(*f.now) {
		t.Errorf("after cooldown: confidence=%v updated_at=%v, want 0.46", *got.Confidence, got.UpdatedAt)
	}
	*f.now = t0.Add(26 * time.Hour)
	got, _ = f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationConfirmed})
	if !near(*got.Confidence, 0.46) {
		t.Errorf("second confirm within 24h grew confidence to %v", *got.Confidence)
	}

	page, err := f.svc.Events(context.Background(), service.EventsInput{Namespace: "n", Kinds: []store.EventKind{store.EventValidate}})
	if err != nil || len(page.Events) != 3 {
		t.Fatalf("validate events: %d, err %v", len(page.Events), err)
	}
	ev := page.Events[0]
	if ev.Actor != "alice" || ev.ActorKind != "key" || ev.Detail["verdict"] != "confirmed" ||
		len(ev.Memories) != 1 || ev.Memories[0].ID != m.ID {
		t.Errorf("event = %+v", ev)
	}
}

func TestValidateInvalidClosesAndConfirmReopens(t *testing.T) {
	f := newContradictFixture(t, service.WithEventLog(true), service.WithSyncEventLog())
	ctx := context.Background()
	m := f.remember(t, oldFact)
	*f.now = f.now.Add(25 * time.Hour)
	closedAt := *f.now

	got, err := f.svc.Validate(ctx, service.ValidateInput{
		Namespace: "n", ID: m.ID, Verdict: memory.ValidationInvalid, Reason: "refuted", Evidence: "config.go reads MYSQL_DSN",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Same target as invalidate(): min(0.4, 0.9*0.4/(1+ln(1+0))) = 0.36.
	if got.Validation != memory.ValidationInvalid || !got.ValidTo.Equal(closedAt) || !near(*got.Confidence, 0.36) ||
		got.Metadata["invalidated_reason"] != "refuted" || got.Metadata["invalidated_prev_confidence"] != 0.4 {
		t.Fatalf("invalid: %+v", got)
	}
	res, err := f.svc.Recall(ctx, service.RecallInput{Namespace: "n", Query: oldFact, NoReinforce: true})
	if err != nil || len(res) != 0 {
		t.Fatalf("recall after invalid: %d hits, err %v", len(res), err)
	}
	page, _ := f.svc.Events(ctx, service.EventsInput{Namespace: "n", Kinds: []store.EventKind{store.EventValidate}})
	if d := page.Events[0].Detail; d["verdict"] != "invalid" || d["reason"] != "refuted" || d["evidence"] != "config.go reads MYSQL_DSN" {
		t.Errorf("detail = %v", d)
	}

	*f.now = f.now.Add(time.Hour)
	got, err = f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationConfirmed})
	if err != nil {
		t.Fatal(err)
	}
	if got.ValidTo != nil || !near(*got.Confidence, 0.4) || got.Validation != memory.ValidationConfirmed {
		t.Errorf("reopen: %+v", got) // restored, not restored-and-grown
	}
	page, _ = f.svc.Events(ctx, service.EventsInput{Namespace: "n", Kinds: []store.EventKind{store.EventValidate}})
	if page.Events[0].Detail["reopened"] != true {
		t.Errorf("reopen detail = %v", page.Events[0].Detail)
	}
	if _, has := page.Events[1].Detail["reopened"]; has {
		t.Errorf("an invalid verdict must not carry reopened: %v", page.Events[1].Detail)
	}
}

func TestValidateInvalidTwiceKeepsFirstSnapshot(t *testing.T) {
	f := newContradictFixture(t)
	ctx := context.Background()
	m := f.remember(t, oldFact)
	*f.now = f.now.Add(25 * time.Hour)
	first, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationInvalid, Reason: "refuted"})
	if err != nil {
		t.Fatal(err)
	}
	*f.now = f.now.Add(time.Hour)
	got, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationInvalid, Reason: "outdated"})
	if err != nil {
		t.Fatal(err)
	}
	if !got.ValidTo.Equal(*first.ValidTo) || got.Metadata["invalidated_prev_confidence"] != 0.4 ||
		got.Metadata["invalidated_reason"] != "outdated" || !near(*got.Confidence, 0.36) {
		t.Errorf("second invalid: %+v", got)
	}
}

// Fixed ids so the prefixes are known, as TestGetIDPrefixAmbiguous does (get_prefix_test.go:51).
func TestValidateResolvesIDPrefix(t *testing.T) {
	f := newContradictFixture(t, service.WithEventLog(true), service.WithSyncEventLog())
	ctx := context.Background()
	put := func(id, content string) {
		t.Helper()
		if _, err := f.svc.Remember(ctx, service.RememberInput{Namespace: "n", ID: id, Content: content, Tier: memory.TierSemantic}); err != nil {
			t.Fatalf("remember %s: %v", id, err)
		}
		f.svc.WaitBackground()
	}
	const solo = "cafef00d-aaaa-4000-8000-000000000001"
	const twinA, twinB = "deadbeef-1111-4000-8000-000000000001", "deadbeef-2222-4000-8000-000000000002"
	put(solo, "The build uses Go 1.25.")
	put(twinA, "The linter is golangci-lint.")
	put(twinB, "Releases are cut from the main branch.")

	got, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: "cafef00d", Verdict: memory.ValidationConfirmed})
	if err != nil || got.ID != solo || got.Validation != memory.ValidationConfirmed {
		t.Fatalf("unique prefix: %+v err %v", got, err)
	}
	page, _ := f.svc.Events(ctx, service.EventsInput{Namespace: "n", Kinds: []store.EventKind{store.EventValidate}})
	if len(page.Events) != 1 || page.Events[0].Memories[0].ID != solo {
		t.Errorf("the event must name the full id: %+v", page.Events)
	}

	_, err = f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: "deadbeef", Verdict: memory.ValidationInvalid, Reason: "refuted"})
	var amb *service.AmbiguousIDError
	if !errors.As(err, &amb) || !errors.Is(err, store.ErrConflict) || len(amb.IDs) != 2 {
		t.Fatalf("ambiguous prefix: %v", err)
	}
	for _, id := range []string{twinA, twinB} {
		if g := f.get(t, id); g.ValidTo != nil || g.Validation != memory.ValidationNone {
			t.Errorf("ambiguous prefix wrote to %s: %+v", id, g)
		}
	}
	for _, id := range []string{"cafef00", "cafef00e", "zzzzzzzz"} { // 7 chars, no match, not hex
		if _, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: id, Verdict: memory.ValidationConfirmed}); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("id %q: err = %v, want ErrNotFound", id, err)
		}
	}
	// A prefix does not cross namespaces.
	if _, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "other", ID: "cafef00d", Verdict: memory.ValidationConfirmed}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("other namespace: %v", err)
	}
}

func TestValidateShortTermAndRejections(t *testing.T) {
	f := newContradictFixture(t)
	ctx := context.Background()
	ep := f.rememberTier(t, "we looked at the flaky deploy job this morning and reran it twice", memory.TierEpisodic)
	*f.now = f.now.Add(25 * time.Hour)
	got, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: ep.ID, Verdict: memory.ValidationInvalid, Reason: "outdated"})
	if err != nil || got.ValidTo == nil || got.Confidence != nil || got.Validation != memory.ValidationInvalid {
		t.Fatalf("short-term invalid: %+v err %v", got, err)
	}
	bad := []service.ValidateInput{
		{Namespace: "n", ID: ep.ID, Verdict: "maybe"},
		{Namespace: "n", ID: ep.ID, Verdict: memory.ValidationInvalid},                      // reason required
		{Namespace: "n", ID: ep.ID, Verdict: memory.ValidationInvalid, Reason: "wrong"},     // unknown reason
		{Namespace: "n", ID: ep.ID, Verdict: memory.ValidationConfirmed, Reason: "refuted"}, // reason only with invalid
		{Namespace: "n", ID: ep.ID, Verdict: memory.ValidationConfirmed, Evidence: strings.Repeat("x", 1001)},
		{Namespace: "n", ID: "", Verdict: memory.ValidationConfirmed},
	}
	for i, in := range bad {
		if _, err := f.svc.Validate(ctx, in); !errors.Is(err, service.ErrInvalidInput) {
			t.Errorf("case %d: err = %v, want ErrInvalidInput", i, err)
		}
	}
	if _, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: "nope", Verdict: memory.ValidationConfirmed}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing id: %v", err)
	}
	ok := service.ValidateInput{Namespace: "n", ID: ep.ID, Verdict: memory.ValidationConfirmed, Evidence: strings.Repeat("é", 1000)}
	if _, err := f.svc.Validate(ctx, ok); err != nil {
		t.Errorf("1000 runes of evidence rejected: %v", err)
	}
	live := f.remember(t, updateFact)
	if err := f.svc.Supersede(ctx, "n", live.ID, "successor"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: live.ID, Verdict: memory.ValidationConfirmed}); !errors.Is(err, service.ErrInvalidInput) {
		t.Errorf("superseded row: %v", err)
	}
}

func TestInvalidRowRejectsDeliberateValidTo(t *testing.T) {
	f := newContradictFixture(t)
	ctx := context.Background()
	m := f.remember(t, oldFact)
	*f.now = f.now.Add(25 * time.Hour)
	if _, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationInvalid, Reason: "outdated"}); err != nil {
		t.Fatal(err)
	}
	closedAt := *f.now
	later := f.now.Add(48 * time.Hour)
	_, err := f.svc.Remember(ctx, service.RememberInput{Namespace: "n", ID: m.ID, Content: oldFact, Tier: memory.TierSemantic, ValidTo: &later})
	if !errors.Is(err, service.ErrInvalidInput) || !strings.Contains(err.Error(), "memory_validate") {
		t.Fatalf("deliberate valid_to on an invalid row: %v", err)
	}
	// Writes that do not touch valid_to still succeed and leave the row closed and invalid.
	if _, err := f.svc.Update(ctx, service.UpdateInput{Namespace: "n", ID: m.ID, Tags: []string{"reviewed"}}); err != nil {
		t.Fatalf("tags-only update of an invalid row: %v", err)
	}
	if got := f.get(t, m.ID); !slices.Contains(got.Tags, "reviewed") {
		t.Errorf("tags-only update not stored: %+v", got.Tags)
	}
	if _, err := f.svc.Remember(ctx, service.RememberInput{Namespace: "n", ID: m.ID, Content: oldFact, Tier: memory.TierSemantic}); err != nil {
		t.Fatalf("write by id without valid_to: %v", err)
	}
	same := closedAt
	if _, err := f.svc.Remember(ctx, service.RememberInput{Namespace: "n", ID: m.ID, Content: oldFact, Tier: memory.TierSemantic, ValidTo: &same}); err != nil {
		t.Fatalf("re-sending the stored valid_to: %v", err)
	}
	got := f.get(t, m.ID)
	if got.ValidTo == nil || !got.ValidTo.Equal(closedAt) || got.Validation != memory.ValidationInvalid {
		t.Errorf("after the allowed writes: %+v", got)
	}
	// After a confirmation the caller owns valid_to again.
	if _, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationConfirmed}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Remember(ctx, service.RememberInput{Namespace: "n", ID: m.ID, Content: oldFact, Tier: memory.TierSemantic, ValidTo: &later}); err != nil {
		t.Errorf("valid_to on a confirmed row: %v", err)
	}
}

func TestConfirmAfterStaleWriteBackRestoresConfidence(t *testing.T) {
	f := newContradictFixture(t)
	ctx := context.Background()
	m := f.remember(t, oldFact) // confidence 0.4
	// What a list-then-upsert job holds: the row as it was before the verdict.
	stale, err := f.st.Get(ctx, "n", m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stale.Embedding, err = f.st.GetEmbedding(ctx, "n", m.ID); err != nil {
		t.Fatal(err)
	}
	*f.now = f.now.Add(25 * time.Hour)
	if _, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationInvalid, Reason: "refuted"}); err != nil {
		t.Fatal(err)
	}
	if err := f.st.Upsert(ctx, stale); err != nil { // the job's write lands after the verdict
		t.Fatal(err)
	}
	got := f.get(t, m.ID)
	if got.ValidTo == nil || got.Validation != memory.ValidationInvalid || !near(*got.Confidence, 0.36) ||
		got.Metadata["invalidated_reason"] != "refuted" || got.Metadata["invalidated_prev_confidence"] != 0.4 {
		t.Fatalf("after the stale write-back: %+v", got)
	}
	res, err := f.svc.Recall(ctx, service.RecallInput{Namespace: "n", Query: oldFact, NoReinforce: true})
	if err != nil || len(res) != 0 {
		t.Fatalf("the stale write-back put the memory back in recall: %d hits, err %v", len(res), err)
	}
	*f.now = f.now.Add(time.Hour)
	got, err = f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationConfirmed})
	if err != nil || got.ValidTo != nil || !near(*got.Confidence, 0.4) {
		t.Fatalf("confirm after the stale write-back: %+v err %v, want reopened at 0.4", got, err)
	}
	if _, has := got.Metadata["invalidated_prev_confidence"]; has {
		t.Errorf("confirm left the saved confidence behind: %v", got.Metadata)
	}
}

// An Update that names a confidence on an invalid row is accepted, but the
// store keeps the verdict's confidence; the response must show what was stored.
func TestUpdateOnInvalidRowReturnsStoredConfidence(t *testing.T) {
	f := newContradictFixture(t)
	ctx := context.Background()
	m := f.remember(t, oldFact)
	*f.now = f.now.Add(25 * time.Hour)
	if _, err := f.svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationInvalid, Reason: "refuted"}); err != nil {
		t.Fatal(err)
	}
	want := 0.9
	got, err := f.svc.Update(ctx, service.UpdateInput{Namespace: "n", ID: m.ID, Confidence: &want})
	if err != nil {
		t.Fatalf("confidence update of an invalid row: %v", err)
	}
	if got.Confidence == nil || !near(*got.Confidence, 0.36) || got.ValidTo == nil || got.Validation != memory.ValidationInvalid {
		t.Errorf("update response = confidence %v valid_to %v validation %q, want the stored 0.36, closed, invalid",
			got.Confidence, got.ValidTo, got.Validation)
	}
	if stored := f.get(t, m.ID); !near(*stored.Confidence, 0.36) {
		t.Errorf("stored confidence = %v, want 0.36", *stored.Confidence)
	}
}

// cancelOnVerdict cancels the caller's context once a verdict is stored,
// standing in for a client that disconnects while Validate runs.
type cancelOnVerdict struct {
	*sqlitevec.Store
	cancel context.CancelFunc
}

func (c *cancelOnVerdict) ApplyVerdict(ctx context.Context, ns, id string, v store.Verdict) error {
	err := c.Store.ApplyVerdict(ctx, ns, id, v)
	c.cancel()
	return err
}

// A verdict stored before the client went away is still recorded in the
// activity log: the re-read and the event do not depend on the request.
func TestValidateEventSurvivesClientDisconnect(t *testing.T) {
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "v.db"), dims)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx, cancel := context.WithCancel(service.WithActor(context.Background(), "alice", "key"))
	defer cancel()
	now := time.Unix(1_700_000_000, 0).UTC()
	svc := service.New(&cancelOnVerdict{Store: st, cancel: cancel}, embedtest.New(dims),
		service.WithSyncReinforce(), service.WithClock(func() time.Time { return now }),
		service.WithEventLog(true), service.WithSyncEventLog())
	m, err := svc.Remember(context.Background(), service.RememberInput{Namespace: "n", Content: oldFact, Tier: memory.TierSemantic})
	if err != nil {
		t.Fatal(err)
	}
	svc.WaitBackground()

	if _, err := svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID,
		Verdict: memory.ValidationInvalid, Reason: "outdated"}); err != nil {
		t.Fatalf("Validate after disconnect: %v; the verdict was stored, so the call reports it", err)
	}
	page, err := svc.Events(context.Background(), service.EventsInput{Namespace: "n", Kinds: []store.EventKind{store.EventValidate}})
	if err != nil || len(page.Events) != 1 {
		t.Fatalf("validate events = %d, %v; want the stored verdict logged", len(page.Events), err)
	}
	if ev := page.Events[0]; ev.Actor != "alice" || ev.Detail["verdict"] != "invalid" {
		t.Fatalf("event = %+v", ev)
	}
}
