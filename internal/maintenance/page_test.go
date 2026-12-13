package maintenance_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// smallPages caps every paged listing at limit rows and records the ids each
// page returned, so a test can walk many pages over a few rows and check that
// no row was listed twice.
type smallPages struct {
	store.Store
	limit int
	seen  map[string]int
	pages int
}

func (s *smallPages) record(page []*memory.Memory, err error) ([]*memory.Memory, error) {
	if len(page) > 0 {
		s.pages++
	}
	for _, m := range page {
		s.seen[m.ID]++
	}
	return page, err
}

func (s *smallPages) ListPage(ctx context.Context, ns string, f store.Filter, after string, limit int) ([]*memory.Memory, error) {
	return s.record(s.Store.ListPage(ctx, ns, f, after, min(limit, s.limit)))
}

func (s *smallPages) ListDemotable(ctx context.Context, by, now time.Time, after string, limit int) ([]*memory.Memory, error) {
	return s.record(s.Store.ListDemotable(ctx, by, now, after, min(limit, s.limit)))
}

func (s *smallPages) ListTombstoned(ctx context.Context, by time.Time, after string, limit int) ([]*memory.Memory, error) {
	return s.record(s.Store.ListTombstoned(ctx, by, after, min(limit, s.limit)))
}

func (s *smallPages) checkOnce(t *testing.T, want int) {
	t.Helper()
	if len(s.seen) != want {
		t.Fatalf("listed %d distinct rows, want %d", len(s.seen), want)
	}
	if s.pages < 2 {
		t.Fatalf("the walk read %d pages; the test needs several", s.pages)
	}
	for id, n := range s.seen {
		if n != 1 {
			t.Errorf("%s listed %d times", id, n)
		}
	}
}

// seedOld stores n durable, never-recalled, low-confidence rows tagged
// import:x, last updated long ago: candidates for demotion and forget-by-tag.
func seedOld(t *testing.T, st *sqlitevec.Store, now time.Time, ids ...string) {
	t.Helper()
	old := now.Add(-100 * 24 * time.Hour)
	low := 0.1
	for _, id := range ids {
		m := &memory.Memory{
			ID: id, Namespace: "ns", Tier: memory.TierSemantic, Content: "row " + id,
			Importance: 0.5, Confidence: &low, CreatedAt: old, UpdatedAt: old,
			LastAccessedAt: old, Embedding: []float32{1, 0, 0, 0}, Tags: []string{"import:x"},
		}
		if err := st.Upsert(context.Background(), m); err != nil {
			t.Fatal(err)
		}
	}
}

func rowIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("m%02d", i)
	}
	return ids
}

// The paged walks act on every row once while the rows they act on leave the
// listing behind the cursor: the cursor is the last id, not an offset, so a
// deleted, retiered or purged row cannot shift a later row out of the walk or
// bring an earlier one back.
func TestPagedWalksVisitEveryRowOnceWhileActing(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()

	t.Run("forget-by-tag", func(t *testing.T) {
		st := openStore(t)
		seedOld(t, st, now, rowIDs(10)...)
		w := &smallPages{Store: st, limit: 3, seen: map[string]int{}}
		n, err := maintenance.ForgetByTag(ctx, w, "ns", "import:x")
		if err != nil || n != 10 {
			t.Fatalf("forgot %d (%v), want 10", n, err)
		}
		w.checkOnce(t, 10)
	})

	t.Run("demotion", func(t *testing.T) {
		st := openStore(t)
		seedOld(t, st, now, rowIDs(10)...)
		w := &smallPages{Store: st, limit: 3, seen: map[string]int{}}
		n, err := maintenance.DemoteStale(ctx, w, now.Add(-24*time.Hour), now, nil)
		if err != nil || n != 10 {
			t.Fatalf("demoted %d (%v), want 10", n, err)
		}
		w.checkOnce(t, 10)
	})

	t.Run("tombstone GC", func(t *testing.T) {
		st := openStore(t)
		ids := rowIDs(10)
		seedOld(t, st, now, append(ids, "head")...)
		for _, id := range ids {
			if err := st.SetSuperseded(ctx, "ns", id, "head"); err != nil {
				t.Fatal(err)
			}
		}
		w := &smallPages{Store: st, limit: 3, seen: map[string]int{}}
		n, err := maintenance.PurgeTombstones(ctx, w, now.Add(time.Hour))
		if err != nil || n != 10 {
			t.Fatalf("purged %d (%v), want 10", n, err)
		}
		w.checkOnce(t, 10)
	})
}

