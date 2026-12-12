package service_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

func TestDurableCtxKeepsRevisionCause(t *testing.T) {
	ctx := store.WithRevisionCause(context.Background(), store.RevisionCause{Cause: store.RevisionRevert})
	dctx, cancel := store.DurableCtx(ctx)
	defer cancel()
	if c, ok := store.RevisionCauseFrom(dctx); !ok || c.Cause != store.RevisionRevert {
		t.Fatalf("cause after DurableCtx = %+v, %v", c, ok)
	}
}

func TestUpdateRecordsRevisionWithActor(t *testing.T) {
	svc := newUpdateService(t)
	seed := seedForUpdate(t, svc) // content "the deploy runbook lives in the ops wiki", summary "runbook location"
	ctx := service.WithActor(context.Background(), "alice", "key")
	next := "the deploy runbook lives in the platform repo"
	if _, err := svc.Update(ctx, service.UpdateInput{Namespace: "alice", ID: seed.ID, Content: &next}); err != nil {
		t.Fatal(err)
	}
	revs, err := svc.Revisions(ctx, "alice", seed.ID)
	if err != nil || len(revs) != 1 {
		t.Fatalf("revisions = %d, %v; want 1", len(revs), err)
	}
	r := revs[0]
	if r.Content != seed.Content || r.Summary != "runbook location" ||
		r.Cause != store.RevisionUpdate || r.Actor != "alice" || r.ActorKind != "key" {
		t.Fatalf("revision = %+v", r)
	}
}

// A plain write by id that changes the text records cause write with the actor.
func TestRememberByIDRecordsWriteCause(t *testing.T) {
	svc := newUpdateService(t)
	ctx := service.WithActor(context.Background(), "bob", "key")
	for _, c := range []string{"the cache ttl is five minutes", "the cache ttl is ten minutes"} {
		if _, err := svc.Remember(ctx, service.RememberInput{
			Namespace: "alice", ID: "fixed", Content: c, Tier: memory.TierSemantic}); err != nil {
			t.Fatal(err)
		}
	}
	revs, err := svc.Revisions(ctx, "alice", "fixed")
	if err != nil || len(revs) != 1 || revs[0].Cause != store.RevisionWrite || revs[0].Actor != "bob" {
		t.Fatalf("revisions = %+v, %v; want one write by bob", revs, err)
	}
}

func TestTagOnlyUpdateRecordsNoRevision(t *testing.T) {
	svc := newUpdateService(t)
	seed := seedForUpdate(t, svc)
	if _, err := svc.Update(context.Background(), service.UpdateInput{
		Namespace: "alice", ID: seed.ID, Tags: []string{"ops", "pinned"}}); err != nil {
		t.Fatal(err)
	}
	if revs, _ := svc.Revisions(context.Background(), "alice", seed.ID); len(revs) != 0 {
		t.Fatalf("tag-only update wrote %d revisions", len(revs))
	}
}

