package main

import (
	"fmt"
	"os"

	"github.com/eleboucher/memini/internal/config"
)

// checkTempDirWritable verifies that the directory SQLite puts its temporary
// files in is writable, for the re-embed code paths: a changed embedding model
// (MEMINI_REEMBED_ON_MODEL_CHANGE or `memini reembed`) and a changed embedding
// width (MEMINI_REEMBED_ON_DIMS_CHANGE or `memini reembed --dims-changed`).
//
// The go-sqlite3 driver creates SQLite's temporary files with
// os.CreateTemp("", ...), which resolves to os.TempDir(). When that directory
// is not writable the re-embed fails deep inside sqlite-vec with a generic
// SQLITE_ERROR that names nothing, leaving the operator to trace it by hand
// through the sqlite3 CLI. Checking up front — before any SQLite transaction
// runs — replaces that with an error that names the directory and the fix.
//
// Only the SQLite backend has this dependency; the check is a no-op for
// Postgres.
func checkTempDirWritable(cfg *config.Config) error {
	if cfg == nil || cfg.Backend != config.BackendSQLite {
		return nil
	}
	dir := os.TempDir()
	f, err := os.CreateTemp(dir, "memini-tempdir-check-*")
	if err != nil {
		return fmt.Errorf("the re-embed needs SQLite's temporary directory %s, which is not writable: %w; "+
			"sqlite-vec reports the failure as a generic SQLITE_ERROR, so this check runs before any "+
			"transaction. Set TMPDIR to a writable directory (or fix the permissions on %s) and try again",
			dir, err, dir)
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}