// afterRead runs mutate once, right after the job's first listing returns, so
// the job acts on rows that changed underneath it.
type afterRead struct {
	store.Store
	mutate func()
}

func (a *afterRead) fire() {
	if a.mutate != nil {
		a.mutate()
		a.mutate = nil
	}
}

func (a *afterRead) List(ctx context.Context, ns string, f store.Filter, limit int) ([]*memory.Memory, error) {
	page, err := a.Store.List(ctx, ns, f, limit)
	a.fire()
	return page, err
}

func (a *afterRead) ListPage(ctx context.Context, ns string, f store.Filter, after string, limit int) ([]*memory.Memory, error) {
	page, err := a.Store.ListPage(ctx, ns, f, after, limit)
	a.fire()
	return page, err
}

func (a *afterRead) ListDemotable(ctx context.Context, by, now time.Time, after string, limit int) ([]*memory.Memory, error) {
	page, err := a.Store.ListDemotable(ctx, by, now, after, limit)
	a.fire()
	return page, err
}

func (a *afterRead) ListTombstoned(ctx context.Context, by time.Time, after string, limit int) ([]*memory.Memory, error) {
	page, err := a.Store.ListTombstoned(ctx, by, after, limit)
	a.fire()
	return page, err
}

// hookEmbedder runs hook once, when asked to embed exactly the text on.
type hookEmbedder struct {
	embed.Embedder
	on   string
	hook func()
}

func (h *hookEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if h.hook != nil && len(texts) == 1 && texts[0] == h.on {
		h.hook()
		h.hook = nil
	}
	return h.Embedder.Embed(ctx, texts)
}

