package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// makeTempDirUnwritable points os.TempDir() at a directory the test process
// cannot write to, for the duration of the test. Call it LAST in a test: the
// test's own fixtures (t.TempDir and friends) must already exist, because
// every os.CreateTemp("", ...) it makes afterwards resolves into the dead end.
func makeTempDirUnwritable(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("permission-based temp-dir simulation is Unix-only")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	dir := filepath.Join(t.TempDir(), "unwritable-tmp")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	t.Setenv("TMPDIR", dir)
	return dir
}

// wantTempDirError pins the shape of the refusal: it names the dead-end
// directory, the TMPDIR escape hatch, and the SQLITE_ERROR the check exists to
// preempt.
func wantTempDirError(t *testing.T, err error, dir string) {
	t.Helper()
	if err == nil {
		t.Fatal("want an error about the unwritable temp dir, got nil")
	}
	for _, want := range []string{dir, "TMPDIR", "SQLITE_ERROR"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

// TestCheckTempDirWritablePassesOnWritableTempDir is the happy path: a
// writable temp dir passes the probe and leaves nothing behind.
func TestCheckTempDirWritablePassesOnWritableTempDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	if err := checkTempDirWritable(&config.Config{Backend: config.BackendSQLite}); err != nil {
		t.Fatalf("checkTempDirWritable on a writable temp dir: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("the probe left %d file(s) behind in the temp dir", len(entries))
	}
}

// TestCheckTempDirWritableFailsOnUnwritableTempDir pins the failure the check
// exists for: a re-embed on an unwritable temp dir fails deep inside
// sqlite-vec as a generic SQLITE_ERROR; the probe must surface the real cause.
func TestCheckTempDirWritableFailsOnUnwritableTempDir(t *testing.T) {
	dir := makeTempDirUnwritable(t)
	wantTempDirError(t, checkTempDirWritable(&config.Config{Backend: config.BackendSQLite}), dir)
}

// TestCheckTempDirWritableIsNoopForPostgres: only SQLite's driver puts its
// temporary files in os.TempDir(); Postgres must not be gated on it.
func TestCheckTempDirWritableIsNoopForPostgres(t *testing.T) {
	makeTempDirUnwritable(t)
	cfg := &config.Config{Backend: config.BackendPostgres, PostgresDSN: "postgres://unused"}
	if err := checkTempDirWritable(cfg); err != nil {
		t.Fatalf("postgres backend must not depend on the temp dir: %v", err)
	}
}

// TestRunReembedRefusesUnwritableTempDir wires the check into the reembed
// command: with the temp dir dead, "memini reembed --dims-changed --yes"
// refuses before any SQLite transaction — the store keeps its old width and
// no migration marker appears.
func TestRunReembedRefusesUnwritableTempDir(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cmd.db")
	st := seedDimsStore(t, path)
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	t.Setenv("MEMINI_BACKEND", "sqlite")
	t.Setenv("MEMINI_SQLITE_PATH", path)
	t.Setenv("MEMINI_EMBED_DIMS", "16")
	t.Setenv("MEMINI_EMBED_MODEL", "model-b")
	t.Setenv("MEMINI_EMBED_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("MEMINI_REEMBED_ON_DIMS_CHANGE", "true")

	oldNS, oldYes, oldBatch, oldDims := reembedNamespace, reembedYes, reembedBatch, reembedDimsChanged
	t.Cleanup(func() {
		reembedNamespace, reembedYes, reembedBatch, reembedDimsChanged = oldNS, oldYes, oldBatch, oldDims
	})
	reembedNamespace, reembedYes, reembedBatch, reembedDimsChanged = "", true, 0, true

	dir := makeTempDirUnwritable(t)

	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	buf := &bytes.Buffer{}
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	wantTempDirError(t, runReembed(cmd, nil), dir)

	// The refusal precedes every transaction: nothing was rebuilt or marked.
	if got, err := sqlitevec.StoredDims(ctx, path); err != nil || got != dimsSeeded {
		t.Errorf("StoredDims = %d (err %v), want %d — the migration must not have run", got, err, dimsSeeded)
	}
	if m, err := sqlitevec.DimsMigration(ctx, path); err != nil || m != "" {
		t.Errorf("migration marker = %q (err %v), want none", m, err)
	}
}

// TestStartDimsMigrationRefusesUnwritableTempDir wires the check into the
// startup dims migration: buildServiceStack's first step refuses before
// RetargetDims opens a transaction, leaving the store untouched.
func TestStartDimsMigrationRefusesUnwritableTempDir(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "boot.db")
	st := seedDimsStore(t, path)
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	cfg := dimsTestCfg(path)
	cfg.ReembedOnDimsChange = true

	dir := makeTempDirUnwritable(t)

	_, err := startDimsMigration(ctx, cfg, quietLog())
	wantTempDirError(t, err, dir)

	if got, err := sqlitevec.StoredDims(ctx, path); err != nil || got != dimsSeeded {
		t.Errorf("StoredDims = %d (err %v), want %d — the migration must not have run", got, err, dimsSeeded)
	}
	if m, err := sqlitevec.DimsMigration(ctx, path); err != nil || m != "" {
		t.Errorf("migration marker = %q (err %v), want none", m, err)
	}
}

// TestReconcileEmbedModelAutoReembedRefusesUnwritableTempDir wires the check
// into the startup model-change re-embed: with MEMINI_REEMBED_ON_MODEL_CHANGE
// set and a dead temp dir, the refusal precedes the re-embed and the recorded
// model is left pointing at the old (still-majority) model.
func TestReconcileEmbedModelAutoReembedRefusesUnwritableTempDir(t *testing.T) {
	ctx := context.Background()
	st := openModelStore(t)
	if err := st.SetEmbedModel(ctx, "model-a"); err != nil {
		t.Fatalf("seed model: %v", err)
	}
	zero := make([]float32, reembedTestDims)
	ts := time.Now().UTC()
	m := &memory.Memory{
		ID: "x", Namespace: "ns", Tier: memory.TierSemantic, Content: "the sky is blue",
		CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts, Embedding: zero,
	}
	if err := st.Upsert(ctx, m); err != nil {
		t.Fatalf("seed memory: %v", err)
	}
	cfg := &config.Config{
		Backend: config.BackendSQLite, EmbedModel: "model-b",
		EmbedBaseURL: "http://x", ReembedOnModelChange: true,
	}

	dir := makeTempDirUnwritable(t)

	wantTempDirError(t, reconcileEmbedModel(ctx, st, embedtest.New(reembedTestDims), cfg, quietLog()), dir)

	if got, _ := st.EmbedModel(ctx); got != "model-a" {
		t.Errorf("recorded model = %q after the refusal, want model-a — the re-embed must not have run", got)
	}
}
