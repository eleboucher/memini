package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/eleboucher/memini/internal/config"
)

// wrongWidthEmbedServer answers every embeddings request with one vector of
// the given width, whatever was asked.
func wrongWidthEmbedServer(t *testing.T, width int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data":   []map[string]any{{"object": "embedding", "index": 0, "embedding": make([]float32, width)}},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func embedDimsEnv(t *testing.T, embedURL string) {
	t.Helper()
	t.Setenv("MEMINI_BACKEND", "sqlite")
	t.Setenv("MEMINI_SQLITE_PATH", filepath.Join(t.TempDir(), "memini.db"))
	t.Setenv("MEMINI_EMBED_BASE_URL", embedURL)
	t.Setenv("MEMINI_EMBED_MODEL", "fake")
	t.Setenv("MEMINI_EMBED_DIMS", "8")
	t.Setenv("MEMINI_UI_ENABLED", "false")
	t.Setenv("MEMINI_DEFAULT_NAMESPACE", "it-embed-dims")
	t.Setenv("MEMINI_API_KEY", "")
}

// TestBootProbeNamesDimensionMismatch pins that a wrong MEMINI_EMBED_DIMS is
// reported for what it is at boot and in verbose healthz, instead of as an
// unreachable endpoint, and that the server still starts by default.
func TestBootProbeNamesDimensionMismatch(t *testing.T) {
	embedDimsEnv(t, wrongWidthEmbedServer(t, 4).URL+"/v1")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))
	reg := prometheus.NewRegistry()
	svc, st, deps, joinWorkers, cleanup, err := buildServiceStack(context.Background(), cfg, log, reg)
	if err != nil {
		t.Fatalf("buildServiceStack must not fail on a dimension mismatch by default: %v", err)
	}
	t.Cleanup(func() { joinWorkers(); cleanup() })

	out := logBuf.String()
	if !strings.Contains(out, "MEMINI_EMBED_DIMS") || !strings.Contains(out, "configured=8") ||
		!strings.Contains(out, "returned=4") {
		t.Errorf("boot log does not name the dimension mismatch:\n%s", out)
	}
	if strings.Contains(out, "unreachable") {
		t.Errorf("boot log calls a reachable endpoint unreachable:\n%s", out)
	}

	srv, err := newServer(cfg, svc, st, deps, log, reg)
	if err != nil {
		t.Fatalf("newServer: %v", err)
	}
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz?verbose=1", nil))
	var health struct {
		Deps struct {
			Embedder struct {
				OK        bool   `json:"ok"`
				LastError string `json:"last_error"`
			} `json:"embedder"`
		} `json:"deps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode healthz: %v (%s)", err, rec.Body)
	}
	if health.Deps.Embedder.OK || !strings.Contains(health.Deps.Embedder.LastError, "has 4 dims, configured 8") {
		t.Errorf("verbose healthz embedder block = %+v, want the dimension mismatch", health.Deps.Embedder)
	}
}

func TestStrictEmbedDimsRefusesBootOnMismatch(t *testing.T) {
	embedDimsEnv(t, wrongWidthEmbedServer(t, 4).URL+"/v1")
	t.Setenv("MEMINI_EMBED_DIMS_STRICT", "true")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	log := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	_, _, _, _, _, err = buildServiceStack(context.Background(), cfg, log, prometheus.NewRegistry())
	if err == nil || !strings.Contains(err.Error(), "MEMINI_EMBED_DIMS") {
		t.Fatalf("buildServiceStack error = %v, want a MEMINI_EMBED_DIMS refusal", err)
	}
}

// Strict mode is about the width only: an endpoint that is merely down must
// still not stop the boot.
func TestStrictEmbedDimsToleratesUnreachableEndpoint(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	embedDimsEnv(t, down.URL+"/v1")
	t.Setenv("MEMINI_EMBED_DIMS_STRICT", "true")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))
	_, _, _, joinWorkers, cleanup, err := buildServiceStack(context.Background(), cfg, log, prometheus.NewRegistry())
	if err != nil {
		t.Fatalf("buildServiceStack with an unreachable endpoint: %v", err)
	}
	t.Cleanup(func() { joinWorkers(); cleanup() })
	if !strings.Contains(logBuf.String(), "unreachable") {
		t.Errorf("boot log does not report the unreachable endpoint:\n%s", logBuf.String())
	}
}

type widthStore struct {
	width int
	err   error
}

func (w widthStore) EmbeddingWidth(context.Context) (int, error) { return w.width, w.err }

func TestWarnEmbeddingWidth(t *testing.T) {
	tests := []struct {
		name string
		st   any
		want string
	}{
		{name: "store without the check", st: struct{}{}},
		{name: "matching width", st: widthStore{width: 8}},
		{name: "different width", st: widthStore{width: 1536}, want: "stored=1536"},
		{name: "lookup failure", st: widthStore{err: errors.New("boom")}, want: "could not check"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			warnEmbeddingWidth(context.Background(), tt.st, 8, slog.New(slog.NewTextHandler(&logBuf, nil)))
			out := logBuf.String()
			if tt.want == "" && out != "" {
				t.Errorf("unexpected log: %s", out)
			}
			if tt.want != "" && !strings.Contains(out, tt.want) {
				t.Errorf("log = %q, want it to contain %q", out, tt.want)
			}
		})
	}
}
