package embed

import (
	"context"
	"time"
)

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
	// Metrics is optional.
	Metrics CallMetrics
}

// Gate is the one place every backend-bound Embed call passes through,
// whatever the configuration. It sits below the batch and cache wrappers, so
// it sees one event per real request.
type Gate struct {
	inner   Embedder
	metrics CallMetrics
}

// NewGate wraps inner.
func NewGate(inner Embedder, cfg GateConfig) *Gate {
	return &Gate{inner: inner, metrics: cfg.Metrics}
}

// Dims returns the wrapped embedder's dimensionality.
func (g *Gate) Dims() int { return g.inner.Dims() }

// Embed forwards to the wrapped embedder and reports the outcome.
func (g *Gate) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	class := ClassOf(ctx)
	start := time.Now()
	vecs, err := g.inner.Embed(ctx, texts)
	g.report(class, time.Since(start), err)
	return vecs, err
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
