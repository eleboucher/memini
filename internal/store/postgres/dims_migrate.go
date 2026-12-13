package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// queryRow is the subset of *pgx.Conn and pgx.Tx the dims-migration helpers
// need; both satisfy it, so the same probes run outside and inside a
// transaction.
type queryRow interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Embedding-dimensionality migration primitives (MEMINI_EMBED_DIMS changes).
// The sqlite side lives in internal/store/sqlitevec/dims_migrate.go; the two
// are deliberately symmetric. A pgvector column's width is baked into its type
// (vector(N)), and CREATE TABLE IF NOT EXISTS is a no-op on an existing table,
// so a width change cannot be applied by the ordinary migrate path — the
// verifyVecDims guard at the end of migrate rejects the store instead.
//
//   - StoredDims reports the width the existing vector columns were created
//     with (0 when the memories table does not exist yet).
//   - RetargetDims rebuilds both vector columns at the new width and records
//     an in-progress marker, atomically. Every stored vector is dropped:
//     vectors at the old width live in an incomparable space and cannot be
//     converted. The vchordrq indexes ride along (dropped before, recreated
//     after, since an index's column type changes with the column).
//   - DimsMigration / ClearDimsMigration read and clear that marker, which
//     makes an interrupted migration resumable: the caller re-embeds every
//     memory after RetargetDims, and the marker surviving a crash is what lets
//     the next startup finish the job instead of serving a half-migrated store.
//
// Callers own the rest of the migration: re-embed (maintenance.Reembed) and
// record the embedding model afterwards, exactly as the model-change path does.

// metaDimsMigration is the meta key holding the in-progress migration marker,
// formatted "from=<old>,to=<new>". Its presence means a RetargetDims committed
// but the follow-up re-embed never completed.
const metaDimsMigration = "embed_dims_migration"

// StoredDims reports the embedding width the database behind dsn was built
// with, or 0 when the memories table does not exist yet (a fresh store has
// nothing to migrate; Open adopts the configured width).
func StoredDims(ctx context.Context, dsn string) (int, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return 0, fmt.Errorf("postgres: connect: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	return storedDimsConn(ctx, conn)
}

// storedDimsConn reads the width out of the existing vector columns. The two
// columns must agree: a store whose chunk vectors were created at another
// width would return garbage from chunk recall just as silently as the
// document vectors.
func storedDimsConn(ctx context.Context, q queryRow) (int, error) {
	hasMem, err := tableExistsConn(ctx, q, "memories")
	if err != nil {
		return 0, err
	}
	if !hasMem {
		// No memories table: nothing was ever stored. (memory_chunks without
		// memories cannot exist — the FK cascades the other way.)
		return 0, nil
	}
	memDims, err := columnVecDims(ctx, q, "memories")
	if err != nil {
		return 0, err
	}
	hasChunks, err := tableExistsConn(ctx, q, "memory_chunks")
	if err != nil {
		return 0, err
	}
	if !hasChunks {
		return memDims, nil
	}
	chunkDims, err := columnVecDims(ctx, q, "memory_chunks")
	if err != nil {
		return 0, err
	}
	if memDims != chunkDims {
		return 0, fmt.Errorf("postgres: memories.embedding was created with %d dims but "+
			"memory_chunks.embedding with %d; the store is in an inconsistent state",
			memDims, chunkDims)
	}
	return memDims, nil
}

// columnVecDims returns the width of table.embedding's vector(N) type.
func columnVecDims(ctx context.Context, q queryRow, table string) (int, error) {
	var typ string
	err := q.QueryRow(ctx,
		"SELECT format_type(atttypid, atttypmod) FROM pg_attribute "+
			"WHERE attrelid = $1::regclass AND attname = 'embedding' AND attnum > 0 AND NOT attisdropped",
		table).Scan(&typ)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("postgres: %s has no embedding column", table)
	}
	if err != nil {
		return 0, fmt.Errorf("postgres: inspect %s.embedding type: %w", table, err)
	}
	_, after, ok := strings.Cut(typ, "(")
	if !ok {
		return 0, fmt.Errorf("postgres: %s.embedding is %q, not a vector(N) column", table, typ)
	}
	inside, _, ok := strings.Cut(after, ")")
	if !ok {
		return 0, fmt.Errorf("postgres: malformed type for %s.embedding: %q", table, typ)
	}
	n, err := strconv.Atoi(strings.TrimSpace(inside))
	if err != nil {
		return 0, fmt.Errorf("postgres: parse %s.embedding dimension %q: %w", table, typ, err)
	}
	return n, nil
}

