package service

import (
	"testing"
	"time"
)

func TestBreakerOpensProbesOnceAndCloses(t *testing.T) {
	var b breaker
	now := time.Unix(1_700_000_000, 0)

	for i := range breakerThreshold {
		if !b.allow(now) {
			t.Fatalf("call %d refused before the threshold", i)
		}
		b.failure(now)
	}
	if b.allow(now) || b.allow(now.Add(breakerCooloff-time.Second)) {
		t.Fatal("call allowed during the cool-off")
	}

	now = now.Add(breakerCooloff)
	if !b.allow(now) {
		t.Fatal("probe refused after the cool-off")
	}
	if b.allow(now) {
		t.Fatal("second call allowed while the probe is in flight")
	}
	// A probe that ends without a verdict frees the slot for the next caller.
	b.abandon()
	if !b.allow(now) {
		t.Fatal("probe refused after the previous one was abandoned")
	}
	b.failure(now)
	if b.allow(now.Add(breakerCooloff - time.Second)) {
		t.Fatal("a failed probe must start a new cool-off")
	}

	now = now.Add(breakerCooloff)
	if !b.allow(now) {
		t.Fatal("probe refused after the second cool-off")
	}
	b.success()
	for range 2 {
		if !b.allow(now) {
			t.Fatal("breaker did not close after a successful probe")
		}
	}
}

func TestBreakerSuccessResetsTheFailureRun(t *testing.T) {
	var b breaker
	now := time.Unix(1_700_000_000, 0)
	for range breakerThreshold - 1 {
		b.failure(now)
	}
	b.success()
	b.failure(now)
	if !b.allow(now) {
		t.Fatal("non-consecutive failures opened the breaker")
	}
}

func TestBreakerStateFollowsTheClock(t *testing.T) {
	var b breaker
	now := time.Unix(1_700_000_000, 0)
	if got := b.state(now); got != breakerClosed {
		t.Fatalf("fresh breaker state = %d, want closed", got)
	}
	for range breakerThreshold {
		b.failure(now)
	}
	if got := b.state(now); got != breakerOpen {
		t.Fatalf("state after the threshold = %d, want open", got)
	}
	// No call in between: the cool-off ends by the clock alone.
	if got := b.state(now.Add(breakerCooloff)); got != breakerHalfOpen {
		t.Fatalf("state after the cool-off = %d, want half-open", got)
	}
	b.success()
	if got := b.state(now.Add(breakerCooloff)); got != breakerClosed {
		t.Fatalf("state after a successful probe = %d, want closed", got)
	}
}
