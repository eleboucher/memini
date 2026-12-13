package embed_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/httputil"
)

type headerRecorder struct {
	next http.RoundTripper
	keys []string
}

func (h *headerRecorder) RoundTrip(r *http.Request) (*http.Response, error) {
	h.keys = append(h.keys, r.Header.Get("X-Idempotency-Key"))
	return h.next.RoundTrip(r)
}

// The resend on a connection the server closed only works when the SDK's
// request body can be re-read; the transport then marks it with an
// idempotency key. Pin that the embeddings client's requests get one.
func TestEmbedRequestsCarryAnIdempotencyKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"index": 0, "embedding": []float32{0, 0, 0, 1}}},
		})
	}))
	defer srv.Close()

	rec := &headerRecorder{next: http.DefaultTransport}
	c, err := embed.NewOpenAI(embed.OpenAIConfig{
		BaseURL: srv.URL, Model: "m", Dims: 4,
		HTTPClient: &http.Client{Transport: httputil.ReplayablePOST(rec)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Embed(context.Background(), []string{"hello"}); err != nil {
		t.Fatalf("embed: %v", err)
	}
	if len(rec.keys) != 1 || rec.keys[0] == "" {
		t.Fatalf("requests seen with keys %q, want one request carrying an idempotency key", rec.keys)
	}
}
