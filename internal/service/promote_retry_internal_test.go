package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// flakyDistiller fails its first failures calls, then returns facts.
type flakyDistiller struct {
	failures int
	facts    []llm.Fact
	calls    int
}

func (d *flakyDistiller) Distill(_ context.Context, _ llm.DistillInput) ([]llm.Fact, error) {
	d.calls++
	if d.calls <= d.failures {
		return nil, errors.New("distiller unavailable")
	}
	return d.facts, nil
}

// blockingDistiller holds the call until its context expires, like a provider
// that never answers within the batch timeout.
type blockingDistiller struct{}

func (blockingDistiller) Distill(ctx context.Context, _ llm.DistillInput) ([]llm.Fact, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func durableFacts(t *testing.T, st store.Store) int {
	t.Helper()
	ms, err := st.List(context.Background(), "ns",
		store.Filter{Tiers: []memory.Tier{memory.TierSemantic, memory.TierProcedural}}, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return len(ms)
}

// A capture whose write-time distillation failed has produced nothing, so it
// must come back: the promoter picks it up on its next pass even though it was
// never recalled.
func TestFailedWriteTimeDistillIsRetriedByPromoter(t *testing.T) {
	fd := &flakyDistiller{failures: 1, facts: []llm.Fact{{Content: "deploys go through the staging gate"}}}
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "p.db"), testDims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := New(st, embedtest.New(testDims), WithDistiller(fd), WithDistillOnWrite(true),
		WithConsolidateMode(ConsolidateOff), WithSyncReinforce())
	ctx := context.Background()

	src, err := svc.Remember(ctx, RememberInput{
		Namespace: "ns", Content: "User: how do we deploy?\nAssistant: through the staging gate", Tier: memory.TierEpisodic,
	})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	svc.WaitBackground()
	if n := durableFacts(t, st); n != 0 {
		t.Fatalf("failed distill wrote %d facts", n)
	}
	got, err := st.Get(ctx, "ns", src.ID)
	if err != nil {
		t.Fatalf("get source: %v", err)
	}
	if alreadyPromoted(got) {
		t.Fatalf("a capture that yielded nothing is still stamped promoted: %v", got.Metadata)
	}

	n, err := svc.Promote(ctx)
	if err != nil {
		t.Fatalf("promote: %v", err)
	}
	if n != 1 || durableFacts(t, st) != 1 {
		t.Fatalf("retry pass wrote %d facts (%d stored), want 1", n, durableFacts(t, st))
	}
	fd.calls = 0
	if _, err := svc.Promote(ctx); err != nil {
		t.Fatalf("promote 2: %v", err)
	}
	if fd.calls != 0 {
		t.Errorf("a capture that succeeded on retry was distilled again (%d calls)", fd.calls)
	}
}

// The inline path (a store without a JobStore) bounds the retries with the
// source's distill_attempts. A durable promote job is retried and retired by
// the job table instead (see TestPromoteDistillFailureKeepsTheBatchForRetry).
func TestDistillRetryIsBounded(t *testing.T) {
	fd := &flakyDistiller{failures: 1 << 30}
	durable, st := newPromoterSvc(t, fd)
	svc := New(plainStore{st}, durable.embedder, WithDistiller(fd), WithPromoteMinAccess(3),
		WithConsolidateMode(ConsolidateOff), WithSyncReinforce(), WithClock(durable.now))
	putEpisodic(t, st, embedtest.New(testDims), "poison", "a capture the model always chokes on", 5)

	for range maxDistillAttempts + 3 {
		if _, err := svc.Promote(context.Background()); err != nil {
			t.Fatalf("promote: %v", err)
		}
	}
	if fd.calls != maxDistillAttempts {
		t.Errorf("distiller called %d times, want exactly %d", fd.calls, maxDistillAttempts)
	}
}

// The usual Distill failure is the batch deadline, and by then the context
// the batch ran under is dead. The source must still be released.
func TestDistillTimeoutStillReleasesSources(t *testing.T) {
	svc, st := newPromoterSvc(t, blockingDistiller{})
	putEpisodic(t, st, embedtest.New(testDims), "slow", "a capture the provider never answers for", 5)
	eps, err := st.List(context.Background(), "ns", store.Filter{Tiers: []memory.Tier{memory.TierEpisodic}}, 0)
	if err != nil || len(eps) != 1 {
		t.Fatalf("list: %v (%d)", err, len(eps))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := svc.promote(ctx, "ns", eps, svc.now()); err == nil {
		t.Fatal("promote should report the distill failure")
	}

	got, err := st.Get(context.Background(), "ns", "slow")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if alreadyPromoted(got) || distillAttempts(got) != 1 {
		t.Errorf("source not released for retry: %v", got.Metadata)
	}
}

func TestPromoteCapsEpisodeSize(t *testing.T) {
	fd := &fakeDistiller{}
	svc, st := newPromoterSvc(t, fd)
	putEpisodic(t, st, embedtest.New(testDims), "huge", strings.Repeat("é long transcript ", 2000), 5)

	if _, err := svc.Promote(context.Background()); err != nil {
		t.Fatalf("promote: %v", err)
	}
	if len(fd.last.Episodes) != 1 {
		t.Fatalf("want 1 episode, got %d", len(fd.last.Episodes))
	}
	if n := utf8.RuneCountInString(fd.last.Episodes[0].Content); n > distillEpisodeRunes {
		t.Errorf("episode sent with %d runes, over the %d cap", n, distillEpisodeRunes)
	}
}
