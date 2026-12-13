package apiauth

import (
	"math"
	"sync"
	"time"
)

// Limiter bounds how many recall and answer requests one key may have in
// flight and how many it may start per minute. State is in memory, so each
// server process counts on its own. A key is identified by its name; the env
// key and unauthenticated dev mode have no name and share one bucket.
//
// A nil *Limiter allows everything, which is what both limits unset produce.
type Limiter struct {
	maxInFlight int
	perMinute   int
	now         func() time.Time

	mu   sync.Mutex
	keys map[string]*limiterState
}

type limiterState struct {
	inFlight int
	tokens   float64
	at       time.Time
}

// NewLimiter returns a limiter enforcing the given limits, each 0 for none, or
// nil when both are 0.
func NewLimiter(maxInFlight, perMinute int) *Limiter {
	if maxInFlight <= 0 && perMinute <= 0 {
		return nil
	}
	return &Limiter{
		maxInFlight: maxInFlight, perMinute: perMinute,
		now: time.Now, keys: make(map[string]*limiterState),
	}
}

// Acquire admits one request for key. On ok the caller must call release when
// the request ends. Otherwise retryAfter says how long to wait before trying
// again and reason names the limit that was hit.
//
// The per-minute limit is a token bucket holding up to a minute's worth of
// requests, refilled continuously. A request refused for being over the
// in-flight limit does not spend a token.
func (l *Limiter) Acquire(key string) (release func(), retryAfter time.Duration, reason string, ok bool) {
	if l == nil {
		return func() {}, 0, "", true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	st := l.keys[key]
	if st == nil {
		st = &limiterState{tokens: float64(l.perMinute), at: now}
		l.keys[key] = st
	}
	if l.maxInFlight > 0 && st.inFlight >= l.maxInFlight {
		return nil, time.Second, "too many requests in flight", false
	}
	if l.perMinute > 0 {
		perSecond := float64(l.perMinute) / 60
		st.tokens = math.Min(float64(l.perMinute), st.tokens+now.Sub(st.at).Seconds()*perSecond)
		st.at = now
		if st.tokens < 1 {
			wait := time.Duration(math.Ceil((1-st.tokens)/perSecond)) * time.Second
			return nil, max(wait, time.Second), "per-minute request limit reached", false
		}
		st.tokens--
	}
	st.inFlight++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			st.inFlight--
			l.mu.Unlock()
		})
	}, 0, "", true
}
