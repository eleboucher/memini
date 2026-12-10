package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// dimsTestCfg builds the SQLite config the migration helpers operate on. The
// endpoint matters only to guardEmbedDims and buildEmbedder; the tests that
// never reach an HTTP call use a placeholder URL.
func dimsTestCfg(path string, dims int) *config.Config {
	return &config.Config{
		Backend:      config.BackendSQLite,
		SQLitePath:   path,
		EmbedDims:    dims,
		EmbedModel:   "model-b",
		EmbedBaseURL: "http://127.0.0.1:1",
	}
}

func seedDimsStore(t *testing.T, path string, dims int, model string) *sqlitevec.Store {
	t.Helper()
	st, err := sqlitevec.Open(context.Background(), path, dims)
	if err != nil {
		t.Fatalf("open seed store: %v", err)
	}
	now := time.Now().UTC()
	vec := make([]float32, dims)
	vec[0] = 1
	m := &memory.Memory{
		ID: "m1", Namespace: "ns", Tier: memory.TierSemantic, Content: "the sky is blue",
		CreatedAt: now, UpdatedAt: now, LastAccessedAt: now, Embedding: vec,
	}
	if err := st.Upsert(context.Background(), m); err != nil {
		t.Fatalf("seed upsert: %v", err)
	}
	if err := st.SetEmbedModel(context.Background(), model); err != nil {
		t.Fatalf("seed model: %v", err)
	}
	return st
}

// TestPlanEmbedDimsFreshStore: an absent database plans no migration — the
// store opens at the configured width and nothing else is owed.
func TestPlanEmbedDimsFreshStore(t *testing.T) {
	ctx := context.Background()
	cfg := dimsTestCfg(filepath.Join(t.TempDir(), "absent.db"), 16)

	plan, err := planEmbedDims(ctx, cfg)
	if err != nil {
		t.Fatalf("planEmbedDims: %v", err)
	}
	if plan.Migrate || plan.Resume || plan.Stored != 0 || plan.Marker != "" {
		t.Fatalf("fresh store plan = %+v, want empty", plan)
	}
	if err := guardEmbedDims(plan, cfg, false); err != nil {
		t.Fatalf("guardEmbedDims on fresh store: %v", err)
	}
}

// TestPlanEmbedDimsMismatch: a store built at another width plans a migration
// and names both widths.
func TestPlanEmbedDimsMismatch(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mismatch.db")
	st := seedDimsStore(t, path, 8, "model-a")
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	cfg := dimsTestCfg(path, 16)

	plan, err := planEmbedDims(ctx, cfg)
	if err != nil {
		t.Fatalf("planEmbedDims: %v", err)
	}
	if !plan.Migrate || plan.Resume || plan.Stored != 8 || plan.Configured != 16 {
		t.Fatalf("plan = %+v, want Migrate 8->16", plan)
	}
}

// TestPlanEmbedDimsResume: after the schema phase committed but before the
// re-embed finished, the plan is a resume — no rebuild, the marker on show.
func TestPlanEmbedDimsResume(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "resume.db")
	st := seedDimsStore(t, path, 8, "model-a")
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	cfg := dimsTestCfg(path, 16)
	if err := beginDimsMigration(ctx, cfg, 16); err != nil {
		t.Fatalf("beginDimsMigration: %v", err)
	}

	plan, err := planEmbedDims(ctx, cfg)
	if err != nil {
		t.Fatalf("planEmbedDims: %v", err)
	}
	if !plan.Resume || plan.Migrate || plan.Stored != 16 || plan.Marker != "from=8,to=16" {
		t.Fatalf("plan = %+v, want Resume with marker from=8,to=16", plan)
	}
	// Without the opt-in the resume is refused too: the store is half-migrated
	// and serving it would silently degrade recall.
	err = guardEmbedDims(plan, cfg, false)
	if err == nil || !strings.Contains(err.Error(), "in progress") {
		t.Fatalf("guardEmbedDims resume refusal = %v, want in-progress error", err)
	}
}

