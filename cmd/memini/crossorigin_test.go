package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/eleboucher/memini/internal/config"
)

// TestCrossOriginProtectionOnV1 drives the real newServer wiring: with no
// credential configured a browser on another origin must not be able to write
// to /v1, while non-browser clients, the same-origin UI and credentialed
// requests keep working.
func TestCrossOriginProtectionOnV1(t *testing.T) {
	const body = `{"content":"cross-origin probe","tier":"semantic"}`
	tests := []struct {
		name    string
		env     map[string]string
		method  string
		host    string
		headers map[string]string
		want    int
	}{
		{
			name:    "cross-site browser write is refused",
			headers: map[string]string{"Sec-Fetch-Site": "cross-site", "Content-Type": "text/plain"},
			want:    http.StatusForbidden,
		},
		{
			name:    "origin mismatch without fetch metadata is refused",
			headers: map[string]string{"Origin": "https://evil.example"},
			want:    http.StatusForbidden,
		},
		{
			name: "plain client with no origin and no content type",
			want: http.StatusCreated,
		},
		{
			name:    "cross-site read",
			method:  http.MethodGet,
			headers: map[string]string{"Sec-Fetch-Site": "cross-site"},
			want:    http.StatusOK,
		},
		{
			name:    "same-origin ui",
			headers: map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://memini.lan:8080"},
			host:    "memini.lan:8080",
			want:    http.StatusCreated,
		},
		{
			name:    "ui on its own address, fetch metadata",
			env:     map[string]string{"MEMINI_UI_ADDR": ":8081"},
			headers: map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://memini.lan:8081"},
			host:    "memini.lan:8081",
			want:    http.StatusCreated,
		},
		{
			name:    "ui on its own address, origin only",
			env:     map[string]string{"MEMINI_UI_ADDR": ":8081"},
			headers: map[string]string{"Origin": "http://memini.lan:8081"},
			host:    "memini.lan:8081",
			want:    http.StatusCreated,
		},
		{
			name:    "trusted origin",
			env:     map[string]string{"MEMINI_TRUSTED_ORIGINS": "https://other.example, https://ui.example"},
			headers: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://ui.example"},
			want:    http.StatusCreated,
		},
		{
			name:    "switched off",
			env:     map[string]string{"MEMINI_CROSS_ORIGIN_PROTECTION": "false"},
			headers: map[string]string{"Sec-Fetch-Site": "cross-site"},
			want:    http.StatusCreated,
		},
		{
			name:    "credentialed request is not a forgery",
			env:     map[string]string{"MEMINI_API_KEY": "secret"},
			headers: map[string]string{"Sec-Fetch-Site": "cross-site", "Authorization": "Bearer secret"},
			want:    http.StatusCreated,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MEMINI_BACKEND", "sqlite")
			t.Setenv("MEMINI_SQLITE_PATH", filepath.Join(t.TempDir(), "memini.db"))
			t.Setenv("MEMINI_EMBED_DIMS", "8")
			t.Setenv("MEMINI_UI_ENABLED", "false")
			t.Setenv("MEMINI_DEFAULT_NAMESPACE", "it-cross-origin")
			t.Setenv("MEMINI_API_KEY", "")
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatalf("config.Load: %v", err)
			}
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			reg := prometheus.NewRegistry()
			svc, st, deps, joinWorkers, cleanup, err := buildServiceStack(context.Background(), cfg, log, reg)
			if err != nil {
				t.Fatalf("buildServiceStack: %v", err)
			}
			t.Cleanup(func() { joinWorkers(); cleanup() })
			srv, err := newServer(cfg, svc, st, deps, log, reg)
			if err != nil {
				t.Fatalf("newServer: %v", err)
			}

			method := tt.method
			if method == "" {
				method = http.MethodPost
			}
			var reqBody io.Reader
			if method == http.MethodPost {
				reqBody = strings.NewReader(body)
			}
			req := httptest.NewRequest(method, "/v1/memories", reqBody)
			if tt.host != "" {
				req.Host = tt.host
			}
			for k, v := range tt.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			srv.Router().ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tt.want, rec.Body)
			}
		})
	}
}