func TestRevertRestoresTextAndIsItselfRecorded(t *testing.T) {
	ctx := context.Background()
	svc := newUpdateService(t)
	seed := seedForUpdate(t, svc) // tags [ops]
	next, sum := "wrong text", "wrong summary"
	if _, err := svc.Update(ctx, service.UpdateInput{
		Namespace: "alice", ID: seed.ID, Content: &next, Summary: &sum, Tags: []string{"junk"}}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.RevertTo(ctx, service.RevertInput{Namespace: "alice", ID: seed.ID, Revision: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != seed.Content || got.Summary != "runbook location" || !slices.Equal(got.Tags, []string{"ops"}) {
		t.Fatalf("after revert: %q / %q / %v", got.Content, got.Summary, got.Tags)
	}
	if got.Authorship != seed.Authorship || got.Validation != memory.ValidationNone {
		t.Fatalf("revert changed authorship or validation: %q / %q", got.Authorship, got.Validation)
	}
	revs, _ := svc.Revisions(ctx, "alice", seed.ID)
	if len(revs) != 2 || revs[0].Seq != 2 || revs[0].Content != "wrong text" ||
		revs[0].Cause != store.RevisionRevert || revs[0].Reason != "revert to revision 1" {
		t.Fatalf("revisions after revert = %+v", revs)
	}
}

func TestRevertKeepsAssessedImportanceWhenImportanceUnchanged(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	seed := seedForUpdate(t, svc)
	if err := st.SetAssessedImportance(ctx, "alice", seed.ID, 0.9, time.Now()); err != nil {
		t.Fatal(err)
	}
	next := "edited"
	if _, err := svc.Update(ctx, service.UpdateInput{Namespace: "alice", ID: seed.ID, Content: &next}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.RevertTo(ctx, service.RevertInput{Namespace: "alice", ID: seed.ID, Revision: 1})
	if err != nil || got.AssessedImportance == nil || *got.AssessedImportance != 0.9 {
		t.Fatalf("assessed importance after revert = %v, %v; want 0.9 kept", got.AssessedImportance, err)
	}
}

// The stored validated hash matches again, so the confirmation date is shown again.
func TestRevertToConfirmedTextShowsValidatedDateAgain(t *testing.T) {
	ctx := context.Background()
	svc := newUpdateService(t)
	seed := seedForUpdate(t, svc)
	confirmed, err := svc.Validate(ctx, service.ValidateInput{
		Namespace: "alice", ID: seed.ID, Verdict: memory.ValidationConfirmed})
	if err != nil || confirmed.ShownValidatedAt() == nil {
		t.Fatalf("confirm: %v, shown=%v", err, confirmed.ShownValidatedAt())
	}
	next := "the deploy runbook lives in the platform repo"
	edited, err := svc.Update(ctx, service.UpdateInput{Namespace: "alice", ID: seed.ID, Content: &next})
	if err != nil || edited.Validation != memory.ValidationConfirmed || edited.ShownValidatedAt() != nil {
		t.Fatalf("after the edit: %v, state=%q shown=%v; want confirmed with no date shown",
			err, edited.Validation, edited.ShownValidatedAt())
	}
	back, err := svc.RevertTo(ctx, service.RevertInput{Namespace: "alice", ID: seed.ID, Revision: 1})
	if err != nil || back.ShownValidatedAt() == nil || !back.ShownValidatedAt().Equal(*confirmed.ValidatedAt) {
		t.Fatalf("after the revert: %v, shown=%v; want the original confirmation date %v",
			err, back.ShownValidatedAt(), confirmed.ValidatedAt)
	}
	// Reverting to the edited (never confirmed) text hides it again.
	again, err := svc.RevertTo(ctx, service.RevertInput{Namespace: "alice", ID: seed.ID, Revision: 2})
	if err != nil || again.Content != next || again.ShownValidatedAt() != nil {
		t.Fatalf("revert to unconfirmed text: %v, %q, shown=%v", err, again.Content, again.ShownValidatedAt())
	}
}

func TestRevertDoesNotReopenInvalidMemory(t *testing.T) {
	ctx := context.Background()
	svc := newUpdateService(t)
	seed := seedForUpdate(t, svc)
	next := "wrong text"
	if _, err := svc.Update(ctx, service.UpdateInput{Namespace: "alice", ID: seed.ID, Content: &next}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Validate(ctx, service.ValidateInput{
		Namespace: "alice", ID: seed.ID, Verdict: memory.ValidationInvalid, Reason: "refuted"}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.RevertTo(ctx, service.RevertInput{Namespace: "alice", ID: seed.ID, Revision: 1})
	if err != nil || got.Content != seed.Content || got.Validation != memory.ValidationInvalid || got.ValidTo == nil {
		t.Fatalf("revert of an invalid memory: %v, %+v; want the text restored and the row still invalid and closed",
			err, got)
	}
}

// Forgetting is a hard delete and takes the revisions; superseding keeps them.
func TestForgetRemovesRevisionsAndSupersedeKeepsThem(t *testing.T) {
	ctx := context.Background()
	svc := newUpdateService(t)
	edit := func(id string) {
		t.Helper()
		next := "edited " + id
		if _, err := svc.Update(ctx, service.UpdateInput{Namespace: "alice", ID: id, Content: &next}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"gone", "kept"} {
		if _, err := svc.Remember(ctx, service.RememberInput{
			Namespace: "alice", ID: id, Content: "original " + id, Tier: memory.TierSemantic}); err != nil {
			t.Fatal(err)
		}
		edit(id)
	}
	if err := svc.Forget(ctx, "alice", "gone"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Revisions(ctx, "alice", "gone"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("revisions of a forgotten memory: %v, want ErrNotFound", err)
	}
	// The same id written again starts with no history: nothing survived the delete.
	if _, err := svc.Remember(ctx, service.RememberInput{
		Namespace: "alice", ID: "gone", Content: "a new fact under the old id", Tier: memory.TierSemantic}); err != nil {
		t.Fatal(err)
	}
	if revs, err := svc.Revisions(ctx, "alice", "gone"); err != nil || len(revs) != 0 {
		t.Fatalf("revisions after forget and rewrite = %d, %v; want 0", len(revs), err)
	}
	if err := svc.Supersede(ctx, "alice", "kept", "gone"); err != nil {
		t.Fatal(err)
	}
	if revs, err := svc.Revisions(ctx, "alice", "kept"); err != nil || len(revs) != 1 || revs[0].Content != "original kept" {
		t.Fatalf("revisions of a superseded memory = %+v, %v; want the one from before", revs, err)
	}
}

// Fixed ids so the prefixes are known, as TestGetIDPrefixAmbiguous does.
func TestRevertResolvesIDPrefix(t *testing.T) {
	ctx := context.Background()
	svc := newUpdateService(t)
	ids := []string{
		"cafe0001-1111-4000-8000-000000000001", // unique under "cafe0001"
		"deadbeef-1111-4000-8000-000000000001", // these two collide under "deadbeef"
		"deadbeef-2222-4000-8000-000000000002",
	}
	for _, id := range ids {
		if _, err := svc.Remember(ctx, service.RememberInput{
			Namespace: "alice", ID: id, Content: "original " + id, Tier: memory.TierSemantic}); err != nil {
			t.Fatal(err)
		}
		next := "edited " + id
		if _, err := svc.Update(ctx, service.UpdateInput{Namespace: "alice", ID: id, Content: &next}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := svc.RevertTo(ctx, service.RevertInput{Namespace: "alice", ID: "cafe0001", Revision: 1})
	if err != nil || got.ID != ids[0] || got.Content != "original "+ids[0] {
		t.Fatalf("unique prefix: %+v, %v", got, err)
	}
	var amb *service.AmbiguousIDError
	if _, err := svc.RevertTo(ctx, service.RevertInput{Namespace: "alice", ID: "deadbeef", Revision: 1}); !errors.As(err, &amb) {
		t.Fatalf("ambiguous prefix: %v, want *AmbiguousIDError", err)
	}
	for _, id := range ids[1:] {
		if m, _ := svc.Get(ctx, "alice", id); m.Content != "edited "+id {
			t.Errorf("an ambiguous prefix wrote to %s: %q", id, m.Content)
		}
	}
	// A prefix does not cross namespaces.
	if _, err := svc.RevertTo(ctx, service.RevertInput{Namespace: "bob", ID: "cafe0001", Revision: 1}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("prefix from another namespace: %v, want ErrNotFound", err)
	}
}

// A revert restores text, never trust: the row keeps the authorship it has now.
func TestRevertKeepsCurrentAuthorship(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	seed := seedForUpdate(t, svc) // authorship agent
	next := "edited"
	if _, err := svc.Update(ctx, service.UpdateInput{Namespace: "alice", ID: seed.ID, Content: &next}); err != nil {
		t.Fatal(err)
	}
	// The row is now captured (written at store level, as an import or an older binary could);
	// revision 1 was taken while it read agent.
	cur, _ := st.Get(ctx, "alice", seed.ID)
	cur.Authorship = memory.AuthorshipCaptured
	cur.Embedding, _ = embed.EmbedOne(ctx, embedtest.New(dims), cur.Content)
	if err := st.Upsert(ctx, cur); err != nil {
		t.Fatal(err)
	}
	got, err := svc.RevertTo(ctx, service.RevertInput{Namespace: "alice", ID: seed.ID, Revision: 1})
	if err != nil || got.Content != seed.Content {
		t.Fatalf("revert: %+v, %v", got, err)
	}
	stored, _ := st.Get(ctx, "alice", seed.ID)
	if stored.Authorship != memory.AuthorshipCaptured {
		t.Fatalf("authorship after revert = %q, want captured: a revert must not raise it to the revision's %q",
			stored.Authorship, memory.AuthorshipAgent)
	}
}

func TestRevertMissingRevisionIsNotFound(t *testing.T) {
	svc := newUpdateService(t)
	seed := seedForUpdate(t, svc)
	_, err := svc.RevertTo(context.Background(), service.RevertInput{Namespace: "alice", ID: seed.ID, Revision: 9})
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	_, err = svc.RevertTo(context.Background(), service.RevertInput{Namespace: "alice", ID: "nope", Revision: 1})
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	_, err = svc.RevertTo(context.Background(), service.RevertInput{Namespace: "alice", ID: seed.ID, Revision: 0})
	if !errors.Is(err, service.ErrInvalidInput) {
		t.Fatalf("revision 0: err = %v, want ErrInvalidInput", err)
	}
}
