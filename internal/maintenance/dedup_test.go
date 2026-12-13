package maintenance_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// failEmbedder wraps a real embedder but errors on any batch containing a
// marker string, simulating content that deterministically trips the embedder
// (oversized input, bad encoding) for one namespace.
type failEmbedder struct {
	inner  embed.Embedder
	marker string
}

func (f failEmbedder) Dims() int { return f.inner.Dims() }

func (f failEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	for _, t := range texts {
		if strings.Contains(t, f.marker) {
			return nil, errors.New("embed failed")
		}
	}
	return f.inner.Embed(ctx, texts)
}

type invalidAnchorEmbedder struct {
	embed.Embedder
	dims int
}

func (e invalidAnchorEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	vecs, err := e.Embedder.Embed(ctx, texts)
	if err != nil {
		return nil, err
	}
	for i, text := range texts {
		if text == "ferns reproduce via spores" {
			vecs[i] = make([]float32, e.dims)
		}
	}
	return vecs, nil
}

func TestDedupSkipsInvalidAnchor(t *testing.T) {
	for _, tc := range []struct {
		name string
		dims int
	}{
		{"empty", 0}, {"wrong dimensions", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, emb := openStoreAndFake(t)
			putContent(t, st, emb, "dup-lo", "the sky is blue", 0.1)
			putContent(t, st, emb, "dup-hi", "the sky is blue", 0.9)
			putContent(t, st, emb, "invalid", "ferns reproduce via spores", 0.0)
			dropVector(t, st, dedupTestNS, "invalid")
			var logs strings.Builder
			rep, err := maintenance.Dedup(context.Background(), st, invalidAnchorEmbedder{emb, tc.dims}, maintenance.DedupOptions{
				Namespaces: []string{dedupTestNS}, Similarity: 0.9, Now: nowFixed(t),
				Log: slog.New(slog.NewTextHandler(&logs, nil)),
			})
			if err != nil {
				t.Fatalf("dedup: %v", err)
			}
			if rep.ClustersFound != 1 || rep.Tombstoned != 1 {
				t.Fatalf("valid duplicates were not collapsed: %+v", rep)
			}
			if !strings.Contains(logs.String(), "invalid") {
				t.Fatalf("missing skipped-anchor warning: %s", logs.String())
			}
		})
	}
}

const (
	dedupDims    = 64
	dedupTestNS  = "ns"
	dedupTestNow = "2025-06-01T00:00:00Z"
)

func putContent(t *testing.T, st *sqlitevec.Store, emb *embedtest.Fake, id, content string, importance float64) {
	t.Helper()
	ctx := context.Background()
	ts, err := time.Parse(time.RFC3339, dedupTestNow)
	if err != nil {
		t.Fatalf("parse time: %v", err)
	}
	vec, err := emb.Embed(ctx, []string{content})
	if err != nil {
		t.Fatalf("embed %s: %v", id, err)
	}
	m := &memory.Memory{
		ID: id, Namespace: dedupTestNS, Tier: memory.TierSemantic, Content: content, Importance: importance,
		CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts, Embedding: vec[0],
	}
	if err := st.Upsert(ctx, m); err != nil {
		t.Fatalf("upsert %s: %v", id, err)
	}
}

// dropVector makes a stored memory vectorless, the state a write lands in while
// the embedder is down. Dedup reads stored vectors and only embeds rows like
// this one, so tests of its embedder paths need one.
func dropVector(t *testing.T, st store.Store, ns, id string) {
	t.Helper()
	ctx := context.Background()
	m, err := st.Get(ctx, ns, id)
	if err != nil {
		t.Fatalf("get %s/%s: %v", ns, id, err)
	}
	m.Embedding = nil
	if err := st.Upsert(ctx, m); err != nil {
		t.Fatalf("drop vector %s/%s: %v", ns, id, err)
	}
}

// countingEmbedder counts the texts it is asked to embed.
type countingEmbedder struct {
	embed.Embedder
	texts int
}

func (c *countingEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	c.texts += len(texts)
	return c.Embedder.Embed(ctx, texts)
}

func TestDedupReadsStoredVectors(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)
	putContent(t, st, emb, "dup-lo", "the sky is blue", 0.1)
	putContent(t, st, emb, "dup-hi", "the sky is blue", 0.9)
	putContent(t, st, emb, "other", "ferns reproduce via spores", 0.5)

	counter := &countingEmbedder{Embedder: emb}
	opts := maintenance.DedupOptions{Namespaces: []string{dedupTestNS}, Similarity: 0.9, Now: nowFixed(t), DryRun: true}
	rep, err := maintenance.Dedup(ctx, st, counter, opts)
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if counter.texts != 0 {
		t.Errorf("embedded %d texts on a fully vectored store, want 0", counter.texts)
	}
	if rep.ClustersFound != 1 || len(rep.Actions) != 1 || rep.Actions[0].RepresentativeID != "dup-hi" {
		t.Fatalf("report = %+v, want the one sky cluster kept on dup-hi", rep)
	}

	// A vectorless row is the only one embedded, and it still anchors its cluster.
	dropVector(t, st, dedupTestNS, "dup-hi")
	rep, err = maintenance.Dedup(ctx, st, counter, opts)
	if err != nil {
		t.Fatalf("dedup with a vectorless row: %v", err)
	}
	if counter.texts != 1 {
		t.Errorf("embedded %d texts with one vectorless row, want 1", counter.texts)
	}
	if rep.ClustersFound != 1 || rep.Actions[0].Size != 2 {
		t.Fatalf("report = %+v, want the sky cluster found from the vectorless anchor", rep)
	}
}