// Each job decides on a row's current state rather than on its listed copy: a
// row deleted after the listing is not re-inserted by an Upsert, and a row
// restored, recalled, retagged or moved to another tier meanwhile is not acted
// on.
func TestJobsRecheckRowsChangedMidWalk(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	seed := func(t *testing.T) *sqlitevec.Store {
		st := openStore(t)
		seedOld(t, st, now, "a", "b", "c")
		return st
	}
	gone := func(t *testing.T, st store.Store, id string) {
		t.Helper()
		if _, err := st.Get(ctx, "ns", id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("deleted row %s came back: %v", id, err)
		}
	}

	t.Run("reembed skips a deleted row", func(t *testing.T) {
		st := seed(t)
		w := &afterRead{Store: st, mutate: func() { _ = st.Delete(ctx, "ns", "b") }}
		rep, err := maintenance.Reembed(ctx, w, embedtest.New(4), nil, 0, nil, nil)
		if err != nil || rep.Reembedded != 2 {
			t.Fatalf("reembedded %d (%v), want 2", rep.Reembedded, err)
		}
		gone(t, st, "b")
	})

	t.Run("reembed keeps a concurrent edit", func(t *testing.T) {
		st := seed(t)
		w := &afterRead{Store: st, mutate: func() {
			m, _ := st.Get(ctx, "ns", "b")
			m.Content, m.Tags = "edited", append(m.Tags, "kept")
			_ = st.Upsert(ctx, m)
		}}
		if _, err := maintenance.Reembed(ctx, w, embedtest.New(4), nil, 0, nil, nil); err != nil {
			t.Fatal(err)
		}
		m, err := st.Get(ctx, "ns", "b")
		if err != nil || m.Content != "edited" || len(m.Tags) != 2 {
			t.Fatalf("edit lost: %+v, %v", m, err)
		}
	})

	t.Run("reembed does not re-insert a row deleted while its edit was embedded", func(t *testing.T) {
		st := seed(t)
		w := &afterRead{Store: st, mutate: func() {
			m, _ := st.Get(ctx, "ns", "b")
			m.Content = "edited"
			_ = st.Upsert(ctx, m)
		}}
		emb := &hookEmbedder{Embedder: embedtest.New(4), on: "edited", hook: func() { _ = st.Delete(ctx, "ns", "b") }}
		rep, err := maintenance.Reembed(ctx, w, emb, nil, 0, nil, nil)
		if err != nil || rep.Reembedded != 2 {
			t.Fatalf("reembedded %d (%v), want 2", rep.Reembedded, err)
		}
		gone(t, st, "b")
	})

	t.Run("reembed embeds the index text of an edited row", func(t *testing.T) {
		st := seed(t)
		w := &afterRead{Store: st, mutate: func() {
			m, _ := st.Get(ctx, "ns", "b")
			m.Content = "edited"
			_ = st.Upsert(ctx, m)
		}}
		var asked []string
		emb := &hookEmbedder{Embedder: embedtest.New(4), on: "idx:edited", hook: func() { asked = append(asked, "idx:edited") }}
		index := func(s string) string { return "idx:" + s }
		if _, err := maintenance.Reembed(ctx, w, emb, nil, 0, index, nil); err != nil {
			t.Fatal(err)
		}
		if len(asked) != 1 {
			t.Fatal("the edited row was not embedded through indexText")
		}
	})

	t.Run("tombstone GC keeps a restored row", func(t *testing.T) {
		st := seed(t)
		for _, id := range []string{"a", "b"} {
			if err := st.SetSuperseded(ctx, "ns", id, "c"); err != nil {
				t.Fatal(err)
			}
		}
		w := &afterRead{Store: st, mutate: func() { _ = st.Restore(ctx, "ns", "b") }}
		n, err := maintenance.PurgeTombstones(ctx, w, now.Add(time.Hour))
		if err != nil || n != 1 {
			t.Fatalf("purged %d (%v), want 1", n, err)
		}
		if _, err := st.Get(ctx, "ns", "b"); err != nil {
			t.Fatalf("restored row purged: %v", err)
		}
	})

	t.Run("demotion skips a row recalled meanwhile", func(t *testing.T) {
		st := seed(t)
		w := &afterRead{Store: st, mutate: func() { _ = st.Reinforce(ctx, "ns", []string{"b"}, now, nil) }}
		n, err := maintenance.DemoteStale(ctx, w, now.Add(-24*time.Hour), now, nil)
		if err != nil || n != 2 {
			t.Fatalf("demoted %d (%v), want 2", n, err)
		}
		if m, _ := st.Get(ctx, "ns", "b"); m.Tier != memory.TierSemantic {
			t.Fatalf("recalled row demoted to %s", m.Tier)
		}
	})

	t.Run("demotion skips a deleted row", func(t *testing.T) {
		st := seed(t)
		w := &afterRead{Store: st, mutate: func() { _ = st.Delete(ctx, "ns", "b") }}
		n, err := maintenance.DemoteStale(ctx, w, now.Add(-24*time.Hour), now, nil)
		if err != nil || n != 2 {
			t.Fatalf("demoted %d (%v), want 2", n, err)
		}
		gone(t, st, "b")
	})

	t.Run("forget-by-tag keeps a row retagged meanwhile", func(t *testing.T) {
		st := seed(t)
		w := &afterRead{Store: st, mutate: func() {
			m, _ := st.Get(ctx, "ns", "b")
			m.Tags = nil
			_ = st.Upsert(ctx, m)
		}}
		n, err := maintenance.ForgetByTag(ctx, w, "ns", "import:x")
		if err != nil || n != 2 {
			t.Fatalf("forgot %d (%v), want 2", n, err)
		}
		if _, err := st.Get(ctx, "ns", "b"); err != nil {
			t.Fatalf("retagged row deleted: %v", err)
		}
	})

	t.Run("cap eviction skips a row moved to a durable tier meanwhile", func(t *testing.T) {
		st := openStore(t)
		put(t, st, "w1", memory.TierWorking, "a", 0.1)
		put(t, st, "w2", memory.TierWorking, "b", 0.5)
		put(t, st, "w3", memory.TierWorking, "c", 0.9)
		w := &afterRead{Store: st, mutate: func() { _ = st.Retier(ctx, "ns", "w1", memory.TierSemantic, nil) }}
		n, err := maintenance.EnforceShortTermCap(ctx, w, 2, now)
		if err != nil || n != 0 {
			t.Fatalf("evicted %d (%v), want 0", n, err)
		}
		if m, err := st.Get(ctx, "ns", "w1"); err != nil || m.Tier != memory.TierSemantic {
			t.Fatalf("row moved to a durable tier was evicted: %v, %v", m, err)
		}
	})
}
