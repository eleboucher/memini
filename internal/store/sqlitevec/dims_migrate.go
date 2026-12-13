package sqlitevec

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// Embedding-dimensionality migration primitives (MEMINI_EMBED_DIMS changes).
//
// A sqlite-vec0 table's width is baked into its DDL ("embedding float[N]"),
// and CREATE VIRTUAL TABLE IF NOT EXISTS is a no-op on an existing table, so
// a width change cannot be applied by the ordinary migrate path — Open's
// verifyVecDims guard rejects the store instead. These functions are the
// migration itself, kept separate from Open so the guard stays intact for
// every caller that did not opt in:
//
//   - StoredDims reports the width the existing vector tables were built with
//     (0 for a fresh or absent database).
//   - RetargetDims rebuilds both vector tables at the new width and records an
//     in-progress marker, atomically. Every stored vector is dropped: vectors
//     at the old width live in an incomparable space and cannot be converted.
//   - DimsMigration / ClearDimsMigration read and clear that marker, which
//     makes an interrupted migration resumable: the caller re-embeds every
//     memory after RetargetDims, and the marker surviving a crash is what lets
//     the next startup finish the job instead of serving a half-migrated store.
//
// Callers own the rest of the migration: re-embed (maintenance.Reembed) and
// record the embedding model afterwards, exactly as the model-change path does.

// vecMemTable is the vec0 virtual table holding whole-memory vectors. Its DDL
// lives with every other table's in migrate (store.go); this names it for the
// migration queries below so a rename cannot miss one.
const vecMemTable = "vec_memories"

// metaDimsMigration is the meta key holding the in-progress migration marker,
// formatted "from=<old>,to=<new>". Its presence means a RetargetDims committed
// but the follow-up re-embed never completed.
const metaDimsMigration = "embed_dims_migration"

// StoredDims reports the embedding width the database at path was built with,
// or 0 when the database is absent or carries no vector tables yet (a fresh
// store has nothing to migrate; Open adopts the configured width). It only
// queries sqlite_master and never creates the file.
func StoredDims(ctx context.Context, path string) (int, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("sqlitevec: stat %s: %w", path, err)
	}
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		return 0, fmt.Errorf("sqlitevec: open %s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	return storedDimsDB(ctx, db)
}

// storedDimsDB reads the width out of the existing vec0 tables. The two tables
// must agree: a store whose chunk vectors were built at another width would
// return garbage from chunk recall just as silently as the document vectors
// (the same reasoning as verifyChunkVecDims).
func storedDimsDB(ctx context.Context, db *sql.DB) (int, error) {
	docDims, err := vecTableDims(ctx, db, vecMemTable)
	if err != nil {
		return 0, err
	}
	chunkDims, err := vecTableDims(ctx, db, chunkVecTable)
	if err != nil {
		return 0, err
	}
	switch {
	case docDims == 0 && chunkDims == 0:
		return 0, nil
	case docDims == 0:
		return chunkDims, nil
	case chunkDims == 0:
		return docDims, nil
	case docDims != chunkDims:
		return 0, fmt.Errorf("sqlitevec: %s was built with %d dims but %s with %d; the store is in an inconsistent state",
			vecMemTable, docDims, chunkVecTable, chunkDims)
	}
	return docDims, nil
}

// vecTableDims returns the width of one vec0 table's embedding column, or 0
// when the table does not exist.
func vecTableDims(ctx context.Context, db *sql.DB, table string) (int, error) {
	var ddl string
	err := db.QueryRowContext(ctx,
		"SELECT sql FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&ddl)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("sqlitevec: inspect %s: %w", table, err)
	}
	return parseVecDims(ddl)
}