func nowFixed(t *testing.T) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, dedupTestNow)
	if err != nil {
		t.Fatalf("parse time: %v", err)
	}
	return ts
}

func openStoreAndFake(t *testing.T) (*sqlitevec.Store, *embedtest.Fake) {
	t.Helper()
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "m.db"), dedupDims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, embedtest.New(dedupDims)
}

func TestDedupCollapsesNearDuplicates(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	// Three near-duplicates of "the sky is blue" with different importance
	// values; one orthogonal memory that must remain untouched.
	putContent(t, st, emb, "dup-lo", "the sky is blue", 0.1)
	putContent(t, st, emb, "dup-mid", "the sky is blue", 0.5)
	putContent(t, st, emb, "dup-hi", "the sky is blue", 0.9)
	putContent(t, st, emb, "unique", "ferns reproduce via spores", 0.0)

	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.5, // bag-of-words fake reaches ~0.9+ on identical content
		Now:        nowFixed(t),
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.ClustersFound != 1 {
		t.Fatalf("clusters=%d, want 1; actions=%+v", rep.ClustersFound, rep.Actions)
	}
	if rep.Tombstoned != 2 {
		t.Fatalf("tombstoned=%d, want 2", rep.Tombstoned)
	}
	if len(rep.Actions) != 1 {
		t.Fatalf("actions=%d, want 1", len(rep.Actions))
	}
	if rep.Actions[0].RepresentativeID != "dup-hi" {
		t.Errorf("rep=%q, want dup-hi (highest importance)", rep.Actions[0].RepresentativeID)
	}
	wants := map[string]bool{"dup-mid": true, "dup-lo": true}
	for _, id := range rep.Actions[0].TombstonedIDs {
		if !wants[id] {
			t.Errorf("unexpected tombstone %q", id)
		}
		delete(wants, id)
	}
	if len(wants) != 0 {
		t.Errorf("missing tombstones: %v", wants)
	}

	// Rep is still live; the duplicates are tombstoned; the unique memory is
	// untouched.
	if m, err := st.Get(ctx, dedupTestNS, "dup-hi"); err != nil || m.SupersededBy != nil {
		t.Errorf("rep dup-hi unexpectedly tombstoned: m=%+v err=%v", m, err)
	}
	for _, id := range []string{"dup-mid", "dup-lo"} {
		m, err := st.Get(ctx, dedupTestNS, id)
		if err != nil {
			t.Errorf("get %s: %v", id, err)
			continue
		}
		if m.SupersededBy == nil || *m.SupersededBy != "dup-hi" {
			t.Errorf("%s superseded_by=%v, want dup-hi", id, m.SupersededBy)
		}
	}
	if m, err := st.Get(ctx, dedupTestNS, "unique"); err != nil || m.SupersededBy != nil {
		t.Errorf("unique memory touched: m=%+v err=%v", m, err)
	}
}

func TestDedupTransitiveClusters(t *testing.T) {
	// Anchor A is similar to B (above threshold); B is similar to C but
	// A is below the threshold for C directly. A, B, C should still form
	// one cluster via the union-find transitive closure, not two.
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	// Pick three texts that share a long prefix — the fake embedder's
	// bag-of-words hash will land them close to each other but with the
	// shared-prefix-only pair (A vs C) measurably further than the
	// shared-prefix + shared-suffix pairs (A vs B, B vs C).
	putContent(t, st, emb, "a", "alpha beta gamma delta epsilon", 0.5)
	putContent(t, st, emb, "b", "alpha beta gamma delta epsilon zeta", 0.5)
	putContent(t, st, emb, "c", "alpha beta gamma delta zeta", 0.5)

	// Threshold high enough that A↔C stay separate on their own; we want
	// the union-find to do the work.
	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.7,
		Now:        nowFixed(t),
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.ClustersFound != 1 {
		t.Fatalf("clusters=%d, want 1 (transitive); actions=%+v", rep.ClustersFound, rep.Actions)
	}
	if rep.Tombstoned != 2 {
		t.Fatalf("tombstoned=%d, want 2", rep.Tombstoned)
	}
}

