package embed

import (
	"context"
	"errors"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"
)

// backgroundYieldMax bounds how long one background call stands aside for
// recall queries. Without a bound a steady stream of recalls would starve
// repair and backfill until their own budgets ran out.
const backgroundYieldMax = 2 * time.Second

// backgroundPauseMax bounds one rate-limit pause, whatever the endpoint
// advertised: past it background work asks again rather than trusting a wait
// of hours.
const backgroundPauseMax = 5 * time.Minute

// backgroundPauseRetries is how many times one background call waits out a
// pause and tries again before giving the rate-limit error to its caller.
const backgroundPauseRetries = 3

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
//
// It also holds the rate-limit pause. When any call comes back with a
// RateLimitError that advertises a wait, background calls stop until that time
// (at most backgroundPauseMax): one whose deadline falls inside the pause gets
// a RateLimitError at once, without a request, and one that can afford the
// wait sleeps here, holding no concurrency slot, then tries again. Recall
// queries and writes are never paused: a 429 answers them at once, and the
// limit that stopped a large batch may not apply to a single short text.
type Gate struct {
	inner      Embedder
	metrics    CallMetrics
	background *semaphore.Weighted

	mu      sync.Mutex
	queries int
	// idle is closed while no recall query is in flight.
	idle chan struct{}
	// pausedUntil is when background calls may resume after a rate limit.
	pausedUntil time.Time
	// lastCall is when the backend last answered a request, for KeepWarm.
	lastCall time.Time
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
	if err == nil {
		// Only an answer counts: a request that timed out on a cold load did
		// not warm the model, and must not put off the keep-warm that will.
		g.mu.Lock()
		g.lastCall = time.Now()
		g.mu.Unlock()
	}
	g.report(class, time.Since(start), err)
	return vecs, err
}

// keepWarmText is what a keep-warm request embeds. The gate sits below the
// cache, so the same text reaches the backend every time.
const keepWarmText = "keep warm"

// KeepWarm sends a one-text background request whenever the backend has gone
// interval without one, until ctx ends, so a model server that unloads an idle
// model keeps it loaded. Each request is bounded by timeout, which should
// allow for a cold load (30 seconds when it is not positive). Being a
// background call it is counted against the background cap, stands aside for
// recall queries, and is not sent while a rate limit has background work
// paused. A non-positive interval returns at once.
func (g *Gate) KeepWarm(ctx context.Context, interval, timeout time.Duration) {
	if interval <= 0 {
		return
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx = WithBackground(ctx)
	t := time.NewTimer(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		g.mu.Lock()
		idle := time.Since(g.lastCall)
		g.mu.Unlock()
		if idle < interval {
			t.Reset(interval - idle)
			continue
		}
		if g.PausedFor() == 0 {
			pctx, cancel := context.WithTimeout(ctx, timeout)
			_, _ = g.Embed(pctx, []string{keepWarmText})
			cancel()
		}
		t.Reset(interval)
	}
}

func (g *Gate) embed(ctx context.Context, class Class, texts []string) ([][]float32, error) {
	switch class {
	case ClassQuery:
		g.queryStarted()
		defer g.queryDone()
	case ClassBackground:
		return g.embedBackground(ctx, texts)
	}
	vecs, err := g.inner.Embed(ctx, texts)
	g.notePause(err)
	return vecs, err
}

func (g *Gate) embedBackground(ctx context.Context, texts []string) ([][]float32, error) {
	for attempt := 0; ; attempt++ {
		if err := g.waitPause(ctx); err != nil {
			return nil, err
		}
		vecs, err := g.backgroundOnce(ctx, texts)
		if !g.notePause(err) || attempt >= backgroundPauseRetries {
			return vecs, err
		}
	}
}

func (g *Gate) backgroundOnce(ctx context.Context, texts []string) ([][]float32, error) {
	if g.background != nil {
		if err := g.background.Acquire(ctx, 1); err != nil {
			return nil, err
		}
		defer g.background.Release(1)
	}
	if err := g.yieldToQueries(ctx); err != nil {
		return nil, err
	}
	return g.inner.Embed(ctx, texts)
}

// notePause starts or extends the background pause when err is a rate limit
// that advertises a wait, and reports whether it did.
func (g *Gate) notePause(err error) bool {
	var limited *RateLimitError
	if !errors.As(err, &limited) || limited.RetryAfter <= 0 {
		return false
	}
	until := time.Now().Add(min(limited.RetryAfter, backgroundPauseMax))
	g.mu.Lock()
	defer g.mu.Unlock()
	if until.After(g.pausedUntil) {
		g.pausedUntil = until
	}
	return true
}

// PausedFor returns how much longer background calls are paused, 0 when they
// are not.
func (g *Gate) PausedFor() time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	return max(time.Until(g.pausedUntil), 0)
}

// waitPause blocks a background call until the pause ends. A call whose
// deadline comes first is refused at once: waiting would only turn the rate
// limit into a timeout.
func (g *Gate) waitPause(ctx context.Context) error {
	left := g.PausedFor()
	if left <= 0 {
		return nil
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < left {
		return &RateLimitError{RetryAfter: left}
	}
	t := time.NewTimer(left)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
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
