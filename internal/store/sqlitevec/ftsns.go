package sqlitevec

import (
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log/slog"
)

// The keyword index (fts_memories) was created with no namespace in it, so a
// keyword query matches rows of every namespace and the join to memories throws
// the foreign ones away afterwards. `memini migrate fts-namespace` rebuilds the
// table with a fourth column holding one token per row that names the row's
// namespace; a query then asks FTS5 for "this namespace AND (the terms)", so
// the index yields only that namespace's rows and none of the others is
// fetched from memories. FTS5 still walks the terms' store-wide posting lists
// to intersect them, so the cost keeps growing with the store, only far more
// slowly (see TestMeasureFTSNamespaceMigration).
//
// It is an operator step, not a boot migration, because it is not neutral: an
// extra indexed token lengthens every document, which moves bm25 scores a
// little (for an older binary reading the table too), and an older binary
// writes rows without the token and moves rows without rewriting it. A store
// that has not been migrated behaves exactly as before.

// ftsNamespaceColumn is the column the migration adds.
const ftsNamespaceColumn = "namespace"

// ftsNamespaceTokenSQL is the namespace token as SQL over a memories row
// aliased m. Hex keeps it one token under the unicode61 tokenizer whatever the
// namespace contains, and unlike the namespace's own words it cannot be a
// prefix of another namespace's token sequence.
const ftsNamespaceTokenSQL = `'ns' || lower(hex(m.namespace))`

// ftsNamespaceToken is ftsNamespaceTokenSQL in Go.
func ftsNamespaceToken(namespace string) string {
	return "ns" + hex.EncodeToString([]byte(namespace))
}

// ftsNamespaceMatch restricts an FTS5 query to one namespace's rows.
func ftsNamespaceMatch(namespace, match string) string {
	return ftsNamespaceColumn + `:"` + ftsNamespaceToken(namespace) + `" AND (` + match + `)`
}

// HasFTSNamespace reports whether the keyword index carries the namespace
// column, i.e. whether `memini migrate fts-namespace` has been run.
func (s *Store) HasFTSNamespace() bool { return s.ftsNamespace }

// detectFTSNamespace sets s.ftsNamespace from the table's actual columns.
func (s *Store) detectFTSNamespace(ctx context.Context) error {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM pragma_table_info('fts_memories') WHERE name = ?`, ftsNamespaceColumn).Scan(&n); err != nil {
		return fmt.Errorf("sqlitevec: inspect fts_memories: %w", err)
	}
	s.ftsNamespace = n > 0
	return nil
}

// syncFTSNamespace rewrites the namespace token of every keyword row whose
// token is missing or names another namespace than its memory is in, and
// returns how many it fixed. Rows get that way when a binary that does not
// know the column writes to a migrated store: its inserts leave the token
// empty and its namespace moves leave the old one. A filtered keyword query
// would not find such a row, so Open runs this on a migrated store.
func (s *Store) syncFTSNamespace(ctx context.Context) (int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.rowid, `+ftsNamespaceTokenSQL+`
		FROM fts_memories f JOIN memories m ON m.rowid = f.rowid
		WHERE f.namespace IS NOT `+ftsNamespaceTokenSQL)
	if err != nil {
		return 0, fmt.Errorf("sqlitevec: scan keyword index namespaces: %w", err)
	}
	type fix struct {
		rowID int64
		token string
	}
	var fixes []fix
	for rows.Next() {
		var f fix
		if err := rows.Scan(&f.rowID, &f.token); err != nil {
			_ = rows.Close()
			return 0, err
		}
		fixes = append(fixes, f)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil || len(fixes) == 0 {
		return 0, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, f := range fixes {
		if _, err := tx.ExecContext(ctx, `UPDATE fts_memories SET namespace=? WHERE rowid=?`, f.token, f.rowID); err != nil {
			return 0, fmt.Errorf("sqlitevec: rewrite keyword index namespace: %w", err)
		}
	}
	return int64(len(fixes)), tx.Commit()
}

// ftsMigrateBatch is how many memory rowids one statement of the rebuild
// covers, which is also how often it reports progress.
const ftsMigrateBatch = 20000

// MigrateFTSNamespace rebuilds the keyword index with the namespace column and
// returns the number of rows it copied. It is a no-op returning 0 on a store
// that already has the column. progress, when non-nil, is called after each
// batch with the rows copied so far and the total.
//
// The whole rebuild is one transaction: it either happens or leaves the store
// as it was, and no other writer can slip a row in between the copy and the
// swap. The cost is that writers wait (and time out) while it runs, and the
// write-ahead log grows by about the size of the new index.
func (s *Store) MigrateFTSNamespace(ctx context.Context, progress func(done, total int64)) (int64, error) {
	if s.ftsNamespace {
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
	if _, err := tx.ExecContext(ctx, `CREATE VIRTUAL TABLE fts_memories_ns USING fts5(
		content, summary, tags, namespace, tokenize='porter unicode61')`); err != nil {
		return 0, fmt.Errorf("sqlitevec: create keyword index: %w", err)
	}
	var done int64
	for from := int64(0); from < maxRowID.Int64; from += ftsMigrateBatch {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO fts_memories_ns(rowid, content, summary, tags, namespace)
			SELECT f.rowid, f.content, f.summary, f.tags, `+ftsNamespaceTokenSQL+`
			FROM memories m JOIN fts_memories f ON f.rowid = m.rowid
			WHERE m.rowid > ? AND m.rowid <= ?`, from, from+ftsMigrateBatch)
		if err != nil {
			return 0, fmt.Errorf("sqlitevec: copy keyword index: %w", err)
		}
		n, _ := res.RowsAffected()
		done += n
		if progress != nil {
			progress(done, total)
		}
	}
	for _, q := range []string{
		`DROP TABLE fts_memories`,
		`ALTER TABLE fts_memories_ns RENAME TO fts_memories`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return 0, fmt.Errorf("sqlitevec: swap keyword index: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.ftsNamespace = true
	return done, nil
}

// openFTSNamespace is Open's share of the above: note whether the store was
// migrated and, if so, repair what a binary unaware of the column left behind.
func (s *Store) openFTSNamespace(ctx context.Context) error {
	if err := s.detectFTSNamespace(ctx); err != nil || !s.ftsNamespace {
		return err
	}
	n, err := s.syncFTSNamespace(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.InfoContext(ctx, "keyword index: rewrote the namespace of rows an older release wrote or moved", "rows", n)
	}
	return nil
}
