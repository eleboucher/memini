package embed

import (
	"context"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"
)

// backgroundYieldMax bounds how long one background call stands aside for
// recall queries. Without a bound a steady stream of recalls would starve
// repair and backfill until their own budgets ran out.
const backgroundYieldMax = 2 * time.Second

// CallMetrics receives one event per call that reaches the backend (cache hits
// never do), labelled by caller class. Methods must be safe for concurrent use.
type CallMetrics interface {
	// ObserveCall records a finished call: result is "ok" or "error", and d
	// covers everything from the gate down, so time spent queued behind the
	// concurrency caps counts as well as the request itself.
	ObserveCall(class Class, result string, d time.Duration)
	// CallError records a failed call by ErrorKind.
	CallError(class Class, kind string)
}

// GateConfig configures a Gate.
type GateConfig struct {
	// BackgroundMax caps in-flight background calls; <= 0 leaves them uncapped.
	// Recall queries and writes are never capped here.
	BackgroundMax int
	// Metrics is optional.
	Metrics CallMetrics
}

// Gate is the one place every backend-bound Embed call passes through,
// whatever the configuration. It sits below the batch and cache wrappers, so
// it sees one event per real request.
//
// It keeps background work out of the way of recall: background calls share a
// small concurrency cap of their own, and each one waits (up to
// backgroundYieldMax) while a recall query is in flight before it starts. A
// request already sent cannot be taken back, so a recall can still wait behind
// the background requests in flight when it arrives; the cap keeps that to
// BackgroundMax requests instead of every job's backlog.
type Gate struct {
	inner      Embedder
	metrics    CallMetrics
	background *semaphore.Weighted

	mu      sync.Mutex
	queries int
	// idle is closed while no recall query is in flight.
	idle chan struct{}
}

// NewGate wraps inner.
func NewGate(inner Embedder, cfg GateConfig) *Gate {
	g := &Gate{inner: inner, metrics: cfg.Metrics, idle: make(chan struct{})}
	close(g.idle)
	if cfg.BackgroundMax > 0 {
		g.background = semaphore.NewWeighted(int64(cfg.BackgroundMax))
	}
	return g
}

// Dims returns the wrapped embedder's dimensionality.
func (g *Gate) Dims() int { return g.inner.Dims() }

// Embed forwards to the wrapped embedder and reports the outcome.
func (g *Gate) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	class := ClassOf(ctx)
	start := time.Now()
	vecs, err := g.embed(ctx, class, texts)
	g.report(class, time.Since(start), err)
	return vecs, err
}

func (g *Gate) embed(ctx context.Context, class Class, texts []string) ([][]float32, error) {
	switch class {
	case ClassQuery:
		g.queryStarted()
		defer g.queryDone()
	case ClassBackground:
		if g.background != nil {
			if err := g.background.Acquire(ctx, 1); err != nil {
				return nil, err
			}
			defer g.background.Release(1)
		}
		if err := g.yieldToQueries(ctx); err != nil {
			return nil, err
		}
	}
	return g.inner.Embed(ctx, texts)
}

func (g *Gate) queryStarted() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.queries == 0 {
		g.idle = make(chan struct{})
	}
	g.queries++
}

func (g *Gate) queryDone() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.queries--
	if g.queries == 0 {
		close(g.idle)
	}
}

// yieldToQueries waits until no recall query is in flight, for at most
// backgroundYieldMax.
func (g *Gate) yieldToQueries(ctx context.Context) error {
	g.mu.Lock()
	idle := g.idle
	g.mu.Unlock()
	select {
	case <-idle:
		return nil
	default:
	}
	t := time.NewTimer(backgroundYieldMax)
	defer t.Stop()
	select {
	case <-idle:
		return nil
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *Gate) report(class Class, d time.Duration, err error) {
	if g.metrics == nil {
		return
	}
	if err != nil {
		g.metrics.ObserveCall(class, "error", d)
		g.metrics.CallError(class, ErrorKind(err))
		return
	}
	g.metrics.ObserveCall(class, "ok", d)
}
