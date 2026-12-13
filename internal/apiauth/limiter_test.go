package apiauth

import (
	"sync"
	"testing"
	"time"
)

func TestNewLimiterIsNilWhenBothLimitsAreUnset(t *testing.T) {
	if l := NewLimiter(0, 0); l != nil {
		t.Fatalf("NewLimiter(0, 0) = %+v, want nil", l)
	}
	var l *Limiter
	for range 1000 {
		release, _, _, ok := l.Acquire("k")
		if !ok {
			t.Fatal("a nil limiter must admit every request")
		}
		release()
	}
}

func TestLimiterInFlight(t *testing.T) {
	l := NewLimiter(2, 0)
	r1, _, _, ok1 := l.Acquire("a")
	_, _, _, ok2 := l.Acquire("a")
	if !ok1 || !ok2 {
		t.Fatal("the first two requests must be admitted")
	}
	if _, retry, reason, ok := l.Acquire("a"); ok || retry < time.Second || reason == "" {
		t.Fatalf("third concurrent request: ok=%v retry=%v reason=%q, want a refusal with a wait and a reason", ok, retry, reason)
	}
	// Another key has its own count.
	if _, _, _, ok := l.Acquire("b"); !ok {
		t.Fatal("a different key must not be held back by a's in-flight requests")
	}
	r1()
	r1() // a double release must not free a second slot
	if _, _, _, ok := l.Acquire("a"); !ok {
		t.Fatal("a released slot must be reusable")
	}
	if _, _, _, ok := l.Acquire("a"); ok {
		t.Fatal("releasing one slot twice must not admit two more requests")
	}
}

func TestLimiterPerMinute(t *testing.T) {
	l := NewLimiter(0, 6) // one token per 10s, burst of 6
	now := time.Unix(1_000_000, 0)
	l.now = func() time.Time { return now }
	for i := range 6 {
		release, _, _, ok := l.Acquire("a")
		if !ok {
			t.Fatalf("request %d of the minute's quota was refused", i+1)
		}
		release()
	}
	_, retry, _, ok := l.Acquire("a")
	if ok || retry != 10*time.Second {
		t.Fatalf("seventh request: ok=%v retry=%v, want a refusal with a 10s wait", ok, retry)
	}
	if _, _, _, ok := l.Acquire("b"); !ok {
		t.Fatal("a different key must have its own quota")
	}
	now = now.Add(4 * time.Second)
	if _, retry, _, ok := l.Acquire("a"); ok || retry != 6*time.Second {
		t.Fatalf("after 4s: ok=%v retry=%v, want a refusal with a 6s wait", ok, retry)
	}
	now = now.Add(6 * time.Second)
	if _, _, _, ok := l.Acquire("a"); !ok {
		t.Fatal("after the wait one request must be admitted")
	}
	now = now.Add(time.Hour)
	admitted := 0
	for range 20 {
		if _, _, _, ok := l.Acquire("a"); ok {
			admitted++
		}
	}
	if admitted != 6 {
		t.Fatalf("after a long idle period %d requests were admitted at once, want the minute's quota of 6", admitted)
	}
}

func TestLimiterInFlightRefusalSpendsNoToken(t *testing.T) {
	l := NewLimiter(1, 2)
	release, _, _, _ := l.Acquire("a")
	for range 5 {
		if _, _, _, ok := l.Acquire("a"); ok {
			t.Fatal("over the in-flight limit")
		}
	}
	release()
	if _, _, _, ok := l.Acquire("a"); !ok {
		t.Fatal("the second token must still be there after in-flight refusals")
	}
}

func TestLimiterConcurrent(t *testing.T) {
	l := NewLimiter(4, 0)
	var wg sync.WaitGroup
	var mu sync.Mutex
	cur, peak := 0, 0
	for range 64 {
		wg.Go(func() {
			release, _, _, ok := l.Acquire("a")
			if !ok {
				return
			}
			mu.Lock()
			cur++
			peak = max(peak, cur)
			mu.Unlock()
			time.Sleep(time.Millisecond)
			mu.Lock()
			cur--
			mu.Unlock()
			release()
		})
	}
	wg.Wait()
	if peak > 4 {
		t.Fatalf("%d requests ran at once, limit is 4", peak)
	}
}
