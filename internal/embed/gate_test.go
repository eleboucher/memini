package embed_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
)

type callEvent struct {
	class  embed.Class
	result string
	kind   string
}

type recordingCalls struct {
	mu     sync.Mutex
	events []callEvent
}

func (r *recordingCalls) ObserveCall(class embed.Class, result string, _ time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, callEvent{class: class, result: result})
}

func (r *recordingCalls) CallError(class embed.Class, kind string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, callEvent{class: class, kind: kind})
}

func (r *recordingCalls) has(want callEvent) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.events, want)
}

type failingEmbedder struct{ err error }

func (f failingEmbedder) Dims() int { return 4 }
func (f failingEmbedder) Embed(context.Context, []string) ([][]float32, error) {
	return nil, f.err
}

func TestClassOf(t *testing.T) {
	ctx := t.Context()
	if got := embed.ClassOf(ctx); got != embed.ClassWrite {
		t.Errorf("unmarked context = %q, want write", got)
	}
	bg := embed.WithBackground(ctx)
	if got := embed.ClassOf(bg); got != embed.ClassBackground {
		t.Errorf("background context = %q, want background", got)
	}
	seen := embed.Class("")
	probe := classProbe{seen: &seen}
	if _, err := embed.EmbedQueryOne(bg, probe, "q"); err != nil {
		t.Fatal(err)
	}
	if seen != embed.ClassQuery {
		t.Errorf("recall query inside a background context = %q, want recall", seen)
	}
}

type classProbe struct{ seen *embed.Class }

func (classProbe) Dims() int { return 4 }
func (p classProbe) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	*p.seen = embed.ClassOf(ctx)
	return make([][]float32, len(texts)), nil
}

