package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/store"
)

// A durable write runs on DurableCtx's detached context, so the revision cause
// set on the request context must survive that hop or the revision is recorded
// as a plain write.
func TestRevisionCauseSurvivesDurableCtx(t *testing.T) {
	if _, ok := store.RevisionCauseFrom(context.Background()); ok {
		t.Fatal("a bare context reported a revision cause")
	}
	want := store.RevisionCause{
		Cause: store.RevisionConsolidate, Actor: "alice", ActorKind: "key", Reason: "merge",
		At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	parent, cancel := context.WithCancel(store.WithRevisionCause(context.Background(), want))
	dctx, dcancel := store.DurableCtx(parent)
	defer dcancel()
	cancel()
	if dctx.Err() != nil {
		t.Fatalf("durable context cancelled with its parent: %v", dctx.Err())
	}
	got, ok := store.RevisionCauseFrom(dctx)
	if !ok || got != want {
		t.Fatalf("RevisionCauseFrom(DurableCtx) = %+v, %v; want %+v", got, ok, want)
	}
	bg := context.WithoutCancel(parent)
	if got, ok := store.RevisionCauseFrom(bg); !ok || got != want {
		t.Fatalf("RevisionCauseFrom(WithoutCancel) = %+v, %v; want %+v", got, ok, want)
	}
}
