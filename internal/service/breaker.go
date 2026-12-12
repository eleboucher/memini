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
