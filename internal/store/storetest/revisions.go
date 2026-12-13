package storetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// testRevisions pins revision capture inside Upsert: a content or summary
// change snapshots the stored row, nothing else does, the per-memory cap is
// enforced in the write, and the namespace join, cascade and prune rules hold.
func testRevisions(t *testing.T, st store.Store, dims int) { //nolint:gocyclo // one walk over shared fixtures
	rs, ok := st.(store.RevisionStore)
	if !ok {
		t.Skip("store does not implement store.RevisionStore")
	}
	ctx := context.Background()
	drop := func(t *testing.T, ns string) {
		t.Helper()
		if _, err := st.DeleteNamespace(ctx, ns); err != nil {
			t.Fatalf("clear namespace %s: %v", ns, err)
		}
	}
	list := func(t *testing.T, ns, mid string) []store.Revision {
		t.Helper()
		out, err := rs.ListRevisions(ctx, ns, mid, 0)
		if err != nil {
			t.Fatalf("list revisions: %v", err)
		}
		return out
	}
	// edit re-upserts m with new content under cause c.
	edit := func(t *testing.T, m *memory.Memory, content string, c store.RevisionCause) {
		t.Helper()
		m.Content, m.Embedding = content, vec(dims, 1)
		if err := st.Upsert(store.WithRevisionCause(ctx, c), m); err != nil {
			t.Fatalf("upsert: %v", err)
		}
	}

	t.Run("ContentChangeSnapshotsPriorVersion", func(t *testing.T) {
		ns := freshNS(t, st)
		drop(t, ns+"-other")
		conf := 0.7
		m := mem(ns, "a", "v1", vec(dims, 1))
		m.Summary, m.Tags, m.Confidence = "s1", []string{"a"}, &conf
		m.Authorship = memory.AuthorshipAgent
		m.Citations = []memory.Citation{{Path: "a.go", LineStart: 3}}
		mustUpsert(t, st, m)
		if got := list(t, ns, m.ID); len(got) != 0 {
			t.Fatalf("insert wrote %d revisions, want 0", len(got))
		}
		at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		if err := st.ApplyVerdict(ctx, ns, m.ID, store.Verdict{
			State: memory.ValidationConfirmed, At: at, Hash: memory.ValidationHash("v1", "s1"),
		}); err != nil {
			t.Fatalf("verdict: %v", err)
		}
		m.Tags = []string{"b"}
		edit(t, m, "v2", store.RevisionCause{
			Cause: store.RevisionUpdate, Actor: "rev-editor", ActorKind: "key", Reason: "fix", At: at})

		got := list(t, ns, m.ID)
		if len(got) != 1 {
			t.Fatalf("revisions = %d, want 1", len(got))
		}
		r := got[0]
		if r.MemoryID != m.ID || r.Seq != 1 || r.Content != "v1" || r.Summary != "s1" || !slices.Equal(r.Tags, []string{"a"}) ||
			r.Importance != 0.5 || r.Confidence == nil || *r.Confidence != 0.7 ||
			r.Authorship != memory.AuthorshipAgent ||
			len(r.Citations) != 1 || r.Citations[0].Path != "a.go" || r.Citations[0].LineStart != 3 ||
			r.Validation != memory.ValidationConfirmed || r.ValidatedAt == nil || !r.ValidatedAt.Equal(at) {
			t.Fatalf("snapshot = %+v", r)
		}
		if r.Cause != store.RevisionUpdate || r.Actor != "rev-editor" || r.ActorKind != "key" || r.Reason != "fix" || !r.ChangedAt.Equal(at) {
			t.Fatalf("attribution = %+v", r)
		}
		one, err := rs.GetRevision(ctx, ns, m.ID, 1)
		if err != nil || one.Content != "v1" {
			t.Fatalf("GetRevision = %+v, %v", one, err)
		}
		if _, err := rs.GetRevision(ctx, ns, m.ID, 2); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("missing seq: %v, want ErrNotFound", err)
		}
		if _, err := rs.GetRevision(ctx, ns+"-other", m.ID, 1); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("wrong namespace: %v, want ErrNotFound", err)
		}
		if got := list(t, ns+"-other", m.ID); len(got) != 0 {
			t.Fatalf("wrong namespace listed %d revisions", len(got))
		}
	})

	t.Run("SummaryChangeAloneIsRecorded", func(t *testing.T) {
		ns := freshNS(t, st)
		m := mem(ns, "a", "same", vec(dims, 1))
		m.Summary = "old"
		mustUpsert(t, st, m)
		m.Summary = "new"
		mustUpsert(t, st, m)
		got := list(t, ns, m.ID)
		if len(got) != 1 || got[0].Summary != "old" || got[0].Cause != store.RevisionWrite {
			t.Fatalf("got %+v, want one revision with summary old and cause write", got)
		}
		if d := time.Since(got[0].ChangedAt); d < -time.Second || d > time.Minute {
			t.Fatalf("ChangedAt = %v, want the store's clock", got[0].ChangedAt)
		}
	})

	t.Run("TagMetadataAndVectorEditsWriteNothing", func(t *testing.T) {
		ns := freshNS(t, st)
		m := mem(ns, "a", "stable", vec(dims, 1))
		mustUpsert(t, st, m)
		m.Tags, m.Metadata, m.Importance = []string{"x"}, map[string]any{"k": "v"}, 0.9
		m.Embedding, m.Chunks = vec(dims, 0, 1), []memory.Chunk{}
		mustUpsert(t, st, m)
		if got := list(t, ns, m.ID); len(got) != 0 {
			t.Fatalf("a tag, metadata, importance and vector edit wrote %d revisions, want 0", len(got))
		}
	})

	t.Run("CapIsEnforcedInTheWrite", func(t *testing.T) {
		capper, ok := st.(interface{ SetRevisionCap(int) })
		if !ok {
			t.Skip("store has no SetRevisionCap")
		}
		capper.SetRevisionCap(3)
		t.Cleanup(func() { capper.SetRevisionCap(store.DefaultRevisionMaxPerMemory) })
		ns := freshNS(t, st)
		m := mem(ns, "a", "v0", vec(dims, 1))
		mustUpsert(t, st, m)
		for i := 1; i <= 5; i++ {
			edit(t, m, fmt.Sprintf("v%d", i), store.RevisionCause{})
		}
		got := list(t, ns, m.ID)
		if len(got) != 3 || got[0].Seq != 5 || got[1].Seq != 4 || got[2].Seq != 3 || got[0].Content != "v4" {
			t.Fatalf("got %+v, want seqs 5,4,3 newest first with the newest holding v4", got)
		}
		if lim, err := rs.ListRevisions(ctx, ns, m.ID, 2); err != nil || len(lim) != 2 || lim[0].Seq != 5 {
			t.Fatalf("limit 2 = %+v, %v; want seqs 5,4", lim, err)
		}
	})

	// The invalid-row guard and revision capture do not interfere: a stale snapshot that changes
	// the text of an invalid row is recorded and rewrites the text, and the row stays closed.
	t.Run("InvalidRowIsSnapshottedAndStaysClosed", func(t *testing.T) {
		ns := freshNS(t, st)
		m := mem(ns, "a", "v1", vec(dims, 1))
		mustUpsert(t, st, m)
		at := time.Now().UTC().Truncate(time.Millisecond)
		if err := st.ApplyVerdict(ctx, ns, m.ID, store.Verdict{State: memory.ValidationInvalid, At: at}); err != nil {
			t.Fatalf("verdict: %v", err)
		}
		edit(t, m, "v2", store.RevisionCause{}) // m was read before the verdict: ValidTo is nil
		got := list(t, ns, m.ID)
		if len(got) != 1 || got[0].Content != "v1" || got[0].Validation != memory.ValidationInvalid {
			t.Fatalf("revisions = %+v, want one holding v1 with validation invalid", got)
		}
		cur, err := st.Get(ctx, ns, m.ID)
		if err != nil || cur.Content != "v2" || cur.Validation != memory.ValidationInvalid ||
			cur.ValidTo == nil || !cur.ValidTo.Equal(at) {
			t.Fatalf("row = %+v, %v; want content v2, still invalid and closed at %v", cur, err, at)
		}
	})

	// A soft removal keeps the revisions; only a hard delete drops them.
	t.Run("TombstoneKeepsRevisions", func(t *testing.T) {
		ns := freshNS(t, st)
		m := mem(ns, "a", "v1", vec(dims, 1))
		mustUpsert(t, st, m)
		edit(t, m, "v2", store.RevisionCause{})
		if err := st.SetSuperseded(ctx, ns, m.ID, id(ns, "other")); err != nil {
			t.Fatal(err)
		}
		if got := list(t, ns, m.ID); len(got) != 1 || got[0].Content != "v1" {
			t.Fatalf("revisions of a tombstoned memory = %+v, want the one from before", got)
		}
	})

	// Orphaned revisions would be invisible through the namespace join, so each
	// delete path is checked by writing the same id again: an orphan would reappear.
	for _, del := range []struct {
		name string
		do   func(ns string, m *memory.Memory) error
	}{
		{"Delete", func(ns string, m *memory.Memory) error { return st.Delete(ctx, ns, m.ID) }},
		{"DeleteIfExpiredBefore", func(ns string, m *memory.Memory) error {
			return st.DeleteIfExpiredBefore(ctx, ns, m.ID, time.Now().Add(time.Hour))
		}},
		{"DeleteNamespace", func(ns string, _ *memory.Memory) error { _, err := st.DeleteNamespace(ctx, ns); return err }},
	} {
		t.Run("CascadeOn"+del.name, func(t *testing.T) {
			ns := freshNS(t, st)
			m := mem(ns, "a", "v1", vec(dims, 1))
			exp := time.Now().Add(-time.Minute)
			m.ExpiresAt = &exp
			mustUpsert(t, st, m)
			edit(t, m, "v2", store.RevisionCause{})
			if got := list(t, ns, m.ID); len(got) != 1 {
				t.Fatalf("before %s: %d revisions, want 1", del.name, len(got))
			}
			if err := del.do(ns, m); err != nil {
				t.Fatalf("%s: %v", del.name, err)
			}
			mustUpsert(t, st, mem(ns, "a", "reborn", vec(dims, 1)))
			if got := list(t, ns, m.ID); len(got) != 0 {
				t.Fatalf("%d revisions survived %s", len(got), del.name)
			}
		})
	}

	t.Run("ReassignKeepsRevisions", func(t *testing.T) {
		ns := freshNS(t, st)
		to := ns + "-to"
		drop(t, to)
		m := mem(ns, "a", "v1", vec(dims, 1))
		mustUpsert(t, st, m)
		edit(t, m, "v2", store.RevisionCause{})
		if _, err := st.Reassign(ctx, ns, []string{m.ID}, to); err != nil {
			t.Fatal(err)
		}
		if len(list(t, to, m.ID)) != 1 || len(list(t, ns, m.ID)) != 0 {
			t.Fatal("revisions did not follow the memory to its new namespace")
		}
	})

	t.Run("Prune", func(t *testing.T) {
		ns := freshNS(t, st)
		now := time.Now().UTC().Truncate(time.Millisecond)
		m := mem(ns, "a", "v0", vec(dims, 1))
		mustUpsert(t, st, m)
		edit(t, m, "v1", store.RevisionCause{At: now.Add(-200 * 24 * time.Hour)})
		edit(t, m, "v2", store.RevisionCause{At: now.Add(-24 * time.Hour)})
		edit(t, m, "v3", store.RevisionCause{At: now})
		if n, err := rs.PruneRevisions(ctx, now.Add(-4320*time.Hour), 0); err != nil || n < 1 {
			t.Fatalf("age prune = %d, %v; want at least 1", n, err)
		}
		if got := list(t, ns, m.ID); len(got) != 2 || got[0].Seq != 3 || got[1].Seq != 2 {
			t.Fatalf("after age prune: %+v, want seqs 3,2", got)
		}
		if _, err := rs.PruneRevisions(ctx, time.Time{}, 1); err != nil {
			t.Fatal(err)
		}
		if got := list(t, ns, m.ID); len(got) != 1 || got[0].Seq != 3 {
			t.Fatalf("after cap prune: %+v, want seq 3 only", got)
		}
	})

	// The age prune never takes a memory's highest seq: seq is MAX+1, so an
	// emptied history would hand a seq the user already saw to a new revision.
	t.Run("AgePruneKeepsNewest", func(t *testing.T) {
		ns := freshNS(t, st)
		now := time.Now().UTC().Truncate(time.Millisecond)
		m := mem(ns, "a", "v0", vec(dims, 1))
		mustUpsert(t, st, m)
		edit(t, m, "v1", store.RevisionCause{At: now.Add(-200 * 24 * time.Hour)})
		edit(t, m, "v2", store.RevisionCause{At: now.Add(-190 * 24 * time.Hour)})
		if _, err := rs.PruneRevisions(ctx, now.Add(-4320*time.Hour), 0); err != nil {
			t.Fatal(err)
		}
		if got := list(t, ns, m.ID); len(got) != 1 || got[0].Seq != 2 {
			t.Fatalf("after age prune: %+v, want seq 2 only", got)
		}
		edit(t, m, "v3", store.RevisionCause{At: now})
		if got := list(t, ns, m.ID); len(got) != 2 || got[0].Seq != 3 {
			t.Fatalf("after next edit: %+v, want newest seq 3", got)
		}
	})
}
