package importer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eleboucher/memini/internal/memory"
)

// skip_distill is on the wire only when asked for: a server from before the
// field existed rejects unknown fields, so the default body must not carry it.
func TestRemotePutSkipDistill(t *testing.T) {
	for _, tc := range []struct {
		name string
		skip bool
	}{
		{"default", false},
		{"no-distill", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				if err := json.Unmarshal(raw, &body); err != nil {
					t.Errorf("body: %v", err)
				}
				w.WriteHeader(http.StatusCreated)
			}))
			defer srv.Close()

			c := NewRemoteClient(srv.URL, "", "")
			rec := Record{ID: "r1", Namespace: "ns", Tier: memory.TierEpisodic, Content: "user: hi\nassistant: hello"}
			if err := c.put(context.Background(), rec, Options{SkipDistill: tc.skip}); err != nil {
				t.Fatalf("put: %v", err)
			}
			got, present := body["skip_distill"]
			if present != tc.skip {
				t.Fatalf("skip_distill present = %v, want %v (body %v)", present, tc.skip, body)
			}
			if tc.skip && got != true {
				t.Fatalf("skip_distill = %v, want true", got)
			}
		})
	}
}
