package embed_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eleboucher/memini/internal/embed"
)

// A server that numbers its vectors wrongly must fail the call: a negative
// index would panic, and a repeated one would leave another text without a
// vector.
func TestEmbedRejectsBadIndexes(t *testing.T) {
	for _, indexes := range [][2]int{{-1, 0}, {0, 0}, {0, 2}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"object":"list","model":"m","data":[
				{"object":"embedding","index":%d,"embedding":[1,2]},
				{"object":"embedding","index":%d,"embedding":[3,4]}]}`, indexes[0], indexes[1])
		}))
		c, err := embed.NewOpenAI(embed.OpenAIConfig{BaseURL: srv.URL, Model: "m", Dims: 2})
		if err != nil {
			t.Fatal(err)
		}
		vecs, err := c.Embed(context.Background(), []string{"a", "b"})
		srv.Close()
		if err == nil {
			t.Errorf("indexes %v: got %v, want an error", indexes, vecs)
		}
	}
}
