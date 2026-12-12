package embed_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
)

// TestRetryDoesNotReuseAConnectionThePeerClosed: the endpoint answers the
// first request on a connection and slams the connection shut on the next one.
// The recall query that hits the dead connection must still succeed inside its
// single retry, and on a different connection.
func TestRetryDoesNotReuseAConnectionThePeerClosed(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]int{}
	var served []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.RemoteAddr]++
		reused := seen[r.RemoteAddr] > 1
		if !reused {
			served = append(served, r.RemoteAddr)
		}
		mu.Unlock()
		if reused {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"index": 0, "embedding": []float32{0, 0, 0, 1}}},
		})
	}))
	defer srv.Close()

	c, err := embed.NewOpenAI(embed.OpenAIConfig{BaseURL: srv.URL, Model: "m", Dims: 4})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		_, err := embed.EmbedQueryOne(ctx, c, "q")
		cancel()
		if err != nil {
			t.Fatalf("query %d: %v", i, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(served) != 3 {
		t.Fatalf("served %d requests, want 3", len(served))
	}
	if served[0] == served[1] || served[1] == served[2] {
		t.Fatalf("a request was answered on a connection the peer had closed: %v", served)
	}
}