// RetargetDims rebuilds the vector tables of the database at path at dims,
// dropping every stored vector (and every chunk row: their vectors are gone,
// and leftover mapping rows would block BackfillChunks' ListUnchunked rebuild
// forever). All non-vector state — memories, FTS, metadata, keys, events — is
// untouched. The transition is recorded in the meta table in the same
// transaction, so a crash after the commit leaves DimsMigration reporting it
// and the caller's re-embed resumable on the next startup.
//
// It is a no-op (nil) when the store is already at dims and a migration marker
// is present — the resume path of an interrupted run. Calling it when the
// store is already at dims with no marker is a caller bug and errors.
func RetargetDims(ctx context.Context, path string, dims int) error {
	if dims <= 0 {
		return fmt.Errorf("sqlitevec: retarget dims: dims must be positive, got %d", dims)
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("sqlitevec: retarget dims: no database at %s", path)
		}
		return fmt.Errorf("sqlitevec: stat %s: %w", path, err)
	}
	db, err := sql.Open("sqlite3", openDSN(path))
	if err != nil {
		return fmt.Errorf("sqlitevec: open %s: %w", path, err)
	}
	defer func() { _ = db.Close() }()

	cur, err := storedDimsDB(ctx, db)
	if err != nil {
		return err
	}
	marker, err := dimsMigrationDB(ctx, db)
	if err != nil {
		return err
	}
	switch cur {
	case 0:
		return fmt.Errorf("sqlitevec: retarget dims: no vector tables to retarget at %s", path)
	case dims:
		if marker == "" {
			return fmt.Errorf("sqlitevec: retarget dims: store is already at %d dims and no migration is in progress", dims)
		}
		// Resume path: the schema already carries the target width; the
		// caller's re-embed is what remains.
		return nil
	}

	// A store migrated by `memini migrate vec-metadata` keeps its metadata
	// columns at the new width; its writes would fail without them.
	var metaCols int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM pragma_table_info('vec_memories') WHERE name = ?`, vecMetaColumn).Scan(&metaCols); err != nil {
		return fmt.Errorf("sqlitevec: retarget dims: inspect vec_memories: %w", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlitevec: retarget dims: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// The old-width vectors are not convertible — dropping the tables is the
	// migration. Recreate both at the target width, partition key as before.
	for _, t := range []string{vecMemTable, chunkVecTable} {
		if _, err := tx.ExecContext(ctx, "DROP TABLE IF EXISTS "+t); err != nil {
			return fmt.Errorf("sqlitevec: retarget dims: drop %s: %w", t, err)
		}
	}
	for _, t := range []string{vecMemTable, chunkVecTable} {
		q := vecTableSQL(t, dims, t == vecMemTable && metaCols > 0)
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("sqlitevec: retarget dims: create %s: %w", t, err)
		}
	}
	// Chunk mapping rows outlive their vectors only until the next write, and
	// ListUnchunked's NOT EXISTS would then refuse to rebuild them under the
	// new model. The chunk text is derived from memories.content, so dropping
	// the rows costs nothing lasting — BackfillChunks rebuilds them. A database
	// from before chunking has no such table; nothing to clear there.
	if has, err := tableExists(ctx, tx, "memory_chunks"); err != nil {
		return err
	} else if has {
		if _, err := tx.ExecContext(ctx, "DELETE FROM memory_chunks"); err != nil {
			return fmt.Errorf("sqlitevec: retarget dims: clear chunk rows: %w", err)
		}
	}
	// The marker commits with the rebuild: either the store is at the new width
	// with the migration recorded, or nothing changed at all.
	if err := setDimsMarker(ctx, tx, cur, dims); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlitevec: retarget dims: commit: %w", err)
	}
	return nil
}

// DimsMigration returns the in-progress migration marker ("from=<old>,to=<new>"),
// or "" when no migration is pending. An absent or unmigrated database simply
// has no marker.
func DimsMigration(ctx context.Context, path string) (string, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("sqlitevec: stat %s: %w", path, err)
	}
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		return "", fmt.Errorf("sqlitevec: open %s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	return dimsMigrationDB(ctx, db)
}

func dimsMigrationDB(ctx context.Context, db *sql.DB) (string, error) {
	has, err := tableExists(ctx, db, "meta")
	if err != nil || !has {
		return "", err
	}
	var v string
	err = db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", metaDimsMigration).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("sqlitevec: read dims migration marker: %w", err)
	}
	return v, nil
}

// ClearDimsMigration removes the in-progress migration marker. It is a no-op
// when no marker is present. Callers must only clear it once the migration's
// re-embed has completed for every memory.
func ClearDimsMigration(ctx context.Context, path string) error {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("sqlitevec: stat %s: %w", path, err)
	}
	db, err := sql.Open("sqlite3", openDSN(path))
	if err != nil {
		return fmt.Errorf("sqlitevec: open %s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	has, err := tableExists(ctx, db, "meta")
	if err != nil || !has {
		return err
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM meta WHERE key=?", metaDimsMigration); err != nil {
		return fmt.Errorf("sqlitevec: clear dims migration marker: %w", err)
	}
	return nil
}

// setDimsMarker writes the migration marker inside tx, creating the meta table
// if a very old database somehow lacks it.
func setDimsMarker(ctx context.Context, tx *sql.Tx, from, to int) error {
	if _, err := tx.ExecContext(ctx,
		"CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)"); err != nil {
		return fmt.Errorf("sqlitevec: retarget dims: ensure meta: %w", err)
	}
	marker := fmt.Sprintf("from=%d,to=%d", from, to)
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value",
		metaDimsMigration, marker); err != nil {
		return fmt.Errorf("sqlitevec: retarget dims: set marker: %w", err)
	}
	return nil
}

// queryRowContext is the subset of *sql.DB and *sql.Tx tableExists needs;
// both satisfy it, so the check runs outside and inside a transaction.
type queryRowContext interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// tableExists reports whether name is present in sqlite_master.
func tableExists(ctx context.Context, q queryRowContext, name string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("sqlitevec: inspect %s: %w", name, err)
	}
	return n > 0, nil
}

// openDSN builds the same DSN Open uses, so the migration sees the database
// under identical pragmas and locking rules.
func openDSN(path string) string {
	return "file:" + path + "?_txlock=immediate" +
		"&_pragma=busy_timeout(10000)&_pragma=journal_mode(wal)&_pragma=foreign_keys(on)"
}