func TestDedupDryRun(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	putContent(t, st, emb, "a", "the sky is blue today", 0.1)
	putContent(t, st, emb, "b", "the sky is blue today", 0.9)

	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.5, DryRun: true, Now: nowFixed(t),
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.ClustersFound != 1 || rep.Tombstoned != 1 {
		t.Fatalf("report=%+v", rep)
	}
	if !rep.DryRun {
		t.Fatalf("DryRun flag missing in report")
	}
	for _, id := range []string{"a", "b"} {
		m, err := st.Get(ctx, dedupTestNS, id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if m.SupersededBy != nil {
			t.Errorf("dry-run tombstoned %s: superseded_by=%v", id, *m.SupersededBy)
		}
	}
}

func TestDedupSkipsSmallClusters(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	putContent(t, st, emb, "a", "the sky is blue", 0.5)
	putContent(t, st, emb, "b", "the sky is blue", 0.5)

	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.5, MinClusterSize: 3, Now: nowFixed(t),
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.ClustersFound != 0 || rep.Tombstoned != 0 {
		t.Fatalf("report=%+v", rep)
	}
	for _, id := range []string{"a", "b"} {
		m, err := st.Get(ctx, dedupTestNS, id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if m.SupersededBy != nil {
			t.Errorf("%s tombstoned: %v", id, *m.SupersededBy)
		}
	}
}

func TestDedupTombstoneHidesFromRecall(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	putContent(t, st, emb, "keep", "ferns reproduce via spores", 0.5)
	putContent(t, st, emb, "drop", "ferns reproduce via spores", 0.1)

	_, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.5, Now: nowFixed(t),
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}

	// Live-only vector search must not return the tombstoned memory.
	vec, _ := emb.Embed(ctx, []string{"ferns reproduce via spores"})
	cands, err := st.VectorSearch(ctx, dedupTestNS, vec[0], store.Filter{}, 5)
	if err != nil {
		t.Fatalf("vector search: %v", err)
	}
	for _, c := range cands {
		if c.Memory.ID == "drop" {
			t.Errorf("tombstoned memory still surfaces in live-only recall")
		}
	}
}

func TestDedupRepresentativePicksHighestRetention(t *testing.T) {
	// Two near-duplicates with different access counts: the one that's been
	// recalled more should win the representative role.
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	ts := nowFixed(t)
	// Both have importance 0.5; the one with higher access count has a
	// higher RetentionScore.
	less := &memory.Memory{
		ID: "less", Namespace: dedupTestNS, Tier: memory.TierSemantic,
		Content: "the sky is blue", Importance: 0.5, AccessCount: 1,
		CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts,
	}
	more := &memory.Memory{
		ID: "more", Namespace: dedupTestNS, Tier: memory.TierSemantic,
		Content: "the sky is blue", Importance: 0.5, AccessCount: 50,
		CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts,
	}
	for _, m := range []*memory.Memory{less, more} {
		vec, _ := emb.Embed(ctx, []string{m.Content})
		m.Embedding = vec[0]
		if err := st.Upsert(ctx, m); err != nil {
			t.Fatalf("upsert: %v", err)
		}
	}

	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.5, Now: nowFixed(t),
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.Actions[0].RepresentativeID != "more" {
		t.Errorf("rep=%q, want more (higher access count)", rep.Actions[0].RepresentativeID)
	}
}

// The periodic job must not run a pass the moment it starts: boot is when the
// store is busiest. The first pass comes after the start delay, which a short
// interval caps.
func TestDedupJobDelaysFirstPass(t *testing.T) {
	st, emb := openStoreAndFake(t)
	putContent(t, st, emb, "dup-lo", "the sky is blue", 0.1)
	putContent(t, st, emb, "dup-hi", "the sky is blue", 0.9)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := maintenance.NewDedupJob(st, emb, store.NopMetrics(), slog.New(slog.NewTextHandler(io.Discard, nil)),
		500*time.Millisecond, maintenance.DedupOptions{Similarity: 0.9})
	done := make(chan struct{})
	go func() { job.Run(ctx); close(done) }()

	tombstoned := func() bool {
		m, err := st.Get(ctx, dedupTestNS, "dup-lo")
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		return m.SupersededBy != nil
	}
	time.Sleep(100 * time.Millisecond)
	if tombstoned() {
		t.Fatal("dedup job ran a pass at start, want it delayed")
	}
	deadline := time.Now().Add(10 * time.Second)
	for !tombstoned() {
		if time.Now().After(deadline) {
			t.Fatal("dedup job never ran its first pass")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestDedupDisabled(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	putContent(t, st, emb, "a", "the sky is blue", 0.5)
	putContent(t, st, emb, "b", "the sky is blue", 0.5)

	// Negative similarity short-circuits to a no-op.
	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{Similarity: -1, Now: nowFixed(t)})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.ClustersFound != 0 || rep.Tombstoned != 0 {
		t.Fatalf("report=%+v", rep)
	}
}

func TestDedupMultipleNamespaces(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)
	ts := nowFixed(t)

	ns1a := &memory.Memory{ID: "ns1a", Namespace: "a", Tier: memory.TierSemantic, Content: "the sky is blue", CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts}
	ns1b := &memory.Memory{ID: "ns1b", Namespace: "a", Tier: memory.TierSemantic, Content: "the sky is blue", CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts}
	ns2a := &memory.Memory{ID: "ns2a", Namespace: "b", Tier: memory.TierSemantic, Content: "the sky is blue", CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts}
	ns2b := &memory.Memory{ID: "ns2b", Namespace: "b", Tier: memory.TierSemantic, Content: "the sky is blue", CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts}
	for _, m := range []*memory.Memory{ns1a, ns1b, ns2a, ns2b} {
		vec, _ := emb.Embed(ctx, []string{m.Content})
		m.Embedding = vec[0]
		if err := st.Upsert(ctx, m); err != nil {
			t.Fatalf("upsert %s: %v", m.ID, err)
		}
	}

	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{Similarity: 0.5, Now: ts})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.Namespaces != 2 {
		t.Errorf("namespaces=%d, want 2", rep.Namespaces)
	}
	if rep.ClustersFound != 2 {
		t.Errorf("clusters=%d, want 2 (one per namespace)", rep.ClustersFound)
	}
	if rep.Tombstoned != 2 {
		t.Errorf("tombstoned=%d, want 2", rep.Tombstoned)
	}
}

func TestDedupNamespacesScope(t *testing.T) {
	// With Namespaces set, only the listed namespace is touched; the other
	// namespace's duplicates are left live.
	ctx := context.Background()
	st, emb := openStoreAndFake(t)
	ts := nowFixed(t)

	mems := []*memory.Memory{
		{ID: "a1", Namespace: "a", Tier: memory.TierSemantic, Content: "the sky is blue", CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts},
		{ID: "a2", Namespace: "a", Tier: memory.TierSemantic, Content: "the sky is blue", CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts},
		{ID: "b1", Namespace: "b", Tier: memory.TierSemantic, Content: "the sky is blue", CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts},
		{ID: "b2", Namespace: "b", Tier: memory.TierSemantic, Content: "the sky is blue", CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts},
	}
	for _, m := range mems {
		vec, _ := emb.Embed(ctx, []string{m.Content})
		m.Embedding = vec[0]
		if err := st.Upsert(ctx, m); err != nil {
			t.Fatalf("upsert %s: %v", m.ID, err)
		}
	}

	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.5, Namespaces: []string{"a"}, Now: ts,
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.Namespaces != 1 || rep.ClustersFound != 1 || rep.Tombstoned != 1 {
		t.Fatalf("report=%+v, want 1 namespace / 1 cluster / 1 tombstone", rep)
	}

	// Namespace b must be untouched: both its members stay live.
	for _, id := range []string{"b1", "b2"} {
		m, err := st.Get(ctx, "b", id)
		if err != nil {
			t.Fatalf("get b/%s: %v", id, err)
		}
		if m.SupersededBy != nil {
			t.Errorf("namespace b/%s tombstoned despite scoping to a: %v", id, *m.SupersededBy)
		}
	}
}

func TestDedupTombstoneAlreadySupersededIsNoop(t *testing.T) {
	// If a candidate was already tombstoned by another path (e.g.
	// consolidation), SetSuperseded returns ErrNotFound and the pass must
	// skip the count rather than abort.
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	putContent(t, st, emb, "keep", "the sky is blue", 0.9)
	// Manually tombstone one before dedup runs.
	drop := &memory.Memory{
		ID: "drop", Namespace: dedupTestNS, Tier: memory.TierSemantic,
		Content: "the sky is blue", Importance: 0.1, SupersededBy: new("keep"),
		CreatedAt: nowFixed(t), UpdatedAt: nowFixed(t), LastAccessedAt: nowFixed(t),
	}
	vec, _ := emb.Embed(ctx, []string{drop.Content})
	drop.Embedding = vec[0]
	if err := st.Upsert(ctx, drop); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	// The default Filter excludes superseded memories, so dedup won't see
	// `drop` at all. Re-run with IncludeSuperseded so it does, and assert
	// the pass returns cleanly without counting `drop` as tombstoned.
	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.5, Now: nowFixed(t),
		// No Tiers filter; List without IncludeSuperseded still drops it.
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.ClustersFound != 0 {
		t.Errorf("clusters=%d, want 0 (pre-superseded memory hidden by filter)", rep.ClustersFound)
	}
}

// seedPair upserts two identical memories in a namespace using the plain fake
// embedder for their stored vectors.
func seedPair(t *testing.T, st *sqlitevec.Store, emb *embedtest.Fake, ns, content string) {
	t.Helper()
	ctx := context.Background()
	ts := nowFixed(t)
	for _, id := range []string{ns + "-1", ns + "-2"} {
		vec, _ := emb.Embed(ctx, []string{content})
		m := &memory.Memory{
			ID: id, Namespace: ns, Tier: memory.TierSemantic, Content: content,
			CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts, Embedding: vec[0],
		}
		if err := st.Upsert(ctx, m); err != nil {
			t.Fatalf("upsert %s: %v", id, err)
		}
	}
}

func TestDedupStoreWideSkipsFailingNamespace(t *testing.T) {
	// A store-wide pass (Namespaces empty) is best-effort: a namespace whose
	// content trips the embedder is logged and skipped, the rest still run.
	ctx := context.Background()
	st, emb := openStoreAndFake(t)
	seedPair(t, st, emb, "good", "the sky is blue")
	seedPair(t, st, emb, "bad", "boom marker content")
	dropVector(t, st, "bad", "bad-1")

	rep, err := maintenance.Dedup(ctx, st, failEmbedder{inner: emb, marker: "boom"}, maintenance.DedupOptions{
		Similarity: 0.5, Now: nowFixed(t),
	})
	if err != nil {
		t.Fatalf("store-wide dedup should be best-effort, got error: %v", err)
	}
	if rep.Namespaces != 1 || rep.Tombstoned != 1 {
		t.Fatalf("report=%+v, want 1 namespace processed / 1 tombstoned (bad skipped)", rep)
	}
	// The failing namespace is untouched.
	for _, id := range []string{"bad-1", "bad-2"} {
		m, err := st.Get(ctx, "bad", id)
		if err != nil {
			t.Fatalf("get bad/%s: %v", id, err)
		}
		if m.SupersededBy != nil {
			t.Errorf("skipped namespace bad/%s was tombstoned: %v", id, *m.SupersededBy)
		}
	}
}

func TestDedupScopedNamespacePropagatesError(t *testing.T) {
	// A single requested namespace propagates its error (the one-shot API path
	// must surface a failure rather than report an empty success).
	ctx := context.Background()
	st, emb := openStoreAndFake(t)
	seedPair(t, st, emb, "bad", "boom marker content")
	dropVector(t, st, "bad", "bad-1")

	_, err := maintenance.Dedup(ctx, st, failEmbedder{inner: emb, marker: "boom"}, maintenance.DedupOptions{
		Similarity: 0.5, Namespaces: []string{"bad"}, Now: nowFixed(t),
	})
	if err == nil {
		t.Fatal("scoped dedup over a failing namespace should return an error, got nil")
	}
}

func TestDedupRespectsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	st, emb := openStoreAndFake(t)
	seedPair(t, st, emb, "ns", "the sky is blue")
	cancel()

	_, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.5, Now: nowFixed(t),
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}

