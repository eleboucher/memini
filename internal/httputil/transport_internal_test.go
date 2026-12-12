package httputil

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

var fastTimings = transportTimings{
	idleConn:          100 * time.Millisecond,
	dial:              time.Second,
	tlsHandshake:      time.Second,
	keepAliveIdle:     time.Second,
	keepAliveInterval: time.Second,
	keepAliveCount:    3,
	h2Ping:            50 * time.Millisecond,
	h2PingTimeout:     50 * time.Millisecond,
}

func tlsClient(srv *httptest.Server, tt transportTimings) *http.Client {
	t := newBackendTransport(tt)
	t.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	return &http.Client{Transport: t}
}

func get(t *testing.T, c *http.Client, url string) *http.Response {
	t.Helper()
	resp, err := c.Post(url, "application/json", nil)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp
}

// A custom dialer must not cost the transport HTTP/2.
func TestBackendTransportKeepsHTTP2(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	resp := get(t, tlsClient(srv, defaultTransportTimings), srv.URL)
	if resp.ProtoMajor != 2 {
		t.Fatalf("negotiated HTTP/%d, want HTTP/2", resp.ProtoMajor)
	}
}

// A model that takes far longer than every connection-level timeout to answer
// is slow, not dead: the request must complete, over HTTP/1.1 and over HTTP/2
// (where pings run while it waits).
func TestBackendTransportDoesNotCutOffASlowServer(t *testing.T) {
	const work = 500 * time.Millisecond // 5x idleConn, 10x the ping timeouts
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(work)
		_, _ = io.WriteString(w, "done")
	})

	h1 := httptest.NewServer(handler)
	defer h1.Close()
	if resp := get(t, &http.Client{Transport: newBackendTransport(fastTimings)}, h1.URL); resp.StatusCode != http.StatusOK {
		t.Fatalf("HTTP/1.1 status = %d", resp.StatusCode)
	}

	h2 := httptest.NewUnstartedServer(handler)
	h2.EnableHTTP2 = true
	h2.StartTLS()
	defer h2.Close()
	resp := get(t, tlsClient(h2, fastTimings), h2.URL)
	if resp.StatusCode != http.StatusOK || resp.ProtoMajor != 2 {
		t.Fatalf("HTTP/2 status = %d over HTTP/%d", resp.StatusCode, resp.ProtoMajor)
	}
}

// blackholeServer answers the first request on each connection and never
// answers a later one on the same connection, while leaving it open: what a
// NAT or proxy that silently dropped the flow looks like to the client.
func blackholeServer(t *testing.T) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	seen := map[string]int{}
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.RemoteAddr]++
		reused := seen[r.RemoteAddr] > 1
		mu.Unlock()
		if reused {
			<-release
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})
	return srv
}

// A pooled connection that went dead while idle must not be what the next
// request is written to: past the idle lifetime the transport dials afresh.
func TestBackendTransportRetiresIdleConnections(t *testing.T) {
	srv := blackholeServer(t)
	c := &http.Client{Transport: newBackendTransport(fastTimings), Timeout: 2 * time.Second}

	get(t, c, srv.URL)
	// Reused at once, the connection is the dead one: the fake is doing its job.
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := c.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatal("a request on the reused connection was answered; the fake server is not dropping it")
	}

	get(t, c, srv.URL)
	time.Sleep(3 * fastTimings.idleConn)
	get(t, c, srv.URL) // would hang on the dead connection if it were still pooled
}

func TestSetBackendIdleConnTimeoutAppliesToNewTransports(t *testing.T) {
	t.Cleanup(func() { SetBackendIdleConnTimeout(0) })
	if got := NewBackendTransport().IdleConnTimeout; got != defaultTransportTimings.idleConn {
		t.Fatalf("default idle timeout = %v, want %v", got, defaultTransportTimings.idleConn)
	}
	SetBackendIdleConnTimeout(30 * time.Second)
	if got := NewBackendTransport().IdleConnTimeout; got != 30*time.Second {
		t.Fatalf("idle timeout after override = %v, want 30s", got)
	}
}
