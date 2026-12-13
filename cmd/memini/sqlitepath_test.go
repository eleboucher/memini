package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/config"
)

// captureStderr returns what fn writes to the process's stderr, where the
// loggers built by logging.New write.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	defer func() { os.Stderr = orig }()
	fn()
	_ = w.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// openDefaultStore loads the config in dir with MEMINI_SQLITE_PATH unset and
// opens (then closes) the store, returning the config and what was logged.
func openDefaultStore(t *testing.T, dir string) (*config.Config, string) {
	t.Helper()
	t.Chdir(dir)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	logged := captureStderr(t, func() {
		st, err := openStore(context.Background(), cfg)
		if err != nil {
			t.Fatalf("openStore: %v", err)
		}
		_ = st.Close()
	})
	return cfg, logged
}

func TestOpenStoreCreatesTheDataDirectoryWhenNoStoreExistsInTheWorkingDirectory(t *testing.T) {
	t.Setenv("MEMINI_SQLITE_PATH", "")
	xdg := filepath.Join(t.TempDir(), "not-yet-created")
	t.Setenv("XDG_DATA_HOME", xdg)
	cwd := t.TempDir()

	_, logged := openDefaultStore(t, cwd)

	if _, err := os.Stat(filepath.Join(xdg, "memini", "memini.db")); err != nil {
		t.Errorf("store not created in the data directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "memini.db")); err == nil {
		t.Error("a memini.db was created in the working directory")
	}
	if strings.Contains(logged, "working directory") {
		t.Errorf("unexpected notice: %s", logged)
	}
}

func TestOpenStoreKeepsUsingTheWorkingDirectoryStoreAndSaysSo(t *testing.T) {
	t.Setenv("MEMINI_SQLITE_PATH", "")
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	cwd := t.TempDir()

	// What an existing user has: a store the old default created in the cwd.
	t.Setenv("MEMINI_SQLITE_PATH", "memini.db")
	_, _ = openDefaultStore(t, cwd)
	t.Setenv("MEMINI_SQLITE_PATH", "")

	cfg, logged := openDefaultStore(t, cwd)

	if cfg.SQLitePath != "memini.db" {
		t.Errorf("SQLitePath = %q, want the working directory's memini.db", cfg.SQLitePath)
	}
	if entries, _ := os.ReadDir(xdg); len(entries) != 0 {
		t.Errorf("the data directory was written to: %v", entries)
	}
	want := filepath.Join(xdg, "memini", "memini.db")
	if strings.Count(logged, "using memini.db in the working directory") != 1 ||
		!strings.Contains(logged, "MEMINI_SQLITE_PATH") || !strings.Contains(logged, want) {
		t.Errorf("want one notice naming MEMINI_SQLITE_PATH and %s, got: %s", want, logged)
	}
}

func TestOpenStoreWithThePathSetLogsNoNoticeAndCreatesNoDirectory(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	cwd := t.TempDir()
	t.Setenv("MEMINI_SQLITE_PATH", filepath.Join(cwd, "memini.db"))

	_, logged := openDefaultStore(t, cwd)
	// Second open: the file now exists in the cwd, and the setting still wins.
	cfg, logged2 := openDefaultStore(t, cwd)

	if cfg.SQLitePathSrc != config.SQLitePathFromEnv {
		t.Errorf("source = %s, want env", cfg.SQLitePathSrc)
	}
	if strings.Contains(logged+logged2, "working directory") {
		t.Errorf("unexpected notice: %s%s", logged, logged2)
	}
	if entries, _ := os.ReadDir(xdg); len(entries) != 0 {
		t.Errorf("the data directory was written to: %v", entries)
	}
}