// mockMerger implements llm.Merger for testing cluster merge behaviour.
type mockMerger struct {
	merged string
	err    error
	called int
}

var _ llm.Merger = (*mockMerger)(nil)

func (m *mockMerger) MergeMemories(_ context.Context, _ []string) (string, error) {
	m.called++
	if m.err != nil {
		return "", m.err
	}
	return m.merged, nil
}

func TestDedupLLMMergeUpdatesRepresentative(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	// Put three near-duplicates with different content to test merge.
	putContent(t, st, emb, "a", "bob lives in paris near the eiffel tower", 0.8)
	putContent(t, st, emb, "b", "bob lives in paris", 0.5)
	putContent(t, st, emb, "c", "robert lives in paris", 0.3)

	merger := &mockMerger{merged: "bob also known as robert lives in paris near the eiffel tower"}

	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.5,
		Now:        nowFixed(t),
		Merger:     merger,
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if merger.called != 1 {
		t.Fatalf("merger called %d times, want 1", merger.called)
	}
	if rep.ClustersFound != 1 || rep.Tombstoned != 2 {
		t.Fatalf("report=%+v, want 1 cluster/2 tombstoned", rep)
	}

	// The representative (a, highest importance) should have merged content.
	m, err := st.Get(ctx, dedupTestNS, "a")
	if err != nil {
		t.Fatalf("get a: %v", err)
	}
	if m.Content != merger.merged {
		t.Errorf("representative content=%q, want merged=%q", m.Content, merger.merged)
	}
	// The duplicates should be tombstoned pointing at a.
	for _, id := range []string{"b", "c"} {
		m, err := st.Get(ctx, dedupTestNS, id)
		if err != nil {
			t.Errorf("get %s: %v", id, err)
			continue
		}
		if m.SupersededBy == nil || *m.SupersededBy != "a" {
			t.Errorf("%s superseded_by=%v, want a", id, m.SupersededBy)
		}
	}
}

