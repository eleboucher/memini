package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/eleboucher/memini/internal/config"
)

// TestMCPOutputSettingsReachTheHTTPServer drives the real newServer wiring:
// with the MCP output settings unset /mcp behaves as it always has, and each
// setting takes effect when set.
func TestMCPOutputSettingsReachTheHTTPServer(t *testing.T) {
	list := func(t *testing.T, env map[string]string) (memories int, note, text string) {
		t.Helper()
		t.Setenv("MEMINI_BACKEND", "sqlite")
		t.Setenv("MEMINI_SQLITE_PATH", filepath.Join(t.TempDir(), "memini.db"))
		t.Setenv("MEMINI_EMBED_DIMS", "8")
		t.Setenv("MEMINI_UI_ENABLED", "false")
		t.Setenv("MEMINI_DEFAULT_NAMESPACE", "it-mcp-output")
		t.Setenv("MEMINI_API_KEY", "")
		for _, k := range []string{
			"MEMINI_MCP_MAX_TOKENS", "MEMINI_MCP_LIST_MAX_LIMIT", "MEMINI_MCP_HISTORY_MAX", "MEMINI_MCP_COMPACT_TEXT",
		} {
			t.Setenv(k, "")
		}
		for k, v := range env {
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
		ts := httptest.NewServer(srv.Router())
		t.Cleanup(ts.Close)

		ctx := context.Background()
		cs, err := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx,
			&mcpsdk.StreamableClientTransport{Endpoint: ts.URL + "/mcp", DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatalf("mcp connect: %v", err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		for _, content := range []string{
			"the billing service retries a failed charge three times before giving up",
			"the search index is rebuilt every night at two in the morning by a cron job",
			"the staging database is restored from the production snapshot each Monday",
		} {
			res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
				Name: "memory_remember", Arguments: map[string]any{"content": content, "tier": "semantic"},
			})
			if err != nil || res.IsError {
				t.Fatalf("remember: err=%v result=%+v", err, res)
			}
		}
		res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{Name: "memory_list", Arguments: map[string]any{"limit": 50}})
		if err != nil || res.IsError {
			t.Fatalf("list: err=%v result=%+v", err, res)
		}
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out struct {
			Memories []json.RawMessage `json:"memories"`
			Note     string            `json:"note"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		for _, c := range res.Content {
			if tc, ok := c.(*mcpsdk.TextContent); ok {
				text += tc.Text
			}
		}
		return len(out.Memories), out.Note, text
	}

	t.Run("unset", func(t *testing.T) {
		n, note, text := list(t, nil)
		if n != 3 || note != "" || !json.Valid([]byte(text)) {
			t.Errorf("unset: %d memories, note %q, JSON text=%v; want 3, no note, JSON text",
				n, note, json.Valid([]byte(text)))
		}
	})
	t.Run("list cap", func(t *testing.T) {
		if n, note, _ := list(t, map[string]string{"MEMINI_MCP_LIST_MAX_LIMIT": "2"}); n != 2 || note == "" {
			t.Errorf("MEMINI_MCP_LIST_MAX_LIMIT=2: %d memories, note %q", n, note)
		}
	})
	t.Run("token budget", func(t *testing.T) {
		if n, _, _ := list(t, map[string]string{"MEMINI_MCP_MAX_TOKENS": "1"}); n != 1 {
			t.Errorf("MEMINI_MCP_MAX_TOKENS=1: %d memories, want 1", n)
		}
	})
	t.Run("compact text", func(t *testing.T) {
		n, _, text := list(t, map[string]string{"MEMINI_MCP_COMPACT_TEXT": "true"})
		if n != 3 || json.Valid([]byte(text)) || !strings.HasPrefix(text, "3 memories") {
			t.Errorf("MEMINI_MCP_COMPACT_TEXT=true: %d memories, text %q", n, text)
		}
	})
}
