package maintenance

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

const wmDims = 64

// searchCountingStore counts vector searches: the per-anchor work a pass does
// for a namespace it clusters and does not do for one it skips.
type searchCountingStore struct {
	*sqlitevec.Store
	searches int
	failList string // namespace whose List fails
}

func (s *searchCountingStore) List(ctx context.Context, ns string, f store.Filter, limit int) ([]*memory.Memory, error) {
	if ns == s.failList {
		return nil, errors.New("list failed")
	}
	return s.Store.List(ctx, ns, f, limit)
}

func (s *searchCountingStore) VectorSearch(ctx context.Context, ns string, vec []float32, f store.Filter, k int) ([]store.Scored, error) {
	s.searches++
	return s.Store.VectorSearch(ctx, ns, vec, f, k)
}

type wmFixture struct {
	t   *testing.T
	st  *searchCountingStore
	emb *embedtest.Fake
	job *DedupJob
}

func newWMFixture(t *testing.T) *wmFixture {
	t.Helper()
	inner, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "m.db"), wmDims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = inner.Close() })
	f := &wmFixture{t: t, st: &searchCountingStore{Store: inner}, emb: embedtest.New(wmDims)}
	f.job = f.newJob(0.9)
	return f
}

func (f *wmFixture) newJob(similarity float64) *DedupJob {
	return NewDedupJob(f.st, f.emb, store.NopMetrics(), slog.New(slog.NewTextHandler(io.Discard, nil)),
		time.Hour, DedupOptions{Similarity: similarity})
}

// put stores a memory with a fixed old timestamp, with or without its vector.
func (f *wmFixture) put(ns, id, content string, withVector bool) {
	f.t.Helper()
	ts := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := &memory.Memory{
		ID: id, Namespace: ns, Tier: memory.TierSemantic, Content: content, Importance: 0.5,
		CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts,
	}
	if withVector {
		m.Embedding = f.vec(content)
	}
	if err := f.st.Upsert(context.Background(), m); err != nil {
		f.t.Fatalf("upsert %s: %v", id, err)
	}
}

func (f *wmFixture) vec(content string) []float32 {
	f.t.Helper()
	v, err := f.emb.Embed(context.Background(), []string{content})
	if err != nil {
		f.t.Fatalf("embed: %v", err)
	}
	return v[0]
}

// pass runs one periodic pass and returns how many vector searches it made.
func (f *wmFixture) pass() int {
	before := f.st.searches
	f.job.pass(context.Background())
	return f.st.searches - before
}

func (f *wmFixture) live() int {
	f.t.Helper()
	n, err := f.st.Count(context.Background(), "ns", store.Filter{Now: time.Now()})
	if err != nil {
		f.t.Fatalf("count: %v", err)
	}
	return n
}

const (
	wmFact  = "the deploy pipeline uses blue green rollouts"
	wmOther = "ferns reproduce via spores"
	wmThird = "the billing worker pool is capped at forty"
)

// A pass searches only from rows no earlier pass has compared.
func TestDedupJobSkipsUnchangedNamespace(t *testing.T) {
	f := newWMFixture(t)
	f.put("ns", "a", wmFact, true)
	f.put("ns", "c", wmOther, true)

	if got := f.pass(); got != 2 {
		t.Fatalf("first pass made %d vector searches, want one per memory (2)", got)
	}
	if got := f.pass(); got != 0 {
		t.Fatalf("second pass over unchanged rows made %d vector searches, want 0", got)
	}
	f.put("ns", "d", wmThird, true)
	if got := f.pass(); got != 1 {
		t.Fatalf("pass after a new memory made %d vector searches, want 1", got)
	}
	f.put("ns", "e", wmFact, true) // duplicates "a", which is not searched again
	if got, live := f.pass(), f.live(); got != 1 || live != 3 {
		t.Fatalf("pass after a duplicate made %d searches and left %d memories, want 1 and 3", got, live)
	}
}

