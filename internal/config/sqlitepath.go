package config

import (
	"os"
	"path/filepath"
)

// SQLitePathSource says how the SQLite database path was chosen.
type SQLitePathSource string

const (
	// SQLitePathFromEnv: MEMINI_SQLITE_PATH was set.
	SQLitePathFromEnv SQLitePathSource = "env"
	// SQLitePathFromCwd: unset, and a memini.db already sits in the working
	// directory, so that file keeps being used.
	SQLitePathFromCwd SQLitePathSource = "cwd"
	// SQLitePathFromDataDir: unset, no memini.db in the working directory; the
	// per-user data directory is used.
	SQLitePathFromDataDir SQLitePathSource = "data_dir"
	// SQLitePathFromCwdNoHome: unset, and neither XDG_DATA_HOME nor a home
	// directory resolves, so the old working-directory default applies.
	SQLitePathFromCwdNoHome SQLitePathSource = "cwd_no_home"
)

// legacySQLitePath is the default before the data-directory default existed:
// a file in the working directory.
const legacySQLitePath = "memini.db"

// resolveSQLitePath fills SQLitePath when MEMINI_SQLITE_PATH is unset or empty.
// It only decides the path; nothing is created here (the store does that when
// it is opened), so commands that never open the store leave no trace.
func (c *Config) resolveSQLitePath() {
	if c.SQLitePath != "" {
		c.SQLitePathSrc = SQLitePathFromEnv
		return
	}
	if info, err := os.Stat(legacySQLitePath); err == nil && !info.IsDir() {
		c.SQLitePath = legacySQLitePath
		c.SQLitePathSrc = SQLitePathFromCwd
		return
	}
	if p := DataDirSQLitePath(); p != "" {
		c.SQLitePath = p
		c.SQLitePathSrc = SQLitePathFromDataDir
		return
	}
	c.SQLitePath = legacySQLitePath
	c.SQLitePathSrc = SQLitePathFromCwdNoHome
}

// DataDirSQLitePath is the database path under the per-user data directory:
// $XDG_DATA_HOME/memini/memini.db, or ~/.local/share/memini/memini.db when
// XDG_DATA_HOME is unset or not absolute (the XDG Base Directory rule). The
// same layout is used on macOS and Windows, so one path is documented for all.
// It returns "" when no home directory resolves.
func DataDirSQLitePath() string {
	base := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "memini", legacySQLitePath)
}
