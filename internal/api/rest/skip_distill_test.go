package rest_test

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/eleboucher/memini/internal/api/rest"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// POST /v1/memories builds facts from a new capture unless the request says
// skip_distill. A request without the field behaves as it always has.
func TestRememberSkipDistill(t *testing.T) {
	const capture = "user: which db?\nassistant: We decided to use Postgres instead of SQLite because we need concurrent writes."
	for _, tc := range []struct {
		name string
		body map[string]any
		want int
	}{
		{"field absent", map[string]any{"content": capture, "tier": "episodic"}, 1},
		{"false", map[string]any{"content": capture, "tier": "episodic", "skip_distill": false}, 1},
		{"true", map[string]any{"content": capture, "tier": "episodic", "skip_distill": true}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "rest.db"), dims)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })
			svc := service.New(st, embedtest.New(dims), service.WithExtractOnWrite(true))
			h := chi.NewRouter()
			rest.New(svc, rest.AuthConfig{
				APIKey: apiKey, NamespaceHeader: nsHdr, DefaultNamespace: "default", HomeHeader: homeHdr,
			}).Mount(h)

			rec := do(t, h, http.MethodPost, "/v1/memories", "alice", apiKey, tc.body)
			if rec.Code != http.StatusCreated {
				t.Fatalf("remember: want 201, got %d (%s)", rec.Code, rec.Body)
			}
			svc.WaitBackground()
			facts, err := st.List(ctx, "alice", store.Filter{Tiers: []memory.Tier{memory.TierSemantic, memory.TierProcedural}}, 0)
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			if len(facts) != tc.want {
				t.Fatalf("durable facts = %d, want %d", len(facts), tc.want)
			}
		})
	}
}
