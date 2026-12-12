package service_test

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

// rateLimitedEmbedder answers every call with the error the embed client
// returns for a 429 with Retry-After while limited is set. calls counts the
// calls that reached it.
type rateLimitedEmbedder struct {
	*embedtest.Fake
	limited    atomic.Bool
	retryAfter time.Duration
	calls      atomic.Int64
	// noFallback counts recall-query and write calls not marked as having a
	// fallback, which the embed client would retry instead of failing fast.
	noFallback atomic.Int64
}

func (e *rateLimitedEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	e.calls.Add(1)
	if embed.ClassOf(ctx) != embed.ClassBackground && !embed.HasFallback(ctx) {
		e.noFallback.Add(1)
	}
	if e.limited.Load() {
		return nil, fmt.Errorf("embed: %w", &embed.RateLimitError{RetryAfter: e.retryAfter})
	}
	return e.Fake.Embed(ctx, texts)
}

// TestRateLimitedRecallsDoNotOpenTheBreaker: a 429 comes back at once, so
// skipping the embedder saves nothing, and an open breaker would keep recalls
// keyword-only for 20 seconds after the limit lifted. Every recall is tried,
// and the first one after the limit lifts is healthy.
func TestRateLimitedRecallsDoNotOpenTheBreaker(t *testing.T) {
	st := openTestStore(t)
	seedHello(t, st)

	emb := &rateLimitedEmbedder{Fake: embedtest.New(dims), retryAfter: 30 * time.Second}
	emb.limited.Store(true)
	svc := service.New(st, emb, service.WithSyncReinforce(), service.WithRecallEmbedTimeout(2*time.Second))

	recall := func() string {
		t.Helper()
		var degraded string
		res, err := svc.Recall(context.Background(), service.RecallInput{
			Namespace: "alice", Query: "hello", Limit: 5, Degraded: &degraded,
		})
		if err != nil {
			t.Fatalf("recall should degrade, not error: %v", err)
		}
		if degraded != "" && len(res) == 0 {
			t.Fatal("rate-limited recall returned no keyword results")
		}
		return degraded
	}
	for i := range 6 {
		if degraded := recall(); degraded != "embed_error" {
			t.Fatalf("recall %d: degraded = %q, want embed_error (keyword-only)", i, degraded)
		}
	}
	if got := emb.calls.Load(); got != 6 {
		t.Fatalf("embedder calls = %d, want 6: rate limits must not open the breaker", got)
	}
	if got := emb.noFallback.Load(); got != 0 {
		t.Fatalf("%d budgeted recall embeds were not marked as having a fallback", got)
	}
	if got := svc.RecallBreakerState(service.BreakerEmbedder); got != 0 {
		t.Fatalf("breaker state = %d, want closed", got)
	}
	emb.limited.Store(false)
	if degraded := recall(); degraded != "" {
		t.Fatalf("degraded = %q on the first recall after the limit lifted, want healthy", degraded)
	}
}

// TestRepairWaitsOutARateLimit: a rate-limited repair is put back for the
// advertised time, the rest of the batch follows without an embedder call
// each, no row is parked however long the limit lasts, and the queue drains
// once the limit lifts.
func TestRepairWaitsOutARateLimit(t *testing.T) {
	ctx := context.Background()
	st := openRepairStore(t, filepath.Join(t.TempDir(), "m.db"))
	emb := &rateLimitedEmbedder{Fake: embedtest.New(dims), retryAfter: 30 * time.Second}
	emb.limited.Store(true)
	clock := newTestClock()
	svc := service.New(st, emb, service.WithSyncReinforce(), service.WithClock(clock.Now),
		service.WithWriteEmbedTimeout(time.Second))

	ids := make([]string, 0, 3)
	for i := range 3 {
		m, err := svc.Remember(ctx, service.RememberInput{
			Namespace: "alice", Content: fmt.Sprintf("a fact stored during the rate limit, number %d", i),
			Tier: memory.TierSemantic,
		})
		if err != nil {
			t.Fatalf("write %d should be stored without a vector, not fail: %v", i, err)
		}
		ids = append(ids, m.ID)
	}

	if got := emb.noFallback.Load(); got != 0 {
		t.Fatalf("%d budgeted write embeds were not marked as having a fallback", got)
	}
	before := emb.calls.Load()
	if _, err := svc.DrainRepairs(ctx); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if got := emb.calls.Load() - before; got != 1 {
		t.Fatalf("embedder calls in a rate-limited drain = %d, want 1 for the whole batch", got)
	}
	clock.Advance(10 * time.Second)
	if rows, err := st.ClaimRepairs(ctx, store.RepairPending, clock.Now(), time.Millisecond, 10); err != nil || len(rows) != 0 {
		t.Fatalf("claimable rows 10s into a 30s rate limit = %d (err %v), want 0", len(rows), err)
	}

	// Far more passes than the attempt ceiling: a rate limit is not the row's fault.
	for range 15 {
		clock.Advance(time.Minute)
		if _, err := svc.DrainRepairs(ctx); err != nil {
			t.Fatalf("drain: %v", err)
		}
	}
	for _, id := range ids {
		state, _, _, err := st.RepairStateOf(ctx, "alice", id)
		if err != nil {
			t.Fatal(err)
		}
		if state != store.RepairPending {
			t.Fatalf("repair state = %q after a long rate limit, want pending (never parked)", state)
		}
	}

	emb.limited.Store(false)
	clock.Advance(time.Minute)
	if _, err := svc.DrainRepairs(ctx); err != nil {
		t.Fatalf("drain: %v", err)
	}
	for _, id := range ids {
		vec, err := st.GetEmbedding(ctx, "alice", id)
		if err != nil || len(vec) == 0 {
			t.Fatalf("memory %s has no vector after the limit lifted (err %v)", id, err)
		}
	}
}
