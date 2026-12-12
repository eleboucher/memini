package embed_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
)

// pingCounter counts requests and their classes, and rate limits while limited
// is set.
type pingCounter struct {
	requests   atomic.Int64
	background atomic.Int64
	limited    atomic.Bool
}

func (p *pingCounter) Dims() int { return 4 }
func (p *pingCounter) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	p.requests.Add(1)
	if embed.ClassOf(ctx) == embed.ClassBackground {
		p.background.Add(1)
	}
	if p.limited.Load() {
		return nil, &embed.RateLimitError{RetryAfter: time.Minute}
	}
	return make([][]float32, len(texts)), nil
}

func runKeepWarm(t *testing.T, g *embed.Gate, interval time.Duration) {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		g.KeepWarm(ctx, interval, time.Second)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
}

func TestKeepWarmPingsAnIdleBackendAsBackgroundWork(t *testing.T) {
	backend := &pingCounter{}
	g := embed.NewGate(backend, embed.GateConfig{BackgroundMax: 1})
	runKeepWarm(t, g, 20*time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	if got := backend.requests.Load(); got < 3 {
		t.Fatalf("keep-warm requests in 200ms at a 20ms interval = %d, want several", got)
	}
	if backend.background.Load() != backend.requests.Load() {
		t.Fatal("keep-warm requests must run in the background class")
	}
}

func TestKeepWarmStaysQuietWhileTheBackendIsBusy(t *testing.T) {
	backend := &pingCounter{}
	g := embed.NewGate(backend, embed.GateConfig{BackgroundMax: 1})
	runKeepWarm(t, g, 100*time.Millisecond)
	for range 20 {
		if _, err := g.Embed(t.Context(), []string{"a write"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := backend.background.Load(); got != 0 {
		t.Fatalf("keep-warm sent %d requests while real traffic kept the backend busy, want 0", got)
	}
}

func TestKeepWarmRespectsTheRateLimitPause(t *testing.T) {
	backend := &pingCounter{}
	backend.limited.Store(true)
	g := embed.NewGate(backend, embed.GateConfig{BackgroundMax: 1})
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := g.Embed(ctx, []string{"a write"}); err == nil {
		t.Fatal("want the rate limit")
	}
	before := backend.requests.Load()
	runKeepWarm(t, g, 20*time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	if got := backend.requests.Load() - before; got != 0 {
		t.Fatalf("keep-warm sent %d requests during a rate-limit pause, want 0", got)
	}
}
