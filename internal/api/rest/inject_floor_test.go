package rest_test

import (
	"context"
	"encoding/json"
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

// injectFloorServer is a keyless server whose built-in injection floor is
// overridden when injectMinScore is non-nil, as cmd/memini does in the
// anchored ranking mode.
func injectFloorServer(t *testing.T, injectMinScore *float64) (http.Handler, *sqlitevec.Store) {
	t.Helper()
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "floor.db"), dims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	r := chi.NewRouter()
	rest.New(service.New(st, embedtest.New(dims)), rest.AuthConfig{
		NamespaceHeader: nsHdr, DefaultNamespace: "default", HomeHeader: homeHdr,
		InjectMinScore: injectMinScore,
	}).Mount(r)
	return r, st
}

func handshakeFloors(t *testing.T, h http.Handler) (recall, pretool any, source string) {
	t.Helper()
	rec := do(t, h, http.MethodPost, "/v1/handshake", "", "", handshakeBody(map[string]any{"cwd_basename": "proj"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("handshake: %d (%s)", rec.Code, rec.Body)
	}
	var resp handshakeRespDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return resp.Settings["inject_recall_min_score"], resp.Settings["inject_pretool_min_score"],
		resp.SettingsSources["inject_recall_min_score"]
}

func TestHandshakePushesTheBuiltInInjectionFloorByDefault(t *testing.T) {
	h, _ := injectFloorServer(t, nil)
	recall, pretool, source := handshakeFloors(t, h)
	if recall != 0.5 || pretool != 0.5 || source != "default" {
		t.Fatalf("got recall %v, pretool %v, source %q; want 0.5, 0.5, default", recall, pretool, source)
	}
}

func TestHandshakePushesTheModeFloorAndAnOperatorFloorStillWins(t *testing.T) {
	floor := 0.05
	h, st := injectFloorServer(t, &floor)
	recall, pretool, source := handshakeFloors(t, h)
	if recall != 0.05 || pretool != 0.05 || source != "default" {
		t.Fatalf("got recall %v, pretool %v, source %q; want 0.05, 0.05, default", recall, pretool, source)
	}

	// The defaults editor's endpoint keeps the plain built-in, so saving the
	// editor cannot pin the mode's floor into the global layer.
	rec := do(t, h, http.MethodGet, "/v1/settings/defaults", "", "", nil)
	var defaults map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &defaults); err != nil || defaults["inject_recall_min_score"] != 0.5 {
		t.Fatalf("settings defaults: %v, %s", err, rec.Body)
	}

	operator := 0.3
	if err := st.SetGlobalClientSettings(context.Background(), store.ClientSettings{InjectRecallMinScore: &operator}); err != nil {
		t.Fatalf("set global: %v", err)
	}
	recall, pretool, source = handshakeFloors(t, h)
	if recall != 0.3 || pretool != 0.05 || source != "global" {
		t.Fatalf("got recall %v, pretool %v, source %q; want the operator's 0.3 from global, pretool still 0.05", recall, pretool, source)
	}
}
