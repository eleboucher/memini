package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/eleboucher/memini/internal/config"
)

// loadIn loads the config with the working directory set to dir.
func loadIn(t *testing.T, dir string) *config.Config {
	t.Helper()
	t.Chdir(dir)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

func TestSQLitePathSetIsUsedAsWritten(t *testing.T) {
	cwd := t.TempDir()
	// A memini.db in the working directory must not win over the setting.
	if err := os.WriteFile(filepath.Join(cwd, "memini.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	for _, v := range []string{"/srv/data/m.db", "relative/m.db", "memini.db"} {
		t.Setenv("MEMINI_SQLITE_PATH", v)
		cfg := loadIn(t, cwd)
		if cfg.SQLitePath != v || cfg.SQLitePathSrc != config.SQLitePathFromEnv {
			t.Errorf("MEMINI_SQLITE_PATH=%q: got %q (%s)", v, cfg.SQLitePath, cfg.SQLitePathSrc)
		}
	}
}

func TestSQLitePathUnsetKeepsExistingFileInWorkingDirectory(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "memini.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	// Unset and set-but-empty behaved the same before; both must still.
	for _, unset := range []bool{true, false} {
		t.Setenv("MEMINI_SQLITE_PATH", "")
		if unset {
			os.Unsetenv("MEMINI_SQLITE_PATH") //nolint:errcheck
		}
		cfg := loadIn(t, cwd)
		// The literal relative path the old default produced, not an absolute one.
		if cfg.SQLitePath != "memini.db" || cfg.SQLitePathSrc != config.SQLitePathFromCwd {
			t.Errorf("unset=%v: got %q (%s)", unset, cfg.SQLitePath, cfg.SQLitePathSrc)
		}
	}
	if entries, _ := os.ReadDir(xdg); len(entries) != 0 {
		t.Errorf("Load created %v in the data directory", entries)
	}
}

func TestSQLitePathUnsetWithoutExistingFileUsesDataDirectory(t *testing.T) {
	t.Setenv("MEMINI_SQLITE_PATH", "")
	cwd := t.TempDir()

	t.Run("XDG_DATA_HOME", func(t *testing.T) {
		xdg := t.TempDir()
		t.Setenv("XDG_DATA_HOME", xdg)
		cfg := loadIn(t, cwd)
		want := filepath.Join(xdg, "memini", "memini.db")
		if cfg.SQLitePath != want || cfg.SQLitePathSrc != config.SQLitePathFromDataDir {
			t.Errorf("got %q (%s), want %q", cfg.SQLitePath, cfg.SQLitePathSrc, want)
		}
		// Load only decides; it must not create anything.
		if entries, _ := os.ReadDir(xdg); len(entries) != 0 {
			t.Errorf("Load created %v", entries)
		}
	})

	for _, xdg := range []string{"", "not/absolute"} {
		t.Run("home fallback, XDG_DATA_HOME="+xdg, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_DATA_HOME", xdg)
			cfg := loadIn(t, cwd)
			want := filepath.Join(home, ".local", "share", "memini", "memini.db")
			if cfg.SQLitePath != want || cfg.SQLitePathSrc != config.SQLitePathFromDataDir {
				t.Errorf("got %q (%s), want %q", cfg.SQLitePath, cfg.SQLitePathSrc, want)
			}
		})
	}

	t.Run("a directory named memini.db is not an existing store", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "memini.db"), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("XDG_DATA_HOME", t.TempDir())
		if cfg := loadIn(t, dir); cfg.SQLitePathSrc != config.SQLitePathFromDataDir {
			t.Errorf("got %q (%s)", cfg.SQLitePath, cfg.SQLitePathSrc)
		}
	})
}

func TestSQLitePathUnsetWithNoHomeFallsBackToWorkingDirectory(t *testing.T) {
	t.Setenv("MEMINI_SQLITE_PATH", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "")
	cfg := loadIn(t, t.TempDir())
	if cfg.SQLitePath != "memini.db" || cfg.SQLitePathSrc != config.SQLitePathFromCwdNoHome {
		t.Errorf("got %q (%s)", cfg.SQLitePath, cfg.SQLitePathSrc)
	}
}
