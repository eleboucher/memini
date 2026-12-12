package embed_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
)

// rateLimitServer answers 429 with the given headers while limited is set and
// a valid embedding otherwise. hits counts every request.
type rateLimitServer struct {
	*httptest.Server
	limited atomic.Bool
	hits    atomic.Int64
}

func newRateLimitServer(t *testing.T, headers map[string]string) *rateLimitServer {
	t.Helper()
	s := &rateLimitServer{}
	s.limited.Store(true)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		if s.limited.Load() {
			for k, v := range headers {
				w.Header().Set(k, v)
			}
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"slow down"}}`)
			return
		}
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i := range data {
			data[i] = map[string]any{"index": i, "embedding": []float32{0, 0, 0, 1}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(s.Close)
	return s
}

func gatedClient(t *testing.T, url string) *embed.Gate {
	t.Helper()
	c, err := embed.NewOpenAI(embed.OpenAIConfig{BaseURL: url, Model: "m", Dims: 4})
	if err != nil {
		t.Fatal(err)
	}
	return embed.NewGate(c, embed.GateConfig{BackgroundMax: 1})
}

// A 429 with Retry-After: 30 must fail a recall query and a write at once with
// a RateLimitError, after a single request, instead of sleeping the budget
// away; and it must stop background calls for the advertised time without
// another request.
func TestRateLimitFailsCallersFastAndPausesBackground(t *testing.T) {
	srv := newRateLimitServer(t, map[string]string{"Retry-After": "30"})
	e := gatedClient(t, srv.URL)

	ctx, cancel := context.WithTimeout(embed.WithFallback(t.Context()), 2*time.Second)
	defer cancel()
	start := time.Now()
	_, err := embed.EmbedQueryOne(ctx, e, "q")
	var rl *embed.RateLimitError
	if !errors.As(err, &rl) {
		t.Fatalf("recall query error = %v, want a RateLimitError", err)
	}
	if rl.RetryAfter != 30*time.Second {
		t.Errorf("RetryAfter = %v, want 30s", rl.RetryAfter)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("recall query took %v, want it to fail fast", d)
	}
	if got := srv.hits.Load(); got != 1 {
		t.Errorf("requests after the recall query = %d, want 1 (no retry inside the budget)", got)
	}
	if got := embed.ErrorKind(err); got != embed.KindRateLimit {
		t.Errorf("kind = %q, want rate_limit", got)
	}

	// Background work is paused: it fails at once, without a request.
	bg, cancelBG := context.WithTimeout(embed.WithBackground(t.Context()), 5*time.Second)
	defer cancelBG()
	start = time.Now()
	_, err = e.Embed(bg, []string{"doc"})
	if !errors.As(err, &rl) {
		t.Fatalf("background error during the pause = %v, want a RateLimitError", err)
	}
	if rl.RetryAfter <= 25*time.Second || rl.RetryAfter > 30*time.Second {
		t.Errorf("background RetryAfter = %v, want what is left of the 30s pause", rl.RetryAfter)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("paused background call took %v, want it to return at once", d)
	}
	if got := srv.hits.Load(); got != 1 {
		t.Errorf("requests after the paused background call = %d, want still 1", got)
	}

	// A recall during the pause is still tried: the limit may not apply to it.
	srv.limited.Store(false)
	if _, err := embed.EmbedQueryOne(ctx, e, "q2"); err != nil {
		t.Fatalf("recall during the background pause: %v", err)
	}
}

// A caller for whom an embed error is fatal (no fallback) keeps the retry: a
// 429 followed by a success is a success. But it does not sleep through an
// advertised wait longer than the time it has left.
func TestRateLimitIsStillRetriedForACallerWithoutFallback(t *testing.T) {
	srv := newRateLimitServer(t, nil)
	e := gatedClient(t, srv.URL)
	time.AfterFunc(100*time.Millisecond, func() { srv.limited.Store(false) })
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := e.Embed(ctx, []string{"a write that must not fail"}); err != nil {
		t.Fatalf("a 429 followed by a success must succeed for a caller with no fallback: %v", err)
	}
	if got := srv.hits.Load(); got < 2 {
		t.Errorf("requests = %d, want the 429 and a retry", got)
	}

	long := newRateLimitServer(t, map[string]string{"Retry-After": "30"})
	e = gatedClient(t, long.URL)
	ctx, cancel = context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	start := time.Now()
	_, err := e.Embed(ctx, []string{"x"})
	if _, ok := errors.AsType[*embed.RateLimitError](err); !ok {
		t.Fatalf("error = %v, want a RateLimitError", err)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("took %v, want no sleep toward a Retry-After past the deadline", d)
	}
}

// A 429 with no Retry-After still fails a caller with a fallback after one
// request.
func TestRateLimitWithoutRetryAfterFailsWaitingCallerFast(t *testing.T) {
	srv := newRateLimitServer(t, nil)
	e := gatedClient(t, srv.URL)
	ctx, cancel := context.WithTimeout(embed.WithFallback(t.Context()), 5*time.Second)
	defer cancel()
	_, err := e.Embed(ctx, []string{"a write"})
	if _, ok := errors.AsType[*embed.RateLimitError](err); !ok {
		t.Fatalf("write error = %v, want a RateLimitError", err)
	}
	if got := srv.hits.Load(); got != 1 {
		t.Errorf("requests = %d, want 1", got)
	}
}

// A short advertised wait that fits the background budget is waited out by the
// gate, and the call then succeeds.
func TestBackgroundWaitsOutAShortRateLimit(t *testing.T) {
	srv := newRateLimitServer(t, map[string]string{"Retry-After-Ms": "300"})
	e := gatedClient(t, srv.URL)
	time.AfterFunc(100*time.Millisecond, func() { srv.limited.Store(false) })

	bg, cancel := context.WithTimeout(embed.WithBackground(t.Context()), 5*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := e.Embed(bg, []string{"doc"}); err != nil {
		t.Fatalf("background call: %v", err)
	}
	if d := time.Since(start); d < 250*time.Millisecond {
		t.Errorf("background call returned after %v, want it to wait the advertised 300ms", d)
	}
	if got := srv.hits.Load(); got != 2 {
		t.Errorf("requests = %d, want 2 (the 429 and one retry after the pause)", got)
	}
}
