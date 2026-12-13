package sqlitevec

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/eleboucher/memini/internal/store"
)

// The vector index (vec_memories) holds only a namespace and the vector, so a
// vector search takes the nearest rows of the namespace first and drops the
// tombstoned, expired and other-tier ones afterwards. When those crowd the
// nearest rows, the search scans the namespace up to three times and can still
// miss live rows past sqlite-vec's largest window. `memini migrate vec-metadata`
// rebuilds the table with the tier and liveness of each memory as vec0 metadata
// columns, so the search skips those rows inside the scan.
//
// It is an operator step, not a boot migration: sqlite-vec rejects a row that
// leaves a metadata column out, so a release older than this one cannot write
// vectors into a migrated store. `migrate vec-metadata --undo` rebuilds the
// table as it was. The join to memories stays the authority on what a search
// returns. A column that still says live for a dead memory costs a scan slot;
// one that still says dead for a live memory hides it from vector search, so
// every write that changes these values brings the columns back in step, for
// any release (see vecMetaTrigger).

// vecMetaColumn is the metadata column whose presence marks a migrated table.
const vecMetaColumn = "superseded"

// vecNever stands in for a NULL expiry or validity end: metadata columns
// cannot hold NULL.
const vecNever = "9223372036854775807"

// vecMetaValuesSQL is the metadata of a memories row aliased m, in column order.
const vecMetaValuesSQL = `m.tier, m.superseded_by IS NOT NULL, ` +
	`coalesce(m.expires_at, ` + vecNever + `), coalesce(m.valid_to, ` + vecNever + `)`

// vecMetaTrigger queues the rowid of every memories row whose tier or
// liveness an UPDATE touches, for drainVecMeta to copy onto its vector row.
// The queue is filled by a trigger so that a release that does not know the
// columns fills it too; the trigger cannot write the vector row itself,
// because SQLite does not let a trigger use sqlite-vec's table. An insert of
// a vector row names the columns directly (insertVec).
var vecMetaTrigger = []string{
	`CREATE TABLE IF NOT EXISTS vec_metadata_queue (rowid INTEGER PRIMARY KEY)`,
	`CREATE TRIGGER IF NOT EXISTS memories_vec_metadata
		AFTER UPDATE OF tier, superseded_by, expires_at, valid_to ON memories
		BEGIN
			INSERT OR IGNORE INTO vec_metadata_queue(rowid) VALUES (NEW.rowid);
		END`,
}

// vecTableSQL is the CREATE statement of the vector table, with or without the
// metadata columns.
func vecTableSQL(name string, dims int, withMeta bool) string {
	cols := ""
	if withMeta {
		cols = `,
			tier TEXT,
			superseded INTEGER,
			expires_at INTEGER,
			valid_to INTEGER`
	}
	return fmt.Sprintf(`CREATE VIRTUAL TABLE %s USING vec0(
			namespace TEXT partition key,
			embedding float[%d]%s
		)`, name, dims, cols)
}

// HasVecMetadata reports whether the vector index carries the metadata
// columns, i.e. whether `memini migrate vec-metadata` has been run.
func (s *Store) HasVecMetadata() bool { return s.vecMetadata }

