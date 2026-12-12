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