// tableExistsConn reports whether the table is present (to_regclass, so a
// missing table is not an error).
func tableExistsConn(ctx context.Context, q queryRow, table string) (bool, error) {
	var reg *string
	if err := q.QueryRow(ctx, "SELECT to_regclass($1)", table).Scan(&reg); err != nil {
		return false, fmt.Errorf("postgres: check table %s: %w", table, err)
	}
	return reg != nil, nil
}

// RetargetDims rebuilds the vector columns of the database behind dsn at dims,
// dropping every stored vector (and every chunk row: their vectors are gone,
// and leftover rows would block the chunk rebuild under the new model). All
// non-vector state — memories, FTS, metadata, keys, events — is untouched.
// The transition is recorded in the meta table in the same transaction, so a
// crash after the commit leaves DimsMigration reporting it and the caller's
// re-embed resumable on the next startup.
//
// It is a no-op (nil) when the store is already at dims and a migration marker
// is present — the resume path of an interrupted run. Calling it when the
// store is already at dims with no marker is a caller bug and errors.
//
// Two replicas migrating the same database concurrently converge: both drop
// and recreate the same objects at the same width, and the marker write is an
// upsert, so the race is wasteful rather than corrupting.
func RetargetDims(ctx context.Context, dsn string, dims int) error {
	if dims <= 0 {
		return fmt.Errorf("postgres: retarget dims: dims must be positive, got %d", dims)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("postgres: retarget dims: connect: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	cur, err := storedDimsConn(ctx, conn)
	if err != nil {
		return err
	}
	marker, err := dimsMigrationConn(ctx, conn)
	if err != nil {
		return err
	}
	switch cur {
	case 0:
		// Deliberately does not name the DSN: it can carry credentials.
		return fmt.Errorf("postgres: retarget dims: no vector columns to retarget; the store may not be migrated yet")
	case dims:
		if marker == "" {
			return fmt.Errorf("postgres: retarget dims: store is already at %d dims and no migration is in progress", dims)
		}
		// Resume path: the schema already carries the target width; the
		// caller's re-embed is what remains.
		return nil
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: retarget dims: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// The indexes go first: an ALTER COLUMN TYPE would otherwise rebuild them
	// (and reindex) mid-statement, and their column expression carries the
	// width anyway. They are recreated at the end of the transaction.
	// The width is not part of an index definition, so each one can be
	// replayed after the type change.
	memDef, err := indexDef(ctx, tx, memoriesVecIndex)
	if err != nil {
		return err
	}
	chunkDef, err := indexDef(ctx, tx, chunksVecIndex)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DROP INDEX IF EXISTS idx_memories_vec"); err != nil {
		return fmt.Errorf("postgres: retarget dims: drop memories vec index: %w", err)
	}
	if _, err := tx.Exec(ctx, "DROP INDEX IF EXISTS idx_memory_chunks_vec"); err != nil {
		return fmt.Errorf("postgres: retarget dims: drop chunks vec index: %w", err)
	}
	hasChunks, err := tableExistsConn(ctx, tx, "memory_chunks")
	if err != nil {
		return err
	}
	if hasChunks {
		// Chunk rows outlive their vectors only until the next write, and the
		// chunk rebuild looks for memories with no chunk rows at all; leftover
		// rows would block it forever. The chunk text is derived from
		// memories.content, so dropping the rows costs nothing lasting. They
		// also clear the NOT NULL obstacle to the type change below.
		if _, err := tx.Exec(ctx, "DELETE FROM memory_chunks"); err != nil {
			return fmt.Errorf("postgres: retarget dims: clear chunk rows: %w", err)
		}
	}

	// The old-width vectors are not convertible: USING NULL drops them, which
	// is the migration. Everything else about the rows survives.
	if _, err := tx.Exec(ctx, fmt.Sprintf(
		"ALTER TABLE memories ALTER COLUMN embedding TYPE vector(%d) USING NULL", dims)); err != nil {
		return fmt.Errorf("postgres: retarget dims: memories.embedding: %w", err)
	}
	if hasChunks {
		if _, err := tx.Exec(ctx, fmt.Sprintf(
			"ALTER TABLE memory_chunks ALTER COLUMN embedding TYPE vector(%d) USING NULL", dims)); err != nil {
			return fmt.Errorf("postgres: retarget dims: memory_chunks.embedding: %w", err)
		}
	}

	// Recreate the KNN indexes as they were defined before the rebuild, so an
	// index built with VectorChord lists or stored probes keeps them; an index
	// that did not exist is created as migrate creates it.
	if _, err := tx.Exec(ctx, orDefault(memDef,
		"CREATE INDEX IF NOT EXISTS idx_memories_vec ON memories USING vchordrq (embedding vector_l2_ops)")); err != nil {
		return fmt.Errorf("postgres: retarget dims: recreate memories vec index: %w", err)
	}
	if hasChunks {
		if _, err := tx.Exec(ctx, orDefault(chunkDef,
			"CREATE INDEX IF NOT EXISTS idx_memory_chunks_vec ON memory_chunks USING vchordrq (embedding vector_l2_ops)")); err != nil {
			return fmt.Errorf("postgres: retarget dims: recreate chunks vec index: %w", err)
		}
	}

	// The marker commits with the rebuild: either the store is at the new width
	// with the migration recorded, or nothing changed at all.
	if _, err := tx.Exec(ctx,
		"CREATE TABLE IF NOT EXISTS meta (key text PRIMARY KEY, value text NOT NULL)"); err != nil {
		return fmt.Errorf("postgres: retarget dims: ensure meta: %w", err)
	}
	markerValue := fmt.Sprintf("from=%d,to=%d", cur, dims)
	if _, err := tx.Exec(ctx,
		"INSERT INTO meta(key, value) VALUES($1, $2) ON CONFLICT(key) DO UPDATE SET value=excluded.value",
		metaDimsMigration, markerValue); err != nil {
		return fmt.Errorf("postgres: retarget dims: set marker: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: retarget dims: commit: %w", err)
	}
	return nil
}

// DimsMigration returns the in-progress migration marker ("from=<old>,to=<new>"),
// or "" when no migration is pending. A database with no meta table simply has
// no marker.
func DimsMigration(ctx context.Context, dsn string) (string, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return "", fmt.Errorf("postgres: connect: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	return dimsMigrationConn(ctx, conn)
}

func dimsMigrationConn(ctx context.Context, q queryRow) (string, error) {
	has, err := tableExistsConn(ctx, q, "meta")
	if err != nil || !has {
		return "", err
	}
	var v string
	err = q.QueryRow(ctx, "SELECT value FROM meta WHERE key=$1", metaDimsMigration).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("postgres: read dims migration marker: %w", err)
	}
	return v, nil
}

// ClearDimsMigration removes the in-progress migration marker. It is a no-op
// when no marker is present. Callers must only clear it once the migration's
// re-embed has completed for every memory.
func ClearDimsMigration(ctx context.Context, dsn string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("postgres: connect: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	has, err := tableExistsConn(ctx, conn, "meta")
	if err != nil || !has {
		return err
	}
	if _, err := conn.Exec(ctx, "DELETE FROM meta WHERE key=$1", metaDimsMigration); err != nil {
		return fmt.Errorf("postgres: clear dims migration marker: %w", err)
	}
	return nil
}

// verifyVecDims fails migrate when an existing memories table carries a
// different embedding width than configured. CREATE TABLE IF NOT EXISTS is a
// no-op on an existing table, so without this a dims change would surface only
// as opaque pgvector dimension errors on every Upsert — or worse, silently
// mis-indexed vectors. This mirrors sqlitevec's verifyVecDims: the guard is
// what keeps every non-migrating caller from corrupting the store.
func verifyVecDims(ctx context.Context, q queryRow, dims int) error {
	has, err := tableExistsConn(ctx, q, "memories")
	if err != nil {
		return err
	}
	if !has {
		return nil // created by this very migrate run at the configured width
	}
	stored, err := storedDimsConn(ctx, q)
	if err != nil {
		return err
	}
	if stored != dims {
		return fmt.Errorf("postgres: store was created with %d embedding dims but is configured for %d; "+
			"set MEMINI_EMBED_DIMS=%d to match the existing data, run `memini reembed --dims-changed` "+
			"to rebuild the vector index at the new width and re-embed every memory, or set "+
			"MEMINI_REEMBED_ON_DIMS_CHANGE=true to do that automatically at startup", stored, dims, stored)
	}
	return nil
}

// indexDef returns the CREATE INDEX statement of the named index, or "" when it
// does not exist.
func indexDef(ctx context.Context, tx pgx.Tx, name string) (string, error) {
	var def *string
	if err := tx.QueryRow(ctx, `SELECT pg_get_indexdef(to_regclass($1))`, name).Scan(&def); err != nil {
		return "", fmt.Errorf("postgres: retarget dims: read %s definition: %w", name, err)
	}
	if def == nil {
		return "", nil
	}
	return *def, nil
}

func orDefault(def, fallback string) string {
	if def == "" {
		return fallback
	}
	return def
}