// detectVecMetadata sets s.vecMetadata from the table's actual columns.
func (s *Store) detectVecMetadata(ctx context.Context) error {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM pragma_table_info('vec_memories') WHERE name = ?`, vecMetaColumn).Scan(&n); err != nil {
		return fmt.Errorf("sqlitevec: inspect vec_memories: %w", err)
	}
	s.vecMetadata = n > 0
	return nil
}

// vecMetaClause is the part of f a migrated vector table can apply inside the
// scan, as conditions on the table aliased v. It mirrors filterClause, which
// still runs on the join.
func vecMetaClause(f store.Filter) (string, []any) {
	var b strings.Builder
	var args []any
	if len(f.Tiers) > 0 {
		b.WriteString(" AND v.tier IN (" + strings.TrimSuffix(strings.Repeat("?,", len(f.Tiers)), ",") + ")")
		for _, t := range f.Tiers {
			args = append(args, string(t))
		}
	}
	ref := f.Now
	if !f.AsOf.IsZero() {
		ref = f.AsOf
	}
	if ref.IsZero() {
		ref = time.Now()
	}
	if !f.IncludeExpired {
		b.WriteString(" AND v.expires_at > ?")
		args = append(args, ref.UnixMilli())
	}
	if f.AsOf.IsZero() && !f.IncludeSuperseded {
		b.WriteString(" AND v.superseded = 0 AND v.valid_to > ?")
		args = append(args, ref.UnixMilli())
	}
	return b.String(), args
}

// vecMetaCovers reports whether vecMetaClause applies all of f, so that every
// row the scan yields also passes the join and the scan needs no extra room.
func vecMetaCovers(f store.Filter) bool {
	return len(f.Levels) == 0 && len(f.Tags) == 0 && len(f.Metadata) == 0 && len(f.ExcludeMetadata) == 0 &&
		len(f.ExcludeIDs) == 0 && len(f.MemoryTypes) == 0 && f.CreatedAfter.IsZero() &&
		f.AccessedAfter.IsZero() && f.AsOf.IsZero()
}

// insertVec writes the vector row of the memories row rowID, which must
// already hold the memory's current values.
func (s *Store) insertVec(ctx context.Context, tx *sql.Tx, rowID int64, namespace string, blob []byte) error {
	if !s.vecMetadata {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO vec_memories(rowid, namespace, embedding) VALUES (?,?,?)`, rowID, namespace, blob)
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO vec_memories(rowid, namespace, embedding, tier, superseded, expires_at, valid_to)
		SELECT ?, ?, ?, `+vecMetaValuesSQL+` FROM memories m WHERE m.rowid = ?`, rowID, namespace, blob, rowID)
	return err
}

// drainVecMeta copies the current tier and liveness of every queued memory
// onto its vector row and empties the queue. A memory with no vector, or
// deleted since, is just dropped from the queue.
func drainVecMeta(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT m.rowid, `+vecMetaValuesSQL+`
		FROM vec_metadata_queue q JOIN memories m ON m.rowid = q.rowid`)
	if err != nil {
		return fmt.Errorf("sqlitevec: read vector metadata queue: %w", err)
	}
	type meta struct {
		rowID, superseded, expires, validTo int64
		tier                                string
	}
	var ms []meta
	for rows.Next() {
		var m meta
		if err := rows.Scan(&m.rowID, &m.tier, &m.superseded, &m.expires, &m.validTo); err != nil {
			_ = rows.Close()
			return err
		}
		ms = append(ms, m)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, m := range ms {
		if _, err := tx.ExecContext(ctx,
			`UPDATE vec_memories SET tier=?, superseded=?, expires_at=?, valid_to=? WHERE rowid=?`,
			m.tier, m.superseded, m.expires, m.validTo, m.rowID); err != nil {
			return fmt.Errorf("sqlitevec: write vector metadata: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vec_metadata_queue`); err != nil {
		return fmt.Errorf("sqlitevec: clear vector metadata queue: %w", err)
	}
	return nil
}

// execVecMeta runs stmt, an UPDATE of memories, and on a migrated store
// drains the queue its trigger filled in the same transaction.
func (s *Store) execVecMeta(ctx context.Context, stmt string, args ...any) (sql.Result, error) {
	if !s.vecMetadata {
		return s.db.ExecContext(ctx, stmt, args...)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	if err := drainVecMeta(ctx, tx); err != nil {
		return nil, err
	}
	return res, tx.Commit()
}

// vecMigrateBatch is how many memory rowids one statement of the rebuild
// covers, which is also how often it reports progress.
const vecMigrateBatch = 20000

// MigrateVecMetadata rebuilds the vector index with the metadata columns
// (withMeta) or without them, and returns the number of vectors it copied. It
// is a no-op returning 0 when the table is already in that shape. progress,
// when non-nil, is called after each batch with the vectors copied so far and
// the total.
//
// The whole rebuild is one transaction, as for MigrateFTSNamespace: it either
// happens or leaves the store as it was, writers wait while it runs, and the
// write-ahead log grows by about the size of the vector index.
func (s *Store) MigrateVecMetadata(ctx context.Context, withMeta bool, progress func(done, total int64)) (int64, error) {
	if s.vecMetadata == withMeta {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var total int64
	var maxRowID sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT count(*), max(rowid) FROM memories`).Scan(&total, &maxRowID); err != nil {
		return 0, fmt.Errorf("sqlitevec: count memories: %w", err)
	}
	// vec0 tables cannot be renamed, so the vectors go through a plain table:
	// copy out, drop, recreate under the same name, copy back.
	for _, q := range []string{
		`CREATE TEMP TABLE vec_memories_copy AS SELECT rowid AS rid, namespace, embedding FROM vec_memories`,
		`DROP TRIGGER IF EXISTS memories_vec_metadata`,
		`DROP TABLE IF EXISTS vec_metadata_queue`,
		`DROP TABLE vec_memories`,
		vecTableSQL("vec_memories", s.dims, withMeta),
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return 0, fmt.Errorf("sqlitevec: rebuild vector index: %w", err)
		}
	}
	insert := `INSERT INTO vec_memories(rowid, namespace, embedding)
		SELECT c.rid, c.namespace, c.embedding FROM vec_memories_copy c
		WHERE c.rid > ? AND c.rid <= ?`
	if withMeta {
		insert = `INSERT INTO vec_memories(rowid, namespace, embedding, tier, superseded, expires_at, valid_to)
			SELECT c.rid, c.namespace, c.embedding, ` + vecMetaValuesSQL + `
			FROM vec_memories_copy c JOIN memories m ON m.rowid = c.rid
			WHERE c.rid > ? AND c.rid <= ?`
	}
	var done int64
	for from := int64(0); from < maxRowID.Int64; from += vecMigrateBatch {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		res, err := tx.ExecContext(ctx, insert, from, from+vecMigrateBatch)
		if err != nil {
			return 0, fmt.Errorf("sqlitevec: copy vector index: %w", err)
		}
		n, _ := res.RowsAffected()
		done += n
		if progress != nil {
			progress(done, total)
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE vec_memories_copy`); err != nil {
		return 0, fmt.Errorf("sqlitevec: rebuild vector index: %w", err)
	}
	if withMeta {
		for _, q := range vecMetaTrigger {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return 0, fmt.Errorf("sqlitevec: rebuild vector index: %w", err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.vecMetadata = withMeta
	return done, nil
}

// openVecMetadata is Open's share of the above: note whether the store was
// migrated and, if so, copy over what a release unaware of the columns
// changed since the last drain.
func (s *Store) openVecMetadata(ctx context.Context) error {
	if err := s.detectVecMetadata(ctx); err != nil || !s.vecMetadata {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range vecMetaTrigger {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("sqlitevec: create vector metadata trigger: %w", err)
		}
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM vec_metadata_queue`).Scan(&n); err != nil {
		return err
	}
	if err := drainVecMeta(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if n > 0 {
		slog.InfoContext(ctx, "vector index: copied the tier and liveness of memories an older release changed", "rows", n)
	}
	return nil
}
