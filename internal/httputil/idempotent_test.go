package httputil_test

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eleboucher/memini/internal/httputil"
)

type recordingRT struct{ got *http.Request }

func (r *recordingRT) RoundTrip(req *http.Request) (*http.Response, error) {
	r.got = req
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
}

func TestReplayablePOSTAddsAKeyOnlyToRereadablePOSTs(t *testing.T) {
	post, _ := http.NewRequest(http.MethodPost, "http://x/embeddings", strings.NewReader("{}"))
	get, _ := http.NewRequest(http.MethodGet, "http://x/models", nil)
	stream, _ := http.NewRequest(http.MethodPost, "http://x/embeddings", io.NopCloser(strings.NewReader("{}")))

	rec := &recordingRT{}
	rt := httputil.ReplayablePOST(rec)

	if _, err := rt.RoundTrip(post); err != nil {
		t.Fatal(err)
	}
	if rec.got.Header.Get("X-Idempotency-Key") == "" {
		t.Error("a POST with a re-readable body got no idempotency key")
	}
	if post.Header.Get("X-Idempotency-Key") != "" {
		t.Error("the caller's request was modified")
	}
	if _, err := rt.RoundTrip(get); err != nil {
		t.Fatal(err)
	}
	if rec.got.Header.Get("X-Idempotency-Key") != "" {
		t.Error("a GET got an idempotency key")
	}
	if _, err := rt.RoundTrip(stream); err != nil {
		t.Fatal(err)
	}
	if rec.got.Header.Get("X-Idempotency-Key") != "" {
		t.Error("a POST whose body cannot be re-read got an idempotency key")
	}
}

// A server that answers one request per connection and then drops the
// connection without saying so is what a model server closing an idle socket
// looks like to the pool. The second POST lands on the dead connection; with
// the key net/http sends it again on a fresh one.
func TestReplayablePOSTSurvivesAConnectionThePeerDropped(t *testing.T) {
	var served atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		served.Add(1)
		_, _ = w.Write([]byte("ok"))
	}))
	srv.Config.ConnState = func(c net.Conn, s http.ConnState) {
		if s == http.StateIdle {
			_ = c.Close()
		}
	}
	srv.Start()
	defer srv.Close()

	client := &http.Client{Transport: httputil.ReplayablePOST(httputil.NewBackendTransport())}
	for i := range 20 {
		resp, err := client.Post(srv.URL, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatalf("request %d failed on a dropped connection: %v", i, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	if served.Load() != 20 {
		t.Fatalf("served %d requests, want 20", served.Load())
	}
}