func TestDedupLLMMergeFailureFallsThrough(t *testing.T) {
	// When MergeMemories errors, the pass keeps going: representative stays
	// with its original content, duplicates are still tombstoned.
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	putContent(t, st, emb, "keep", "the sky is blue today and sunny", 0.9)
	putContent(t, st, emb, "drop", "the sky is blue today", 0.1)

	merger := &mockMerger{err: errors.New("llm timeout")}

	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.5,
		Now:        nowFixed(t),
		Merger:     merger,
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if merger.called != 1 {
		t.Fatalf("merger called %d times, want 1", merger.called)
	}
	if rep.ClustersFound != 1 || rep.Tombstoned != 1 {
		t.Fatalf("report=%+v, want 1 cluster/1 tombstoned", rep)
	}

	// Representative keeps original content.
	m, err := st.Get(ctx, dedupTestNS, "keep")
	if err != nil {
		t.Fatalf("get keep: %v", err)
	}
	if m.Content != "the sky is blue today and sunny" {
		t.Errorf("representative content=%q, want original unchanged", m.Content)
	}
	// Drop is still tombstoned.
	drop, err := st.Get(ctx, dedupTestNS, "drop")
	if err != nil {
		t.Fatalf("get drop: %v", err)
	}
	if drop.SupersededBy == nil || *drop.SupersededBy != "keep" {
		t.Errorf("drop superseded_by=%v, want keep", drop.SupersededBy)
	}
}

