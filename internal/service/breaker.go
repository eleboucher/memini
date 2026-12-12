package service

import (
	"errors"
	"sync"
	"time"
)

const (
	// breakerThreshold is how many calls in a row must fail before a recall
	// dependency (query embedder, reranker) is skipped.
	breakerThreshold = 3
	// breakerCooloff is how long the dependency is skipped before one recall is
	// let through to probe it.
	breakerCooloff = 20 * time.Second
)

// errBreakerOpen stands in for the dependency's error while it is skipped.
var errBreakerOpen = errors.New("skipped: backend failed repeatedly, retrying after a cool-off")

// breaker keeps a dead recall dependency from charging every recall its full
// timeout. After breakerThreshold consecutive failures it refuses calls for
// breakerCooloff, then lets exactly one through as a probe: a success closes
// it, a failure starts another cool-off. The zero value is closed and ready.
type breaker struct {
	mu        sync.Mutex
	failures  int
	openUntil time.Time
	probing   bool
}

// allow reports whether the caller may call the dependency. A caller that gets
// true must report the outcome with success, failure or abandon.
func (b *breaker) allow(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failures < breakerThreshold {
		return true
	}
	if now.Before(b.openUntil) || b.probing {
		return false
	}
	b.probing = true
	return true
}

func (b *breaker) success() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures = 0
	b.probing = false
}

func (b *breaker) failure(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.probing = false
	b.failures++
	if b.failures >= breakerThreshold {
		b.openUntil = now.Add(breakerCooloff)
	}
}

// abandon reports a call that ended for a reason that says nothing about the
// dependency's health, such as the caller going away.
func (b *breaker) abandon() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.probing = false
}

// Breaker states reported by state, for the metrics gauge.
const (
	breakerClosed   = 0
	breakerOpen     = 1
	breakerHalfOpen = 2
)

// state reports where the breaker stands at now without changing it. Half-open
// covers both a cool-off that has run out and a probe in flight.
func (b *breaker) state(now time.Time) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case b.failures < breakerThreshold:
		return breakerClosed
	case now.Before(b.openUntil):
		return breakerOpen
	default:
		return breakerHalfOpen
	}
}

// Dependencies RecallBreakerState reports on.
const (
	BreakerEmbedder = "embedder"
	BreakerReranker = "reranker"
)

// RecallBreakerState returns the state of a recall-path breaker: 0 closed, 1
// open (the dependency is being skipped), 2 half-open (the next recall probes
// it). An unknown dependency reads as closed.
func (s *Service) RecallBreakerState(dependency string) int {
	switch dependency {
	case BreakerEmbedder:
		return s.recallEmbedBreaker.state(s.now())
	case BreakerReranker:
		return s.rerankBreaker.state(s.now())
	default:
		return breakerClosed
	}
}
