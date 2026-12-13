package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service/recalltest"
	"github.com/eleboucher/memini/internal/store"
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

// TestDefaultMCPBudget drives /mcp with MEMINI_MCP_MAX_TOKENS unset, so the
// shipped default applies, and checks the default against what it was chosen
// for: recall, briefing and list on the fixed recall corpus come back exactly
// as with no budget, a default-sized recall of ten turns captured at the
// client's default length caps is not cut at the default limits, and a 30-item list of them is.
func TestDefaultMCPBudget(t *testing.T) {
	type served struct {
		ids     []string
		omitted int
	}
	connect := func(t *testing.T, budget string) (*mcpsdk.ClientSession, store.Store) {
		t.Helper()
		t.Setenv("MEMINI_BACKEND", "sqlite")
		t.Setenv("MEMINI_SQLITE_PATH", filepath.Join(t.TempDir(), "memini.db"))
		t.Setenv("MEMINI_EMBED_DIMS", strconv.Itoa(recalltest.Dims))
		t.Setenv("MEMINI_UI_ENABLED", "false")
		t.Setenv("MEMINI_DEFAULT_NAMESPACE", "proj/app")
		t.Setenv("MEMINI_API_KEY", "")
		t.Setenv("MEMINI_MCP_MAX_TOKENS", "")
		if budget == "" {
			_ = os.Unsetenv("MEMINI_MCP_MAX_TOKENS")
		} else {
			t.Setenv("MEMINI_MCP_MAX_TOKENS", budget)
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
		cs, err := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test", Version: "0"}, nil).Connect(context.Background(),
			&mcpsdk.StreamableClientTransport{Endpoint: ts.URL + "/mcp", DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatalf("mcp connect: %v", err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		return cs, st
	}
	call := func(t *testing.T, cs *mcpsdk.ClientSession, tool string, args map[string]any) served {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: tool, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: err=%v result=%+v", tool, err, res)
		}
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		type item struct {
			ID string `json:"id"`
		}
		var out struct {
			Results    []item `json:"results"`
			Memories   []item `json:"memories"`
			Pinned     []item `json:"pinned"`
			Facts      []item `json:"facts"`
			Procedures []item `json:"procedures"`
			Recent     []item `json:"recent"`
			Omitted    int    `json:"omitted"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode %s: %v", tool, err)
		}
		s := served{omitted: out.Omitted}
		for _, sec := range [][]item{out.Results, out.Memories, out.Pinned, out.Facts, out.Procedures, out.Recent} {
			for _, it := range sec {
				s.ids = append(s.ids, it.ID)
			}
		}
		return s
	}
	fixedCalls := func(t *testing.T, budget string) map[string]served {
		t.Helper()
		cs, st := connect(t, budget)
		recalltest.SeedFixed(t, st)
		out := map[string]served{
			"briefing": call(t, cs, "memory_briefing", map[string]any{}),
			"list":     call(t, cs, "memory_list", map[string]any{}),
		}
		for _, q := range recalltest.FixedQueries {
			out["recall "+q.Name] = call(t, cs, "memory_recall", map[string]any{"query": q.In.Query})
		}
		return out
	}

	t.Run("fixed corpus is untouched", func(t *testing.T) {
		got, want := fixedCalls(t, ""), fixedCalls(t, "0")
		if len(want["list"].ids) == 0 || len(want["recall deploy"].ids) == 0 {
			t.Fatalf("the fixed corpus served nothing: %v", want)
		}
		// A budget only drops items, so compare which items were served: the
		// order of later recalls can differ between the two servers, because
		// each recall reinforces its results in the background.
		for name, w := range want {
			g := got[name]
			gs, ws := slices.Sorted(slices.Values(g.ids)), slices.Sorted(slices.Values(w.ids))
			if g.omitted != 0 || !slices.Equal(gs, ws) {
				t.Errorf("%s: default budget served %v (omitted %d), no budget served %v", name, g.ids, g.omitted, w.ids)
			}
		}
	})

	// capture is a turn at the client's default caps: 1000 user characters and
	// 3000 assistant characters of six-character words, about 900 tokens.
	capture := func(i int) string {
		words := func(n int) string { return strings.Repeat(fmt.Sprintf("dep%02d ", i), n) }
		return "user: deploy " + words(1000/6) + "\n\nassistant: deploy " + words(3000/6)
	}
	t.Run("captured turns", func(t *testing.T) {
		cs, st := connect(t, "")
		for i := range 30 {
			at := recalltest.Now.Add(time.Duration(i) * time.Minute)
			if err := st.Upsert(context.Background(), &memory.Memory{
				ID: fmt.Sprintf("turn-%02d", i), Namespace: "proj/app", Tier: memory.TierEpisodic,
				Content: capture(i), Importance: 0.5, CreatedAt: at, UpdatedAt: at, LastAccessedAt: at,
			}); err != nil {
				t.Fatalf("upsert: %v", err)
			}
		}
		if got := call(t, cs, "memory_recall", map[string]any{"query": "deploy", "include_fresh_turns": true}); len(got.ids) != 10 || got.omitted != 0 {
			t.Errorf("recall at the default limit: %d results, omitted %d; want 10, none omitted", len(got.ids), got.omitted)
		}
		if got := call(t, cs, "memory_list", map[string]any{}); len(got.ids) != 20 || got.omitted != 0 {
			t.Errorf("list at the default limit: %d memories, omitted %d; want 20, none omitted", len(got.ids), got.omitted)
		}
		if got := call(t, cs, "memory_list", map[string]any{"limit": 30}); len(got.ids) == 30 || got.omitted == 0 {
			t.Errorf("list of 30 captured turns: %d memories, omitted %d; want it cut", len(got.ids), got.omitted)
		}
	})
}