// TestGuardEmbedDimsRefusesWithoutOptIn pins the loud refusal: both widths,
// both escape hatches, and no mutation of the store.
func TestGuardEmbedDimsRefusesWithoutOptIn(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "refuse.db")
	st := seedDimsStore(t, path, 8, "model-a")
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	cfg := dimsTestCfg(path, 16)

	plan, err := planEmbedDims(ctx, cfg)
	if err != nil {
		t.Fatalf("planEmbedDims: %v", err)
	}
	err = guardEmbedDims(plan, cfg, false)
	if err == nil {
		t.Fatal("guardEmbedDims: want error without opt-in, got nil")
	}
	for _, want := range []string{"8", "16", "MEMINI_REEMBED_ON_DIMS_CHANGE", "memini reembed --dims-changed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
	// The refusal must not have touched the store.
	got, err := sqlitevec.StoredDims(ctx, path)
	if err != nil || got != 8 {
		t.Fatalf("StoredDims after refusal = %d (err %v), want unchanged 8", got, err)
	}
	if m, err := sqlitevec.DimsMigration(ctx, path); err != nil || m != "" {
		t.Fatalf("marker after refusal = %q (err %v), want empty", m, err)
	}
}

// TestGuardEmbedDimsNeedsEndpoint: the schema rebuild is irreversible, so a
// migration without a reachable embeddings endpoint must fail before it, not
// after it.
func TestGuardEmbedDimsNeedsEndpoint(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "noendpoint.db")
	st := seedDimsStore(t, path, 8, "model-a")
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	cfg := dimsTestCfg(path, 16)
	cfg.EmbedBaseURL = ""

	plan, err := planEmbedDims(ctx, cfg)
	if err != nil {
		t.Fatalf("planEmbedDims: %v", err)
	}
	err = guardEmbedDims(plan, cfg, true)
	if err == nil || !strings.Contains(err.Error(), "MEMINI_EMBED_BASE_URL") {
		t.Fatalf("guardEmbedDims without endpoint = %v, want endpoint error", err)
	}
	if got, _ := sqlitevec.StoredDims(ctx, path); got != 8 {
		t.Fatalf("StoredDims = %d, want unchanged 8 (guard must fail before the rebuild)", got)
	}
}

// TestDimsMigrationEndToEnd runs the exact helper sequence buildServiceStack
// uses — plan, guard, begin, open, finish — and verifies every promise of the
// migration: vectors at the new width, contents intact, model recorded, marker
// cleared, and the old width rejected afterwards.
func TestDimsMigrationEndToEnd(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "e2e.db")
	st := seedDimsStore(t, path, 8, "model-a")
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	cfg := dimsTestCfg(path, 16)

	plan, err := planEmbedDims(ctx, cfg)
	if err != nil {
		t.Fatalf("planEmbedDims: %v", err)
	}
	if !plan.Migrate {
		t.Fatalf("plan = %+v, want Migrate", plan)
	}
	if err := guardEmbedDims(plan, cfg, true); err != nil {
		t.Fatalf("guardEmbedDims: %v", err)
	}
	if err := beginDimsMigration(ctx, cfg, cfg.EmbedDims); err != nil {
		t.Fatalf("beginDimsMigration: %v", err)
	}

	st2, err := openStore(ctx, cfg)
	if err != nil {
		t.Fatalf("openStore after migration: %v", err)
	}
	defer func() { _ = st2.Close() }()

	if err := finishDimsMigration(ctx, st2, embedtest.New(16), cfg, plan, quietLog()); err != nil {
		t.Fatalf("finishDimsMigration: %v", err)
	}

	// Marker cleared, model recorded, width moved.
	if m, err := sqlitevec.DimsMigration(ctx, path); err != nil || m != "" {
		t.Fatalf("marker after finish = %q (err %v), want empty", m, err)
	}
	ems, ok := st2.(store.EmbedModelStore)
	if !ok {
		t.Fatal("store does not record its embedding model")
	}
	if model, err := ems.EmbedModel(ctx); err != nil || model != "model-b" {
		t.Fatalf("recorded model = %q (err %v), want model-b", model, err)
	}
	if got, err := sqlitevec.StoredDims(ctx, path); err != nil || got != 16 {
		t.Fatalf("StoredDims = %d (err %v), want 16", got, err)
	}

	// The memory survived with a vector at the new width: a content-matching
	// search finds it.
	m1, err := st2.Get(ctx, "ns", "m1")
	if err != nil {
		t.Fatalf("get m1: %v", err)
	}
	if m1.Content != "the sky is blue" {
		t.Errorf("content = %q, want the sky is blue", m1.Content)
	}
	vec, err := embedtest.New(16).Embed(ctx, []string{"the sky is blue"})
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	hits, err := st2.VectorSearch(ctx, "ns", vec[0], store.Filter{}, 5)
	if err != nil {
		t.Fatalf("vector search: %v", err)
	}
	if len(hits) == 0 || hits[0].Memory.ID != "m1" {
		t.Errorf("memory not re-embedded at new width: %+v", hits)
	}

	// The migrated store opens through the ordinary guarded path too: the
	// recorded model matches, the width matches.
	if _, err := buildStore(ctx, cfg); err != nil {
		t.Fatalf("buildStore after migration: %v", err)
	}
}