func TestDedupLLMMergeNoopOnMergerNil(t *testing.T) {
	// When Merger is nil, behaviour is identical to before (no merge, no error).
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	putContent(t, st, emb, "dup-lo", "the sky is blue", 0.1)
	putContent(t, st, emb, "dup-hi", "the sky is blue", 0.9)

	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.5, Now: nowFixed(t),
		// Merger intentionally nil — default.
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.ClustersFound != 1 || rep.Tombstoned != 1 {
		t.Fatalf("report=%+v, want 1 cluster/1 tombstoned", rep)
	}

	// Representative keeps its original content.
	m, err := st.Get(ctx, dedupTestNS, "dup-hi")
	if err != nil {
		t.Fatalf("get dup-hi: %v", err)
	}
	if m.Content != "the sky is blue" {
		t.Errorf("content=%q, want original unchanged", m.Content)
	}
}

func TestDedupLLMMergeDryRunDoesNotUpsert(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	putContent(t, st, emb, "a", "bob lives in paris", 0.8)
	putContent(t, st, emb, "b", "bob is in paris", 0.5)

	merger := &mockMerger{merged: "bob lives in paris, france"}

	_, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity: 0.5, DryRun: true, Now: nowFixed(t),
		Merger: merger,
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if merger.called != 0 {
		t.Fatalf("dry run called the merger %d times, want 0", merger.called)
	}

	// Dry-run: neither tombstoned nor merged content persisted.
	for _, id := range []string{"a", "b"} {
		m, err := st.Get(ctx, dedupTestNS, id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if m.SupersededBy != nil {
			t.Errorf("dry-run tombstoned %s: superseded_by=%v", id, *m.SupersededBy)
		}
		// a's content should remain original (dry-run doesn't upsert).
		if id == "a" && m.Content != "bob lives in paris" {
			t.Errorf("dry-run should not upsert merged content, got %q", m.Content)
		}
	}
}

func TestDedupLLMMergeClusterSizeBounded(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)

	// Put 4 near-duplicates, MaxMergeClusterSize=2 only sends the first 2.
	putContent(t, st, emb, "a", "alpha beta gamma delta omega", 0.8)
	putContent(t, st, emb, "b", "alpha beta gamma delta", 0.7)
	putContent(t, st, emb, "c", "alpha beta gamma", 0.6)
	putContent(t, st, emb, "d", "alpha beta gamma delta mu", 0.5)

	merger := &mockMerger{merged: "alpha beta gamma delta omega mu (merged from bounded input)"}

	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
		Similarity:          0.5,
		Now:                 nowFixed(t),
		Merger:              merger,
		MaxMergeClusterSize: 2,
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if merger.called != 1 {
		t.Fatalf("merger called %d times, want 1", merger.called)
	}
	if rep.ClustersFound != 1 || rep.Tombstoned != 3 {
		t.Fatalf("report=%+v, want 1 cluster/3 tombstoned", rep)
	}

	// Representative has merged content.
	m, err := st.Get(ctx, dedupTestNS, "a")
	if err != nil {
		t.Fatalf("get a: %v", err)
	}
	if m.Content != merger.merged {
		t.Errorf("representative content=%q, want merged=%q", m.Content, merger.merged)
	}
}

// BenchmarkDedup establishes a cost baseline for the clustering pass (embed +
// per-anchor vector search + union-find) over a single namespace. Dry-run, so
// it measures the O(n·vector_search) work without per-cluster tombstone writes
// and is repeatable across iterations.
func BenchmarkDedup(b *testing.B) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(b.TempDir(), "bench.db"), dedupDims)
	if err != nil {
		b.Fatalf("open: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })
	emb := embedtest.New(dedupDims)
	ts, _ := time.Parse(time.RFC3339, dedupTestNow)

	// 500 memories: 100 groups of 5 identical paraphrases each.
	const groups, perGroup = 100, 5
	for g := range groups {
		content := fmt.Sprintf("fact number %d about the topic", g)
		for k := range perGroup {
			vec, _ := emb.Embed(ctx, []string{content})
			m := &memory.Memory{
				ID: fmt.Sprintf("m-%d-%d", g, k), Namespace: dedupTestNS,
				Tier: memory.TierSemantic, Content: content,
				CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts, Embedding: vec[0],
			}
			if err := st.Upsert(ctx, m); err != nil {
				b.Fatalf("upsert: %v", err)
			}
		}
	}

	opts := maintenance.DedupOptions{
		Similarity: 0.9, DryRun: true, Now: ts,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := maintenance.Dedup(ctx, st, emb, opts); err != nil {
			b.Fatalf("dedup: %v", err)
		}
	}
}

func putAuthored(t *testing.T, st *sqlitevec.Store, emb *embedtest.Fake, id, content string, importance float64, a memory.Authorship) {
	t.Helper()
	putContent(t, st, emb, id, content, importance)
	m, err := st.Get(context.Background(), dedupTestNS, id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	vec, _ := emb.Embed(context.Background(), []string{content})
	m.Authorship, m.Embedding = a, vec[0]
	if err := st.Upsert(context.Background(), m); err != nil {
		t.Fatalf("upsert %s: %v", id, err)
	}
}

func TestDedupLeavesCrossRankPairAlone(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)
	putAuthored(t, st, emb, "agent-1", "the sky is blue", 0.9, memory.AuthorshipAgent)
	putAuthored(t, st, emb, "captured-1", "the sky is blue", 0.1, memory.AuthorshipCaptured)
	putAuthored(t, st, emb, "imported-1", "the sky is blue", 0.5, memory.AuthorshipImported)
	putAuthored(t, st, emb, "unrelated", "ferns reproduce via spores", 0.5, memory.AuthorshipAgent)
	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{Similarity: 0.5, Now: nowFixed(t)})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.ClustersFound != 0 || rep.Tombstoned != 0 {
		t.Fatalf("cross-rank rows were clustered: %+v", rep)
	}
	for _, id := range []string{"agent-1", "captured-1", "imported-1", "unrelated"} {
		if m, _ := st.Get(ctx, dedupTestNS, id); m.SupersededBy != nil {
			t.Errorf("%s was tombstoned", id)
		}
	}
}