// The writes that do not advance updated_at must still end the skip. Each case
// starts from a namespace found clean, makes one such write that brings a
// duplicate of "a" into view, and expects the next pass to collapse the pair
// exactly as a pass with no watermark would.
func TestDedupJobWatermarkSeesWritesThatKeepUpdatedAt(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		seed  func(f *wmFixture)
		write func(f *wmFixture)
	}{
		{
			name: "restore",
			seed: func(f *wmFixture) {
				f.put("ns", "b", wmFact, true)
				if err := f.st.SetSuperseded(ctx, "ns", "b", "c"); err != nil {
					t.Fatalf("supersede: %v", err)
				}
			},
			write: func(f *wmFixture) {
				if err := f.st.Restore(ctx, "ns", "b"); err != nil {
					t.Fatalf("restore: %v", err)
				}
			},
		},
		{
			name: "moved in",
			seed: func(f *wmFixture) { f.put("elsewhere", "b", wmFact, true) },
			write: func(f *wmFixture) {
				if _, err := f.st.Reassign(ctx, "elsewhere", []string{"b"}, "ns"); err != nil {
					t.Fatalf("reassign: %v", err)
				}
			},
		},
		{
			name: "one moved out and one moved in",
			seed: func(f *wmFixture) { f.put("elsewhere", "b", wmFact, true) },
			write: func(f *wmFixture) {
				if _, err := f.st.Reassign(ctx, "ns", []string{"c"}, "elsewhere"); err != nil {
					t.Fatalf("reassign out: %v", err)
				}
				if _, err := f.st.Reassign(ctx, "elsewhere", []string{"b"}, "ns"); err != nil {
					t.Fatalf("reassign in: %v", err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWMFixture(t)
			f.put("ns", "a", wmFact, true)
			f.put("ns", "c", wmOther, true)
			tc.seed(f)
			f.pass()
			if got := f.pass(); got != 0 {
				t.Fatalf("namespace not found clean before the write: %d searches", got)
			}
			before := f.live()
			tc.write(f)
			before = max(before, f.live())
			if got := f.pass(); got == 0 {
				t.Fatal("pass after the write skipped the namespace")
			}
			if got := f.live(); got != before-1 {
				t.Fatalf("live memories after the pass = %d, want the duplicate pair collapsed to %d", got, before-1)
			}
		})
	}
}

// A row leaving needs no search: the ones that stay were compared already.
func TestDedupJobWatermarkSeesSupersede(t *testing.T) {
	f := newWMFixture(t)
	f.put("ns", "a", wmFact, true)
	f.put("ns", "c", wmOther, true)
	f.put("ns", "d", wmThird, true)
	f.pass()
	if got := f.pass(); got != 0 {
		t.Fatalf("namespace not found clean: %d searches", got)
	}
	if err := f.st.SetSuperseded(context.Background(), "ns", "d", "a"); err != nil {
		t.Fatalf("supersede: %v", err)
	}
	if got := f.pass(); got != 0 {
		t.Fatalf("pass after a supersede made %d vector searches, want 0", got)
	}
}

// A memory with no stored vector is never recorded, so the vector arriving
// later (which leaves updated_at alone) cannot be missed.
func TestDedupJobWatermarkWaitsForVectors(t *testing.T) {
	ctx := context.Background()
	f := newWMFixture(t)
	f.put("ns", "a", wmFact, true)
	f.put("ns", "c", wmOther, false)

	for i, want := range []int{2, 1} {
		if got := f.pass(); got != want {
			t.Fatalf("pass %d with a vectorless memory made %d vector searches, want %d", i+1, got, want)
		}
	}
	ok, err := f.st.SetEmbeddingIfUnchanged(ctx, "ns", "c", memory.Fingerprint(wmOther), f.vec(wmOther), store.RepairNone)
	if err != nil || !ok {
		t.Fatalf("set embedding: ok=%v err=%v", ok, err)
	}
	if got := f.pass(); got != 1 {
		t.Fatalf("pass after the vector landed made %d vector searches, want 1", got)
	}
	if got := f.pass(); got != 0 {
		t.Fatalf("pass with every vector stored and nothing changed made %d vector searches, want 0", got)
	}
}

// Marks made under one set of options say nothing about another.
func TestDedupJobWatermarkIsPerOptions(t *testing.T) {
	f := newWMFixture(t)
	f.put("ns", "a", wmFact, true)
	f.put("ns", "c", wmOther, true)
	f.pass()
	if got := f.pass(); got != 0 {
		t.Fatalf("namespace not found clean: %d searches", got)
	}
	f.job = f.newJob(0.5)
	if got := f.pass(); got != 2 {
		t.Fatalf("pass under a different similarity made %d vector searches, want 2", got)
	}
}

// The signature names the values a pass runs with, not the zeros a caller left
// for the defaults to fill.
func TestDedupSignatureUsesEffectiveOptions(t *testing.T) {
	f := newWMFixture(t)
	ctx := context.Background()
	zero := dedupSignature(ctx, f.st, f.emb, DedupOptions{}.withDefaults())
	explicit := dedupSignature(ctx, f.st, f.emb, DedupOptions{
		Similarity: defaultDedupSimilarity, MinClusterSize: defaultDedupMinClusterSize,
		NeighboursPerAnchor: defaultDedupNeighboursAnchor,
	})
	if zero != explicit {
		t.Fatalf("signature of defaulted options %q differs from the explicit defaults %q", zero, explicit)
	}
}

// The survivor of a cluster is searched again, and the one-shot Dedup neither
// reads nor writes the watermark.
func TestDedupWatermarkResearchesSurvivorsAndIsOnlyForTheJob(t *testing.T) {
	ctx := context.Background()
	f := newWMFixture(t)
	f.put("ns", "a", wmFact, true)
	f.put("ns", "b", wmFact, true)
	f.put("ns", "c", wmOther, true)

	if _, err := Dedup(ctx, f.st, f.emb, DedupOptions{Similarity: 0.9, DryRun: true}); err != nil {
		t.Fatalf("one-shot dedup: %v", err)
	}
	if v, err := f.st.Meta(ctx, store.MetaDedupWatermark); err != nil || v != "" {
		t.Fatalf("watermark after a one-shot dedup = %q, %v; want none", v, err)
	}

	f.pass() // collapses a and b
	if got := f.live(); got != 2 {
		t.Fatalf("live after the first pass = %d, want 2", got)
	}
	if got := f.pass(); got != 1 {
		t.Fatalf("pass after one that tombstoned made %d vector searches, want 1", got)
	}
	if got := f.pass(); got != 0 {
		t.Fatalf("pass after a clean one made %d vector searches, want 0", got)
	}
}

// Rows similar to each other but too few to act on are searched again, so a
// later arrival completes their cluster.
func TestDedupWatermarkCompletesASmallCluster(t *testing.T) {
	f := newWMFixture(t)
	f.job.opts.MinClusterSize = 3
	f.put("ns", "a", wmFact, true)
	f.put("ns", "b", wmFact, true)
	f.put("ns", "c", wmOther, true)
	f.pass()
	if got := f.pass(); got != 2 {
		t.Fatalf("pass over an undersized cluster made %d vector searches, want its 2 members", got)
	}
	f.put("ns", "d", wmFact, true)
	f.pass()
	if got := f.live(); got != 2 {
		t.Fatalf("live = %d, want the cluster of three collapsed (2)", got)
	}
}

// A changed authorship rank changes which rows may merge, so it ends the skip.
func TestDedupRowHashCoversAuthorship(t *testing.T) {
	m := &memory.Memory{ID: "a", Content: wmFact, Authorship: memory.AuthorshipImported}
	before := hashRow(m)
	m.Authorship = memory.AuthorshipAgent
	if hashRow(m) == before {
		t.Fatal("hash ignores the authorship rank")
	}
}

// A pass that could not read a namespace leaves its record in place.
func TestDedupWatermarkSurvivesAFailedNamespace(t *testing.T) {
	f := newWMFixture(t)
	for _, ns := range []string{"ns", "other"} {
		f.put(ns, ns+"-a", wmFact, true)
		f.put(ns, ns+"-c", wmOther, true)
	}
	f.pass()
	f.st.failList = "ns"
	f.pass()
	f.st.failList = ""
	if got := f.pass(); got != 0 {
		t.Fatalf("pass after a failed one made %d vector searches, want 0", got)
	}
}
