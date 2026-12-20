package llm_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eleboucher/memini/internal/llm"
)

// An OpenAI-compatible endpoint over plain HTTP (an in-cluster LiteLLM, say)
// still gets the API key as a bearer token (issue #117).
func TestOpenAIPlainHTTPSendsAPIKey(t *testing.T) {
	for _, tc := range []struct{ key, want string }{
		{"secret", "Bearer secret"},
		{"", ""},
	} {
		var got string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hi"}}]}`))
		}))
		c, err := llm.NewOpenAI(llm.OpenAIConfig{BaseURL: srv.URL, APIKey: tc.key, Model: "m"})
		if err != nil {
			t.Fatalf("NewOpenAI: %v", err)
		}
		if _, err := c.Complete(context.Background(), "sys", "q"); err != nil {
			t.Fatalf("key %q: Complete: %v", tc.key, err)
		}
		srv.Close()
		if got != tc.want {
			t.Fatalf("key %q: Authorization = %q, want %q", tc.key, got, tc.want)
		}
	}
}
