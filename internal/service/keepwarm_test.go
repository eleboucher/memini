package service_test

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/service"
)

// unloadingEmbedder models a local model server that unloads the model after
// unloadAfter without a request: the next request then takes coldLoad, and a
// request abandoned during the load leaves the model unloaded.
type unloadingEmbedder struct {
	*embedtest.Fake
	unloadAfter time.Duration
	coldLoad    time.Duration

	mu       sync.Mutex
	lastDone time.Time
	requests atomic.Int64
}

func (e *unloadingEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	e.requests.Add(1)
	e.mu.Lock()
	cold := e.lastDone.IsZero() || time.Since(e.lastDone) > e.unloadAfter
	e.mu.Unlock()
	if cold {
		select {
		case <-time.After(e.coldLoad):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	e.mu.Lock()
	e.lastDone = time.Now()
	e.mu.Unlock()
	return e.Fake.Embed(ctx, texts)
}

func (e *unloadingEmbedder) warm() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.lastDone.IsZero() && time.Since(e.lastDone) <= e.unloadAfter
}

// TestKeepWarmPreventsColdStartRecallTimeouts runs the same quiet period twice
// against a model that unloads when idle. Without keep-warm every recall after
// the quiet period times out on the cold load, the third opens the breaker and
// the fourth does not even try, so nothing loads the model until the breaker's
// probe. With keep-warm the model never unloads and every recall is healthy.
func TestKeepWarmPreventsColdStartRecallTimeouts(t *testing.T) {
	const (
		unloadAfter = 300 * time.Millisecond
		coldLoad    = 600 * time.Millisecond
		budget      = 150 * time.Millisecond
		interval    = 50 * time.Millisecond
		quiet       = 2 * unloadAfter
	)
	run := func(t *testing.T, keepWarm bool) (degraded []string, breaker int, backendCalls int64) {
		t.Helper()
		st := openTestStore(t)
		seedHello(t, st)
		backend := &unloadingEmbedder{Fake: embedtest.New(dims), unloadAfter: unloadAfter, coldLoad: coldLoad}
		gate := embed.NewGate(backend, embed.GateConfig{BackgroundMax: 1})
		svc := service.New(st, gate, service.WithSyncReinforce(), service.WithRecallEmbedTimeout(budget))

		if keepWarm {
			ctx, stop := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				gate.KeepWarm(ctx, interval, 5*time.Second)
			}()
			defer func() {
				stop()
				<-done
			}()
			deadline := time.Now().Add(5 * time.Second)
			for !backend.warm() {
				if time.Now().After(deadline) {
					t.Fatal("keep-warm never loaded the model")
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		time.Sleep(quiet)
		before := backend.requests.Load()
		for range 4 {
			var d string
			if _, err := svc.Recall(context.Background(), service.RecallInput{
				Namespace: "alice", Query: "hello", Limit: 5, Degraded: &d,
			}); err != nil {
				t.Fatalf("recall: %v", err)
			}
			degraded = append(degraded, d)
		}
		return degraded, svc.RecallBreakerState(service.BreakerEmbedder), backend.requests.Load() - before
	}

	t.Run("off", func(t *testing.T) {
		degraded, breaker, calls := run(t, false)
		want := []string{"embed_timeout", "embed_timeout", "embed_timeout", "embed_error"}
		if !slices.Equal(degraded, want) {
			t.Fatalf("recalls after the quiet period degraded as %v, want %v", degraded, want)
		}
		if breaker != 1 {
			t.Errorf("breaker state = %d, want open", breaker)
		}
		if calls != 3 {
			t.Errorf("backend calls = %d, want 3 (the fourth recall is skipped, so nothing warms the model)", calls)
		}
	})
	// The model is already cold and the breaker already open when keep-warm
	// gets its turn. Each breaker probe is a recall that times out on the cold
	// load; those failures must not count as activity, or the ping is put off
	// for as long as recalls keep coming and nothing ever loads the model.
	t.Run("on, model already cold", func(t *testing.T) {
		st := openTestStore(t)
		seedHello(t, st)
		backend := &unloadingEmbedder{Fake: embedtest.New(dims), unloadAfter: time.Hour, coldLoad: coldLoad}
		gate := embed.NewGate(backend, embed.GateConfig{BackgroundMax: 1})
		clock := newTestClock()
		svc := service.New(st, gate, service.WithSyncReinforce(), service.WithClock(clock.Now),
			service.WithRecallEmbedTimeout(budget))
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			gate.KeepWarm(ctx, 4*budget, 5*time.Second)
		}()
		defer func() {
			stop()
			<-done
		}()

		deadline := time.Now().Add(10 * time.Second)
		for {
			var d string
			if _, err := svc.Recall(context.Background(), service.RecallInput{
				Namespace: "alice", Query: "hello", Limit: 5, Degraded: &d,
			}); err != nil {
				t.Fatalf("recall: %v", err)
			}
			if d == "" {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("recalls never recovered (last degraded as %q): keep-warm did not load the cold model", d)
			}
			// Past the cool-off, so the next recall is a probe, sooner in real
			// time than the keep-warm interval.
			clock.Advance(time.Minute)
			time.Sleep(budget / 3)
		}
	})
	t.Run("on", func(t *testing.T) {
		degraded, breaker, calls := run(t, true)
		if slices.ContainsFunc(degraded, func(d string) bool { return d != "" }) {
			t.Fatalf("recalls degraded as %v with keep-warm on, want all healthy", degraded)
		}
		if breaker != 0 {
			t.Errorf("breaker state = %d, want closed", breaker)
		}
		if calls < 1 {
			t.Errorf("backend calls for the recalls = %d, want at least 1", calls)
		}
	})
}
