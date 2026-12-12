package service_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/rerank"
	"github.com/eleboucher/memini/internal/service"
)

// outageEmbedder hangs every call until its context ends while down is set,
// and embeds normally otherwise. calls counts the embeds that reached it.
type outageEmbedder struct {
	*embedtest.Fake
	down  atomic.Bool
	calls atomic.Int64
}

func (e *outageEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	e.calls.Add(1)
	if e.down.Load() {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return e.Fake.Embed(ctx, texts)
}

// testClock is a manually advanced clock.
type testClock struct{ now atomic.Int64 }

func newTestClock() *testClock {
	c := &testClock{}
	c.now.Store(time.Unix(1_700_000_000, 0).UnixNano())
	return c
}
func (c *testClock) Now() time.Time          { return time.Unix(0, c.now.Load()).UTC() }
func (c *testClock) Advance(d time.Duration) { c.now.Add(int64(d)) }

// TestRecallSkipsDeadEmbedderAfterRepeatedFailures: once the query embed has
// failed three recalls in a row, later recalls stop paying the embed timeout —
// they go straight to keyword-only search, still marked degraded — until a
// cool-off passes and one recall probes the embedder again.
func TestRecallSkipsDeadEmbedderAfterRepeatedFailures(t *testing.T) {
	st := openTestStore(t)
	seedHello(t, st)

	emb := &outageEmbedder{Fake: embedtest.New(dims)}
	emb.down.Store(true)
	clock := newTestClock()
	const embedTimeout = 300 * time.Millisecond
	svc := service.New(st, emb, service.WithSyncReinforce(), service.WithClock(clock.Now),
		service.WithRecallEmbedTimeout(embedTimeout))

	recall := func() (int, string, time.Duration) {
		t.Helper()
		var degraded string
		start := time.Now()
		res, err := svc.Recall(context.Background(), service.RecallInput{
			Namespace: "alice", Query: "hello", Limit: 5, Degraded: &degraded,
		})
		if err != nil {
			t.Fatalf("recall should degrade, not error: %v", err)
		}
		return len(res), degraded, time.Since(start)
	}

	for range 3 {
		if _, degraded, _ := recall(); degraded != "embed_timeout" {
			t.Fatalf("degraded = %q during the outage, want embed_timeout", degraded)
		}
	}
	if got := emb.calls.Load(); got != 3 {
		t.Fatalf("embedder calls = %d, want 3", got)
	}

	n, degraded, elapsed := recall()
	if got := emb.calls.Load(); got != 3 {
		t.Fatalf("embedder calls = %d after the fourth recall, want 3 (it should be skipped)", got)
	}
	if elapsed >= embedTimeout {
		t.Fatalf("fourth recall took %v, want well under the %v embed timeout", elapsed, embedTimeout)
	}
	if n == 0 {
		t.Fatal("skipped-embed recall returned no keyword results")
	}
	if degraded != "embed_error" {
		t.Fatalf("degraded = %q on a skipped embed, want embed_error", degraded)
	}

	// After the cool-off one recall probes; the embedder is back, so recall is
	// healthy again and stays that way.
	emb.down.Store(false)
	clock.Advance(time.Minute)
	for range 2 {
		if _, degraded, _ := recall(); degraded != "" {
			t.Fatalf("degraded = %q after the embedder recovered, want healthy", degraded)
		}
	}
	if got := emb.calls.Load(); got != 5 {
		t.Fatalf("embedder calls = %d, want 5 (probe plus one normal recall)", got)
	}
}

// TestRecallFailedProbeReopensEmbedBreaker: a probe that fails starts a new
// cool-off instead of sending every recall back to the dead embedder.
func TestRecallFailedProbeReopensEmbedBreaker(t *testing.T) {
	st := openTestStore(t)
	seedHello(t, st)

	emb := &countingErrEmbedder{}
	clock := newTestClock()
	svc := service.New(st, emb, service.WithSyncReinforce(), service.WithClock(clock.Now),
		service.WithRecallEmbedTimeout(time.Second))
	recall := func() {
		t.Helper()
		if _, err := svc.Recall(context.Background(), service.RecallInput{Namespace: "alice", Query: "hello", Limit: 5}); err != nil {
			t.Fatalf("recall: %v", err)
		}
	}
	for range 5 {
		recall()
	}
	if got := emb.calls.Load(); got != 3 {
		t.Fatalf("embedder calls = %d, want 3", got)
	}
	clock.Advance(time.Minute)
	for range 3 {
		recall()
	}
	if got := emb.calls.Load(); got != 4 {
		t.Fatalf("embedder calls = %d, want 4 (one failed probe, then skipped again)", got)
	}
}

type countingErrEmbedder struct{ calls atomic.Int64 }

func (e *countingErrEmbedder) Embed(context.Context, []string) ([][]float32, error) {
	e.calls.Add(1)
	return nil, errors.New("embed boom")
}
func (e *countingErrEmbedder) Dims() int { return dims }

// TestRecallEmbedErrorStaysFatalWithoutBudget: with no embed budget an embed
// error fails the recall, and no failure count ever turns that into a silent
// keyword-only result.
func TestRecallEmbedErrorStaysFatalWithoutBudget(t *testing.T) {
	st := openTestStore(t)
	seedHello(t, st)

	emb := &countingErrEmbedder{}
	svc := service.New(st, emb, service.WithSyncReinforce(), service.WithRecallEmbedTimeout(0))
	for i := range 5 {
		if _, err := svc.Recall(context.Background(), service.RecallInput{Namespace: "alice", Query: "hello", Limit: 5}); err == nil {
			t.Fatalf("recall %d succeeded, want the embed error", i)
		}
	}
	if got := emb.calls.Load(); got != 5 {
		t.Fatalf("embedder calls = %d, want 5", got)
	}
}

// countingErrReranker always fails and counts the calls that reached it.
type countingErrReranker struct{ calls int }

func (r *countingErrReranker) Rerank(context.Context, string, []rerank.Candidate) ([]string, error) {
	r.calls++
	return nil, errors.New("boom")
}

// TestRecallGatedRerankFailureIsDegraded: a relevance-gated reranker that
// fails still returns nothing, but the recall says why instead of looking like
// a healthy "nothing matched".
func TestRecallGatedRerankFailureIsDegraded(t *testing.T) {
	st := openTestStore(t)
	ingestTwo(t, service.New(st, embedtest.New(dims), service.WithSyncReinforce()))

	m := &countingMetrics{Metrics: service.NopMetrics()}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(&errReranker{}, "test"), service.WithRerankEmptyVerdict(), service.WithMetrics(m))
	var degraded string
	res, err := svc.Recall(context.Background(), service.RecallInput{
		Namespace: "alice", Query: "fruit", Limit: 2, Degraded: &degraded,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if len(res) != 0 {
		t.Fatalf("a gated rerank error must fail closed, got %d results", len(res))
	}
	if degraded != "rerank_error" {
		t.Fatalf("degraded = %q, want rerank_error", degraded)
	}
	if m.degraded["rerank_error"] != 1 {
		t.Fatalf("RecallDegraded(rerank_error) = %d, want 1", m.degraded["rerank_error"])
	}
	if value, note := service.DegradedWire(degraded, nil); value != "rerank_unavailable" || note == "" {
		t.Fatalf("DegradedWire = (%q, %q), want rerank_unavailable with a note", value, note)
	}
}

func TestRecallGatedRerankTimeoutIsDegraded(t *testing.T) {
	st := openTestStore(t)
	ingestTwo(t, service.New(st, embedtest.New(dims), service.WithSyncReinforce()))

	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(&slowReranker{}, "test"), service.WithRerankEmptyVerdict(),
		service.WithRerankTimeout(10*time.Millisecond))
	var degraded string
	res, err := svc.Recall(context.Background(), service.RecallInput{
		Namespace: "alice", Query: "fruit", Limit: 2, Degraded: &degraded,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if len(res) != 0 || degraded != "rerank_timeout" {
		t.Fatalf("got %d results, degraded %q; want none and rerank_timeout", len(res), degraded)
	}
}

// TestRecallGatedEmptyVerdictStaysHealthy: the reranker answering "nothing is
// relevant" is a verdict, not a failure.
func TestRecallGatedEmptyVerdictStaysHealthy(t *testing.T) {
	st := openTestStore(t)
	ingestTwo(t, service.New(st, embedtest.New(dims), service.WithSyncReinforce()))

	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(&emptyReranker{}, "test"), service.WithRerankEmptyVerdict())
	var degraded string
	if _, err := svc.Recall(context.Background(), service.RecallInput{
		Namespace: "alice", Query: "fruit", Limit: 2, Degraded: &degraded,
	}); err != nil {
		t.Fatalf("recall: %v", err)
	}
	if degraded != "" {
		t.Fatalf("degraded = %q on an empty verdict, want healthy", degraded)
	}
}

// TestRecallSkipsDeadRerankerAfterRepeatedFailures: after three failed
// reranks in a row the reranker is skipped (same fallback as a failure) until
// the cool-off passes.
func TestRecallSkipsDeadRerankerAfterRepeatedFailures(t *testing.T) {
	st := openTestStore(t)
	base := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	ingestTwo(t, base)
	want := recallIDs(t, base)

	rr := &countingErrReranker{}
	clock := newTestClock()
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(), service.WithClock(clock.Now),
		service.WithReranker(rr, "test"))
	for range 5 {
		got := recallIDs(t, svc)
		if len(got) != len(want) {
			t.Fatalf("ungated fallback returned %v, want the composite order %v", got, want)
		}
	}
	if rr.calls != 3 {
		t.Fatalf("reranker calls = %d, want 3", rr.calls)
	}
	clock.Advance(time.Minute)
	recallIDs(t, svc)
	recallIDs(t, svc)
	if rr.calls != 4 {
		t.Fatalf("reranker calls = %d, want 4 (one failed probe, then skipped again)", rr.calls)
	}
}