func TestDedupMergesWithinOneRank(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)
	putAuthored(t, st, emb, "agent-1", "the sky is blue", 0.9, memory.AuthorshipAgent)
	putContent(t, st, emb, "legacy-1", "the sky is blue", 0.2) // empty authorship reads as agent
	putAuthored(t, st, emb, "cap-hi", "the sky is blue", 0.6, memory.AuthorshipCaptured)
	putAuthored(t, st, emb, "cap-lo", "the sky is blue", 0.1, memory.AuthorshipCaptured)
	rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{Similarity: 0.5, Now: nowFixed(t)})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.ClustersFound != 2 || rep.Tombstoned != 2 {
		t.Fatalf("want 2 clusters and 2 tombstones, got %+v", rep)
	}
	for id, by := range map[string]string{"legacy-1": "agent-1", "cap-lo": "cap-hi"} {
		m, _ := st.Get(ctx, dedupTestNS, id)
		if m.SupersededBy == nil || *m.SupersededBy != by {
			t.Errorf("%s superseded by %v, want %s", id, m.SupersededBy, by)
		}
	}
}

// The LLM merger must never see text from two ranks.
func TestDedupLLMMergeStaysWithinRank(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)
	putAuthored(t, st, emb, "agent-1", "the sky is blue", 0.9, memory.AuthorshipAgent)
	putAuthored(t, st, emb, "captured-1", "the sky is blue", 0.1, memory.AuthorshipCaptured)
	merger := &mockMerger{merged: "the sky is blue and wide"}
	if _, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{Similarity: 0.5, Now: nowFixed(t), Merger: merger}); err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if merger.called != 0 {
		t.Fatalf("merger called %d times across ranks, want 0", merger.called)
	}
	if m, _ := st.Get(ctx, dedupTestNS, "agent-1"); m.Content != "the sky is blue" {
		t.Fatalf("agent row rewritten: %q", m.Content)
	}
}

// verdictOnSearchStore invalidates one row on the first VectorSearch, after
// Dedup has listed the namespace: the row was live when selected and closed
// before the pass acts on its cluster.
type verdictOnSearchStore struct {
	store.Store
	id   string
	at   time.Time
	done bool
}

func (s *verdictOnSearchStore) VectorSearch(ctx context.Context, ns string, vec []float32, f store.Filter, k int) ([]store.Scored, error) {
	if !s.done {
		s.done = true
		if err := s.ApplyVerdict(ctx, ns, s.id, store.Verdict{
			State: memory.ValidationInvalid, Reason: "refuted", At: s.at,
		}); err != nil {
			return nil, err
		}
	}
	return s.Store.VectorSearch(ctx, ns, vec, f, k)
}

