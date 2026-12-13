package rest_test

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/eleboucher/memini/internal/api/rest"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// newServerWithAuth is newServerWithKeyStore with a hook to set the opt-in
// AuthConfig fields a test is about.
func newServerWithAuth(t *testing.T, adminKey string, mutate func(*rest.AuthConfig), svcOpts ...service.Option) (http.Handler, store.APIKeyStore) {
	t.Helper()
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "rest-auth.db"), dims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := rest.AuthConfig{
		APIKey: adminKey, APIKeyStore: st, NamespaceHeader: nsHdr, DefaultNamespace: "default", HomeHeader: homeHdr,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	r := chi.NewRouter()
	rest.New(service.New(st, embedtest.New(dims), svcOpts...), cfg).Mount(r)
	return r, st
}

func putKeys(t *testing.T, ks store.APIKeyStore, keys ...store.APIKey) {
	t.Helper()
	for _, k := range keys {
		if err := ks.PutAPIKey(context.Background(), k); err != nil {
			t.Fatalf("PutAPIKey(%s): %v", k.Name, err)
		}
	}
}

var maintenanceEndpoints = []struct {
	name, path string
	body       any
}{
	{"fsck", "/v1/fsck", nil},
	{"dedup all", "/v1/dedup", map[string]any{"all_namespaces": true, "dry_run": true}},
	{"move", "/v1/namespaces/move", map[string]any{"to": "elsewhere", "dry_run": true}},
	{"split", "/v1/namespaces/split", map[string]any{"dry_run": true}},
}

func TestMaintenanceOpenToEveryKeyByDefault(t *testing.T) {
	h, ks := newServerWithAuth(t, "env-key", nil)
	putKeys(t, ks, store.APIKey{Name: "bot", Hash: hashOf("tok-bot")})
	for _, ep := range maintenanceEndpoints {
		if rec := do(t, h, http.MethodPost, ep.path, "proj", "tok-bot", ep.body); rec.Code != http.StatusOK {
			t.Errorf("%s with the setting unset: want 200, got %d (%s)", ep.name, rec.Code, rec.Body)
		}
	}
}

func TestAdminOnlyMaintenance(t *testing.T) {
	h, ks := newServerWithAuth(t, "env-key", func(c *rest.AuthConfig) { c.AdminOnlyMaintenance = true })
	putKeys(t, ks,
		store.APIKey{Name: "bot", Hash: hashOf("tok-bot")},
		store.APIKey{Name: "ops", Hash: hashOf("tok-ops"), Admin: true})
	for _, ep := range maintenanceEndpoints {
		if rec := do(t, h, http.MethodPost, ep.path, "proj", "tok-bot", ep.body); rec.Code != http.StatusForbidden {
			t.Errorf("%s as a non-admin key: want 403, got %d (%s)", ep.name, rec.Code, rec.Body)
		}
		for _, tok := range []string{"tok-ops", "env-key"} {
			if rec := do(t, h, http.MethodPost, ep.path, "proj", tok, ep.body); rec.Code != http.StatusOK {
				t.Errorf("%s as %s: want 200, got %d (%s)", ep.name, tok, rec.Code, rec.Body)
			}
		}
	}
	// Dedup of the caller's own namespace is not a cross-namespace operation.
	if rec := do(t, h, http.MethodPost, "/v1/dedup", "proj", "tok-bot", map[string]any{"dry_run": true}); rec.Code != http.StatusOK {
		t.Errorf("single-namespace dedup as a non-admin key: want 200, got %d (%s)", rec.Code, rec.Body)
	}
}

func TestAdminOnlyMaintenanceLeavesKeylessServerOpen(t *testing.T) {
	h, _ := newServerWithAuth(t, "", func(c *rest.AuthConfig) { c.AdminOnlyMaintenance = true })
	for _, ep := range maintenanceEndpoints {
		if rec := do(t, h, http.MethodPost, ep.path, "proj", "", ep.body); rec.Code != http.StatusOK {
			t.Errorf("%s with no keys configured: want 200, got %d (%s)", ep.name, rec.Code, rec.Body)
		}
	}
}