// TestDimsMigrationResumeAfterInterruptedRun simulates a crash between the
// schema rebuild and the re-embed: the next startup sees the marker, resumes,
// and ends in the same consistent state.
func TestDimsMigrationResumeAfterInterruptedRun(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "interrupted.db")
	st := seedDimsStore(t, path, 8, "model-a")
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	cfg := dimsTestCfg(path, 16)

	// Schema phase only — the "crash".
	plan, err := planEmbedDims(ctx, cfg)
	if err != nil {
		t.Fatalf("planEmbedDims: %v", err)
	}
	if err := guardEmbedDims(plan, cfg, true); err != nil {
		t.Fatalf("guardEmbedDims: %v", err)
	}
	if err := beginDimsMigration(ctx, cfg, cfg.EmbedDims); err != nil {
		t.Fatalf("beginDimsMigration: %v", err)
	}

	// The next startup: the plan is a resume, and finishing it heals the store.
	plan, err = planEmbedDims(ctx, cfg)
	if err != nil {
		t.Fatalf("planEmbedDims on resume: %v", err)
	}
	if !plan.Resume || plan.Migrate {
		t.Fatalf("resume plan = %+v, want Resume only", plan)
	}
	st2, err := openStore(ctx, cfg)
	if err != nil {
		t.Fatalf("openStore on resume: %v", err)
	}
	defer func() { _ = st2.Close() }()
	if err := finishDimsMigration(ctx, st2, embedtest.New(16), cfg, plan, quietLog()); err != nil {
		t.Fatalf("finishDimsMigration on resume: %v", err)
	}
	if m, err := sqlitevec.DimsMigration(ctx, path); err != nil || m != "" {
		t.Fatalf("marker after resume finish = %q (err %v), want empty", m, err)
	}
}

