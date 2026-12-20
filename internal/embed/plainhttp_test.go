package embed_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eleboucher/memini/internal/embed"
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
			_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}],"model":"m","usage":{"prompt_tokens":1,"total_tokens":1}}`))
		}))
		c, err := embed.NewOpenAI(embed.OpenAIConfig{BaseURL: srv.URL + "/v1", APIKey: tc.key, Model: "m", Dims: 2})
		if err != nil {
			t.Fatalf("NewOpenAI: %v", err)
		}
		if _, err := c.Embed(context.Background(), []string{"x"}); err != nil {
			t.Fatalf("key %q: Embed: %v", tc.key, err)
		}
		srv.Close()
		if got != tc.want {
			t.Fatalf("key %q: Authorization = %q, want %q", tc.key, got, tc.want)
		}
	}
}