func TestGateReportsClassAndErrorKind(t *testing.T) {
	calls := &recordingCalls{}
	ok := embed.NewGate(embedtest.New(4), embed.GateConfig{Metrics: calls})
	if _, err := embed.EmbedQueryOne(t.Context(), ok, "q"); err != nil {
		t.Fatal(err)
	}
	if _, err := ok.Embed(embed.WithBackground(t.Context()), []string{"doc"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []callEvent{
		{class: embed.ClassQuery, result: "ok"},
		{class: embed.ClassBackground, result: "ok"},
	} {
		if !calls.has(want) {
			t.Errorf("missing event %+v in %+v", want, calls.events)
		}
	}

	bad := embed.NewGate(failingEmbedder{err: fmt.Errorf("embed: %w", context.DeadlineExceeded)},
		embed.GateConfig{Metrics: calls})
	if _, err := bad.Embed(t.Context(), []string{"doc"}); err == nil {
		t.Fatal("want the inner error")
	}
	for _, want := range []callEvent{
		{class: embed.ClassWrite, result: "error"},
		{class: embed.ClassWrite, kind: embed.KindTimeout},
	} {
		if !calls.has(want) {
			t.Errorf("missing event %+v in %+v", want, calls.events)
		}
	}
}

func TestErrorKind(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"deadline", fmt.Errorf("embed: %w", context.DeadlineExceeded), embed.KindTimeout},
		{"canceled", context.Canceled, embed.KindCanceled},
		{"dial", &net.OpError{Op: "dial", Err: errors.New("connection refused")}, embed.KindConnect},
		{"eof", io.ErrUnexpectedEOF, embed.KindConnect},
		{"dims", &embed.DimensionMismatchError{Got: 3, Want: 4}, embed.KindDims},
		{"other", errors.New("boom"), embed.KindOther},
	} {
		if got := embed.ErrorKind(tc.err); got != tc.want {
			t.Errorf("%s: kind = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestErrorKindFromEndpoint checks the kinds that only a real response can
// produce, through the client the server uses.
func TestErrorKindFromEndpoint(t *testing.T) {
	status := http.StatusTooManyRequests
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("x-should-retry", "false")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"error":{"message":"no"}}`)
	}))
	defer srv.Close()
	c, err := embed.NewOpenAI(embed.OpenAIConfig{BaseURL: srv.URL, Model: "m", Dims: 4})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Embed(t.Context(), []string{"x"})
	if got := embed.ErrorKind(err); got != embed.KindRateLimit {
		t.Errorf("429: kind = %q (%v), want rate_limit", got, err)
	}
	status = http.StatusBadRequest
	_, err = c.Embed(t.Context(), []string{"x"})
	if got := embed.ErrorKind(err); got != embed.KindHTTPStatus {
		t.Errorf("400: kind = %q (%v), want http_status", got, err)
	}
	srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err = embed.EmbedQueryOne(ctx, c, "x")
	if got := embed.ErrorKind(err); got != embed.KindConnect {
		t.Errorf("closed endpoint: kind = %q (%v), want connect", got, err)
	}
}

// serialBackend models a local model server: one request at a time, first
// come first served, a fixed time per request.
type serialBackend struct {
	slot chan struct{}
	per  time.Duration
}

func newSerialBackend(per time.Duration) *serialBackend {
	return &serialBackend{slot: make(chan struct{}, 1), per: per}
}

func (s *serialBackend) Dims() int { return 4 }
func (s *serialBackend) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	select {
	case s.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-s.slot }()
	select {
	case <-time.After(s.per):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return make([][]float32, len(texts)), nil
}

// TestGateRecallNotQueuedBehindBackground is the default-config case: no
// MEMINI_EMBED_MAX_CONCURRENCY, a backend that serves one request at a time,
// and several background jobs each working through a large batch. Without the
// gate every job has a request queued at the backend and the recall query
// waits behind all of them.
func TestGateRecallNotQueuedBehindBackground(t *testing.T) {
	const (
		per    = 40 * time.Millisecond
		jobs   = 8
		budget = 5 * per
	)
	backend := newSerialBackend(per)
	gate := embed.NewGate(backend, embed.GateConfig{BackgroundMax: 1})
	batched := embed.NewBatched(gate, 1, 0, 0)

	bg, stop := context.WithCancel(embed.WithBackground(t.Context()))
	var wg sync.WaitGroup
	for range jobs {
		wg.Go(func() {
			_, _ = batched.Embed(bg, make([]string, 100))
		})
	}
	defer wg.Wait()
	defer stop()
	time.Sleep(2 * per) // let every job reach the backend queue

	for i := range 5 {
		ctx, cancel := context.WithTimeout(t.Context(), budget)
		start := time.Now()
		_, err := embed.EmbedQueryOne(ctx, batched, "q")
		cancel()
		if err != nil {
			t.Fatalf("recall query %d failed after %v with a %v budget: %v", i, time.Since(start), budget, err)
		}
		time.Sleep(per / 2)
	}
}

func TestGateBackgroundYieldsToQueriesAndIsCapped(t *testing.T) {
	inner := &blockingEmbedder{dims: 4, enter: make(chan struct{}, 8), hold: make(chan struct{})}
	gate := embed.NewGate(inner, embed.GateConfig{BackgroundMax: 1})
	bg := embed.WithBackground(t.Context())

	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { _, _ = embed.EmbedQueryOne(t.Context(), gate, "q") })
	<-inner.enter // the query is in flight

	wg.Go(func() { _, _ = gate.Embed(bg, []string{"a"}) })
	wg.Go(func() { _, _ = gate.Embed(bg, []string{"b"}) })
	select {
	case <-inner.enter:
		t.Fatal("a background call started while a recall query was in flight")
	case <-time.After(50 * time.Millisecond):
	}

	inner.hold <- struct{}{} // finish the query
	<-inner.enter            // one background call starts
	select {
	case <-inner.enter:
		t.Fatal("a second background call started past the cap of 1")
	case <-time.After(50 * time.Millisecond):
	}
	// A write is not held back by the background cap.
	wg.Go(func() { _, _ = gate.Embed(t.Context(), []string{"w"}) })
	<-inner.enter
	close(inner.hold)
}