// TestRunReembedDimsFlagBehavior drives the reembed command itself: the
// refusal without the opt-in, the dry-run migration report, and the
// store-wide-only rule for migrations.
func TestRunReembedDimsFlagBehavior(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cmd.db")
	st := seedDimsStore(t, path, 8, "model-a")
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	t.Setenv("MEMINI_BACKEND", "sqlite")
	t.Setenv("MEMINI_SQLITE_PATH", path)
	t.Setenv("MEMINI_EMBED_DIMS", "16")
	t.Setenv("MEMINI_EMBED_MODEL", "model-b")
	t.Setenv("MEMINI_EMBED_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("MEMINI_REEMBED_ON_DIMS_CHANGE", "")
	if err := os.Unsetenv("MEMINI_REEMBED_ON_DIMS_CHANGE"); err != nil {
		t.Fatalf("unset env: %v", err)
	}

	newCmd := func() (*cobra.Command, *bytes.Buffer) {
		cmd := &cobra.Command{}
		cmd.SetContext(ctx)
		buf := &bytes.Buffer{}
		cmd.SetOut(buf)
		cmd.SetErr(buf)
		return cmd, buf
	}
	resetFlags := func(ns string, yes, dimsChanged bool) {
		reembedNamespace = ns
		reembedYes = yes
		reembedDimsChanged = dimsChanged
	}
	t.Cleanup(func() { resetFlags("", false, false) })

	// No opt-in: the command refuses and names both escape hatches.
	resetFlags("", false, false)
	cmd, _ := newCmd()
	err := runReembed(cmd, nil)
	if err == nil {
		t.Fatal("runReembed without opt-in: want error, got nil")
	}
	for _, want := range []string{"MEMINI_REEMBED_ON_DIMS_CHANGE", "memini reembed --dims-changed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}

	// The env var is an equivalent opt-in: the dry-run reports the migration
	// and changes nothing.
	t.Setenv("MEMINI_REEMBED_ON_DIMS_CHANGE", "true")
	resetFlags("", false, false)
	cmd, buf := newCmd()
	if err := runReembed(cmd, nil); err != nil {
		t.Fatalf("runReembed dry-run with env opt-in: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "embedding dims: 8 -> 16") || !strings.Contains(out, "dry-run") {
		t.Errorf("dry-run output missing migration report: %q", out)
	}
	if got, _ := sqlitevec.StoredDims(ctx, path); got != 8 {
		t.Errorf("dry-run changed the store: StoredDims = %d, want 8", got)
	}

	// --dims-changed authorizes without the env var.
	t.Setenv("MEMINI_REEMBED_ON_DIMS_CHANGE", "")
	if err := os.Unsetenv("MEMINI_REEMBED_ON_DIMS_CHANGE"); err != nil {
		t.Fatalf("unset env: %v", err)
	}
	resetFlags("", false, true)
	cmd, buf = newCmd()
	if err := runReembed(cmd, nil); err != nil {
		t.Fatalf("runReembed dry-run with --dims-changed: %v", err)
	}
	if !strings.Contains(buf.String(), "embedding dims: 8 -> 16") {
		t.Errorf("dry-run output missing migration report: %q", buf.String())
	}

	// A namespace-scoped migration is refused: the index is store-wide.
	t.Setenv("MEMINI_REEMBED_ON_DIMS_CHANGE", "true")
	resetFlags("ns", true, false)
	cmd, _ = newCmd()
	err = runReembed(cmd, nil)
	if err == nil || !strings.Contains(err.Error(), "--namespace") {
		t.Fatalf("namespaced dims migration = %v, want --namespace refusal", err)
	}
}

// dimsFakeEmbedServer serves an OpenAI-compatible /v1/embeddings endpoint backed
// by the deterministic embedtest embedder at the given width. It mirrors the
// request/response handling of the integration suite's fakeEmbedServer
// (integration_test.go) but is self-contained and build-tag-free, so the
// command-level migration test below runs under plain `go test`.
func dimsFakeEmbedServer(t *testing.T, dims int) *httptest.Server {
	t.Helper()
	fake := embedtest.New(dims)
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input json.RawMessage `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// input is either a JSON string or an array of strings.
		var texts []string
		if err := json.Unmarshal(req.Input, &texts); err != nil {
			var single string
			if err := json.Unmarshal(req.Input, &single); err != nil {
				http.Error(w, "input must be string or []string", http.StatusBadRequest)
				return
			}
			texts = []string{single}
		}
		vecs, err := fake.Embed(r.Context(), texts)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		type datum struct {
			Object    string    `json:"object"`
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		resp := struct {
			Object string  `json:"object"`
			Model  string  `json:"model"`
			Data   []datum `json:"data"`
			Usage  struct {
				PromptTokens int `json:"prompt_tokens"`
				TotalTokens  int `json:"total_tokens"`
			} `json:"usage"`
		}{Object: "list", Model: "fake"}
		for i, v := range vecs {
			resp.Data = append(resp.Data, datum{Object: "embedding", Index: i, Embedding: v})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestRunReembedDimsApply drives runReembed's FULL apply sequence: a store
// seeded at 8 dims with one memory and a recorded model, MEMINI_EMBED_DIMS=16,
// and --yes --dims-changed against a fake embeddings endpoint. It pins every
// promise of the command path — the migration marker is cleared, the recorded
// model becomes the configured one, the width moves, and the seeded memory
// survives intact and findable by vector search at the new width — so the test
// fails if the marker-clear or model-record wiring regresses.
func TestRunReembedDimsApply(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "apply.db")
	st := seedDimsStore(t, path, 8, "model-a")
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	embed := dimsFakeEmbedServer(t, 16)
	t.Setenv("MEMINI_BACKEND", "sqlite")
	t.Setenv("MEMINI_SQLITE_PATH", path)
	t.Setenv("MEMINI_EMBED_DIMS", "16")
	t.Setenv("MEMINI_EMBED_MODEL", "model-b")
	t.Setenv("MEMINI_EMBED_BASE_URL", embed.URL+"/v1")
	t.Setenv("MEMINI_LOG_LEVEL", "error")
	t.Setenv("MEMINI_REEMBED_ON_DIMS_CHANGE", "")
	if err := os.Unsetenv("MEMINI_REEMBED_ON_DIMS_CHANGE"); err != nil {
		t.Fatalf("unset env: %v", err)
	}

	// The command reads its package-level flag vars directly: reset all of them
	// (not just the two this test cares about) and restore every one of them
	// afterwards, so no run leaks into the next test.
	oldNS, oldYes, oldBatch, oldDims := reembedNamespace, reembedYes, reembedBatch, reembedDimsChanged
	t.Cleanup(func() {
		reembedNamespace, reembedYes, reembedBatch, reembedDimsChanged = oldNS, oldYes, oldBatch, oldDims
	})
	reembedNamespace = ""
	reembedYes = true
	reembedBatch = 0
	reembedDimsChanged = true

	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	buf := &bytes.Buffer{}
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	if err := runReembed(cmd, nil); err != nil {
		t.Fatalf("runReembed --yes --dims-changed: %v\noutput:\n%s", err, buf.String())
	}

	// Marker cleared: the migration is recorded as complete.
	if m, err := sqlitevec.DimsMigration(ctx, path); err != nil || m != "" {
		t.Fatalf("marker after apply = %q (err %v), want empty", m, err)
	}

	st2, err := sqlitevec.Open(ctx, path, 16)
	if err != nil {
		t.Fatalf("reopen migrated store: %v", err)
	}
	defer func() { _ = st2.Close() }()

	// The configured model is recorded.
	if model, err := st2.EmbedModel(ctx); err != nil || model != "model-b" {
		t.Fatalf("recorded model = %q (err %v), want model-b", model, err)
	}
	// The width moved.
	if got, err := sqlitevec.StoredDims(ctx, path); err != nil || got != 16 {
		t.Fatalf("StoredDims = %d (err %v), want 16", got, err)
	}

	// The seeded memory survived, and its new-width vector is findable.
	m1, err := st2.Get(ctx, "ns", "m1")
	if err != nil {
		t.Fatalf("get m1: %v", err)
	}
	if m1.Content != "the sky is blue" {
		t.Errorf("content = %q, want the sky is blue", m1.Content)
	}
	vec, err := embedtest.New(16).Embed(ctx, []string{"the sky is blue"})
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	hits, err := st2.VectorSearch(ctx, "ns", vec[0], store.Filter{}, 5)
	if err != nil {
		t.Fatalf("vector search: %v", err)
	}
	if len(hits) == 0 || hits[0].Memory.ID != "m1" {
		t.Errorf("memory not re-embedded at new width: %+v", hits)
	}
}