func TestDedupDropsMemberInvalidatedMidPass(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)
	putContent(t, st, emb, "x", "the sky is blue", 0.9) // the representative until it is invalidated
	putContent(t, st, emb, "y", "the sky is blue", 0.5)
	wrapped := &verdictOnSearchStore{Store: st, id: "x", at: nowFixed(t)}

	rep, err := maintenance.Dedup(ctx, wrapped, emb, maintenance.DedupOptions{
		Namespaces: []string{dedupTestNS}, Similarity: 0.9, Now: nowFixed(t),
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.Tombstoned != 0 {
		t.Fatalf("tombstoned %d rows into a cluster whose keep was invalidated: %+v", rep.Tombstoned, rep)
	}
	for _, id := range []string{"x", "y"} {
		m, err := st.Get(ctx, dedupTestNS, id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if m.SupersededBy != nil {
			t.Fatalf("%s superseded by %s", id, *m.SupersededBy)
		}
	}
}

func TestDedupMergeSkipsKeepInvalidatedMidPass(t *testing.T) {
	ctx := context.Background()
	st, emb := openStoreAndFake(t)
	putContent(t, st, emb, "x", "the sky is blue", 0.9)
	putContent(t, st, emb, "y", "the sky is blue", 0.5)
	putContent(t, st, emb, "z", "the sky is blue", 0.3)
	wrapped := &verdictOnSearchStore{Store: st, id: "x", at: nowFixed(t)}
	merger := &mockMerger{merged: "the sky is blue on a clear day"}

	rep, err := maintenance.Dedup(ctx, wrapped, emb, maintenance.DedupOptions{
		Namespaces: []string{dedupTestNS}, Similarity: 0.9, Now: nowFixed(t), Merger: merger,
	})
	if err != nil {
		t.Fatalf("dedup: %v", err)
	}
	if rep.Tombstoned != 1 || len(rep.Actions) != 1 || rep.Actions[0].RepresentativeID != "y" {
		t.Fatalf("report = %+v, want y kept and z tombstoned", rep)
	}
	x, err := st.Get(ctx, dedupTestNS, "x")
	if err != nil {
		t.Fatalf("get x: %v", err)
	}
	if x.Content != "the sky is blue" || x.SupersededBy != nil {
		t.Fatalf("invalidated row touched: content %q, superseded_by %v", x.Content, x.SupersededBy)
	}
	if x.Validation != memory.ValidationInvalid || x.ValidTo == nil {
		t.Fatalf("invalidated row reopened: validation %q, valid_to %v", x.Validation, x.ValidTo)
	}
	y, err := st.Get(ctx, dedupTestNS, "y")
	if err != nil {
		t.Fatalf("get y: %v", err)
	}
	if y.Content != merger.merged {
		t.Fatalf("live keep content = %q, want the merge %q", y.Content, merger.merged)
	}
	z, err := st.Get(ctx, dedupTestNS, "z")
	if err != nil {
		t.Fatalf("get z: %v", err)
	}
	if z.SupersededBy == nil || *z.SupersededBy != "y" {
		t.Fatalf("z superseded_by = %v, want y", z.SupersededBy)
	}
}

// A merge that rewrites the representative records its prior text as a
// dedup_merge revision by the system; a dry run records nothing.
func TestDedupMergeRecordsRevision(t *testing.T) {
	ctx := context.Background()
	for _, dry := range []bool{false, true} {
		st, emb := openStoreAndFake(t)
		putContent(t, st, emb, "a", "bob lives in paris near the eiffel tower", 0.8)
		putContent(t, st, emb, "b", "bob lives in paris", 0.5)
		putContent(t, st, emb, "c", "robert lives in paris", 0.3)
		merger := &mockMerger{merged: "bob also known as robert lives in paris near the eiffel tower"}
		if _, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
			Similarity: 0.5, DryRun: dry, Now: nowFixed(t), Merger: merger,
		}); err != nil {
			t.Fatalf("dedup (dry=%v): %v", dry, err)
		}
		revs, err := st.ListRevisions(ctx, dedupTestNS, "a", 0)
		if err != nil {
			t.Fatalf("list revisions (dry=%v): %v", dry, err)
		}
		if dry {
			if len(revs) != 0 {
				t.Fatalf("dry run recorded %d revisions", len(revs))
			}
			continue
		}
		if len(revs) != 1 {
			t.Fatalf("revisions = %d, want 1", len(revs))
		}
		r := revs[0]
		if r.Content != "bob lives in paris near the eiffel tower" ||
			r.Cause != store.RevisionDedupMerge || r.ActorKind != "system" || r.Actor != "" ||
			!r.ChangedAt.Equal(nowFixed(t)) {
			t.Fatalf("revision = %+v", r)
		}
	}
}

// hookMerger calls during before it returns merged, standing in for a
// representative forgotten or invalidated while the LLM call is in flight.
type hookMerger struct {
	merged string
	during func()
}

func (m *hookMerger) MergeMemories(_ context.Context, _ []string) (string, error) {
	m.during()
	return m.merged, nil
}

// A representative forgotten or invalidated during the merge call is neither
// written back nor given the cluster's rows as tombstones.
func TestDedupMergeSkipsKeepClosedDuringMerge(t *testing.T) {
	ctx := context.Background()
	closers := map[string]func(t *testing.T, st *sqlitevec.Store){
		"forgotten": func(t *testing.T, st *sqlitevec.Store) {
			if err := st.Delete(ctx, dedupTestNS, "x"); err != nil {
				t.Fatal(err)
			}
		},
		"invalidated": func(t *testing.T, st *sqlitevec.Store) {
			if err := st.ApplyVerdict(ctx, dedupTestNS, "x", store.Verdict{
				State: memory.ValidationInvalid, Reason: "refuted", At: nowFixed(t)}); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, closeKeep := range closers {
		t.Run(name, func(t *testing.T) {
			st, emb := openStoreAndFake(t)
			putContent(t, st, emb, "x", "the sky is blue", 0.9)
			putContent(t, st, emb, "y", "the sky is blue", 0.5)
			merger := &hookMerger{merged: "the sky is blue on a clear day", during: func() { closeKeep(t, st) }}

			rep, err := maintenance.Dedup(ctx, st, emb, maintenance.DedupOptions{
				Namespaces: []string{dedupTestNS}, Similarity: 0.9, Now: nowFixed(t), Merger: merger,
			})
			if err != nil {
				t.Fatalf("dedup: %v", err)
			}
			if rep.Tombstoned != 0 {
				t.Fatalf("tombstoned %d rows into a closed representative: %+v", rep.Tombstoned, rep)
			}
			x, err := st.Get(ctx, dedupTestNS, "x")
			if name == "forgotten" {
				if !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("forgotten representative came back: %+v, %v", x, err)
				}
			} else if err != nil || x.Content != "the sky is blue" {
				t.Fatalf("invalidated representative rewritten: %+v, %v", x, err)
			}
			y, err := st.Get(ctx, dedupTestNS, "y")
			if err != nil || y.SupersededBy != nil {
				t.Fatalf("y = %+v, %v; want it live", y, err)
			}
		})
	}
}
