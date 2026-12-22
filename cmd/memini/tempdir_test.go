package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// unwritableTempDir points TMPDIR at a read-only dir; call it after fixtures.
func unwritableTempDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("permission-based temp-dir simulation is Unix-only")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	dir := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", dir)
	return dir
}

func wantTempDirErr(t *testing.T, err error, dir string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), "TMPDIR") {
		t.Fatalf("err = %v, want an error naming %s and TMPDIR", err, dir)
	}
}

func wantDimsUntouched(t *testing.T, path string) {
	t.Helper()
	ctx := context.Background()
	if got, err := sqlitevec.StoredDims(ctx, path); err != nil || got != dimsSeeded {
		t.Errorf("StoredDims = %d (err %v), want %d", got, err, dimsSeeded)
	}
	if m, err := sqlitevec.DimsMigration(ctx, path); err != nil || m != "" {
		t.Errorf("migration marker = %q (err %v), want none", m, err)
	}
}

func TestCheckTempDirWritable(t *testing.T) {
	sqlite := &config.Config{Backend: config.BackendSQLite}

	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	if err := checkTempDirWritable(sqlite); err != nil {
		t.Fatalf("writable temp dir: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("probe left %d file(s) behind", len(entries))
	}

	ro := unwritableTempDir(t)
	wantTempDirErr(t, checkTempDirWritable(sqlite), ro)
	if err := checkTempDirWritable(&config.Config{Backend: config.BackendPostgres}); err != nil {
		t.Errorf("postgres must not depend on the temp dir: %v", err)
	}
}

func TestRunReembedRefusesUnwritableTempDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cmd.db")
	if err := seedDimsStore(t, path).Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MEMINI_BACKEND", "sqlite")
	t.Setenv("MEMINI_SQLITE_PATH", path)
	t.Setenv("MEMINI_EMBED_DIMS", "16")
	t.Setenv("MEMINI_EMBED_MODEL", "model-b")
	t.Setenv("MEMINI_EMBED_BASE_URL", "http://127.0.0.1:1")

	oldNS, oldYes, oldBatch, oldDims := reembedNamespace, reembedYes, reembedBatch, reembedDimsChanged
	t.Cleanup(func() {
		reembedNamespace, reembedYes, reembedBatch, reembedDimsChanged = oldNS, oldYes, oldBatch, oldDims
	})
	reembedNamespace, reembedYes, reembedBatch, reembedDimsChanged = "", true, 0, true

	dir := unwritableTempDir(t)
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	wantTempDirErr(t, runReembed(cmd, nil), dir)
	wantDimsUntouched(t, path)

	// A dry run writes nothing, so it still reports its plan.
	reembedYes = false
	if err := runReembed(cmd, nil); err != nil {
		t.Errorf("dry run: %v", err)
	}
	wantDimsUntouched(t, path)
}

func TestStartDimsMigrationRefusesUnwritableTempDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boot.db")
	if err := seedDimsStore(t, path).Close(); err != nil {
		t.Fatal(err)
	}
	cfg := dimsTestCfg(path)
	cfg.ReembedOnDimsChange = true

	dir := unwritableTempDir(t)
	_, err := startDimsMigration(context.Background(), cfg, quietLog())
	wantTempDirErr(t, err, dir)
	wantDimsUntouched(t, path)
}

func TestReconcileEmbedModelRefusesUnwritableTempDir(t *testing.T) {
	ctx := context.Background()
	st := openModelStore(t)
	if err := st.SetEmbedModel(ctx, "model-a"); err != nil {
		t.Fatal(err)
	}
	writeMem(t, st, "x", "the sky is blue", tagged(1, reembedTestDims))
	cfg := &config.Config{Backend: config.BackendSQLite, EmbedModel: "model-b",
		EmbedBaseURL: "http://x", ReembedOnModelChange: true}

	dir := unwritableTempDir(t)
	e := &tagEmbedder{tag: 2, dims: reembedTestDims}
	wantTempDirErr(t, reconcileEmbedModel(ctx, st, e, cfg, quietLog()), dir)
	if len(e.texts) != 0 {
		t.Errorf("embedded %d texts before refusing", len(e.texts))
	}
	if got, _ := st.EmbedModel(ctx); got != "model-a" {
		t.Errorf("recorded model = %q, want model-a", got)
	}
}

func TestReconcileKeptVectorsRefusesUnwritableTempDir(t *testing.T) {
	ctx := context.Background()
	st := keepStore(t, filepath.Join(t.TempDir(), "keep.db"), 4)
	defer func() { _ = st.Close() }()
	if err := st.SetEmbedModel(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	writeMem(t, st, "x", "the sky is blue", tagged(1, 4))
	cfg := keepCfg("b", 4)
	cfg.Backend = config.BackendSQLite

	dir := unwritableTempDir(t)
	e := &tagEmbedder{tag: 2, dims: 4}
	wantTempDirErr(t, reconcileEmbedModel(ctx, st, e, cfg, quietLog()), dir)
	if len(e.texts) != 0 {
		t.Errorf("embedded %d texts before refusing", len(e.texts))
	}
	if v := vecOf(t, st, "x"); v[0] != 1 {
		t.Errorf("vector = %v, want the original a vector", v)
	}
}
