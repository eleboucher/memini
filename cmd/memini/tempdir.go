package main

import (
	"fmt"
	"os"

	"github.com/eleboucher/memini/internal/config"
)

// checkTempDirWritable reports an unwritable os.TempDir(), where the SQLite
// driver puts its temp files; otherwise re-embeds fail with a bare SQLITE_ERROR.
func checkTempDirWritable(cfg *config.Config) error {
	if cfg.Backend != config.BackendSQLite {
		return nil
	}
	dir := os.TempDir()
	f, err := os.CreateTemp(dir, "memini-tempdir-check-*")
	if err != nil {
		return fmt.Errorf("SQLite temporary directory %s is not writable (%w); "+
			"set TMPDIR to a writable directory or fix its permissions", dir, err)
	}
	_ = f.Close()
	_ = os.Remove(f.Name())
	return nil
}
