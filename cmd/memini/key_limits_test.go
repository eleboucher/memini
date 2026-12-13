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

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/eleboucher/memini/internal/config"
)

// TestKeyLimitsAreSharedBetweenRESTAndMCP boots the real server with a
// one-request-per-minute limit and checks that a REST recall spends the quota
// an MCP recall then runs into.
func TestKeyLimitsAreSharedBetweenRESTAndMCP(t *testing.T) {
	t.Setenv("MEMINI_BACKEND", "sqlite")
	t.Setenv("MEMINI_SQLITE_PATH", filepath.Join(t.TempDir(), "memini.db"))
	t.Setenv("MEMINI_EMBED_DIMS", "8")
	t.Setenv("MEMINI_UI_ENABLED", "false")
	t.Setenv("MEMINI_DEFAULT_NAMESPACE", "it-key-limits")
	t.Setenv("MEMINI_API_KEY", "")
	t.Setenv("MEMINI_KEY_RATE_PER_MINUTE", "1")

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
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	search := func() *http.Response {
		resp, err := http.Post(ts.URL+"/v1/search", "application/json", strings.NewReader(`{"query":"x"}`))
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		_ = resp.Body.Close()
		return resp
	}
	if resp := search(); resp.StatusCode != http.StatusOK {
		t.Fatalf("first search: want 200, got %d", resp.StatusCode)
	}
	if resp := search(); resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("second search: want 429 with Retry-After, got %d", resp.StatusCode)
	}

	cs, err := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "t", Version: "0"}, nil).Connect(context.Background(),
		&mcpsdk.StreamableClientTransport{Endpoint: ts.URL + "/mcp", DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatalf("mcp connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	res, err := cs.CallTool(context.Background(), &mcpsdk.CallToolParams{
		Name: "memory_recall", Arguments: map[string]any{"query": "x"},
	})
	if err != nil {
		t.Fatalf("memory_recall: want a tool result, got a protocol error: %v", err)
	}
	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(*mcpsdk.TextContent); ok {
			text += tc.Text
		}
	}
	if !res.IsError || !strings.Contains(text, "rate limited") {
		t.Fatalf("memory_recall after REST spent the quota: want a rate-limit error result, got %q", text)
	}
}
