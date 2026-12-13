package sqlitevec

import (
	"context"
	"fmt"
	"time"

	"github.com/eleboucher/memini/internal/store"
)

var _ store.VectorArchiveStore = (*Store)(nil)

// VectorDims returns the width the vec_memories table was created with.
func (s *Store) VectorDims(ctx context.Context) (int, error) {
	var ddl string
	err := s.db.QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type='table' AND name='vec_memories'`).Scan(&ddl)
	if err != nil {
		return 0, fmt.Errorf("sqlitevec: inspect vec_memories: %w", err)
	}
	return parseVecDims(ddl)
}

// ArchiveVectors copies every vec_memories row into vector_archive under
// (model, dims), replacing that set. The vec0 column holds the vector as
// little-endian float32 bytes, which is also what it reads back on restore.
func (s *Store) ArchiveVectors(ctx context.Context, model string, dims int) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM vector_archive WHERE model=? AND dims=?`, model, dims); err != nil {
		return 0, fmt.Errorf("sqlitevec: clear vector set: %w", err)
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO vector_archive (model, dims, namespace, memory_id, fingerprint, embedding, archived_at)
		SELECT ?, ?, m.namespace, m.id, m.fingerprint, v.embedding, ?
		  FROM memories m JOIN vec_memories v ON v.rowid = m.rowid`,
		model, dims, ms(time.Now().UTC()))
	if err != nil {
		return 0, fmt.Errorf("sqlitevec: archive vectors: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(n), tx.Commit()
}

// ResizeVectors recreates vec_memories and vec_chunks at dims, empty. Chunk
// texts go too: without vectors they would only block the chunk backfill.
func (s *Store) ResizeVectors(ctx context.Context, dims int) error {
	if dims <= 0 {
		return fmt.Errorf("sqlitevec: dims must be positive, got %d", dims)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`DROP TABLE IF EXISTS vec_memories`,
		`DROP TABLE IF EXISTS ` + chunkVecTable,
		`DELETE FROM memory_chunks`,
		fmt.Sprintf(`CREATE VIRTUAL TABLE vec_memories USING vec0(
			namespace TEXT partition key,
			embedding float[%d]
		)`, dims),
		fmt.Sprintf(`CREATE VIRTUAL TABLE `+chunkVecTable+` USING vec0(
			namespace TEXT partition key,
			embedding float[%d]
		)`, dims),
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("sqlitevec: resize vectors: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.dims = dims
	return nil
}

// RestoreVectors writes the kept vectors of (model, dims) back for memories
// whose fingerprint still matches.
func (s *Store) RestoreVectors(ctx context.Context, model string, dims int) ([]store.MemoryRef, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `
		SELECT m.rowid, m.namespace, m.id, a.embedding
		  FROM vector_archive a
		  JOIN memories m ON m.namespace = a.namespace AND m.id = a.memory_id
		 WHERE a.model = ? AND a.dims = ? AND m.fingerprint <> '' AND m.fingerprint = a.fingerprint`,
		model, dims)
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: read vector set: %w", err)
	}
	type kept struct {
		rowid int64
		ref   store.MemoryRef
		vec   []byte
	}
	var all []kept
	for rows.Next() {
		var k kept
		if err := rows.Scan(&k.rowid, &k.ref.Namespace, &k.ref.ID, &k.vec); err != nil {
			_ = rows.Close()
			return nil, err
		}
		all = append(all, k)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	refs := make([]store.MemoryRef, 0, len(all))
	for _, k := range all {
		for _, q := range []string{
			`DELETE FROM vec_memories WHERE rowid = ?`,
			`DELETE FROM ` + chunkVecTable + ` WHERE rowid IN (SELECT rowid FROM memory_chunks WHERE memory_rowid = ?)`,
			`DELETE FROM memory_chunks WHERE memory_rowid = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, k.rowid); err != nil {
				return nil, fmt.Errorf("sqlitevec: restore vectors: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO vec_memories(rowid, namespace, embedding) VALUES (?, ?, ?)`,
			k.rowid, k.ref.Namespace, k.vec); err != nil {
			return nil, fmt.Errorf("sqlitevec: restore vectors: %w", err)
		}
		refs = append(refs, k.ref)
	}
	return refs, tx.Commit()
}

// ListVectorSets returns the kept sets.
func (s *Store) ListVectorSets(ctx context.Context) ([]store.VectorSet, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT model, dims, count(*), max(archived_at) FROM vector_archive
		 GROUP BY model, dims ORDER BY model, dims`)
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: list vector sets: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []store.VectorSet
	for rows.Next() {
		var v store.VectorSet
		var at int64
		if err := rows.Scan(&v.Model, &v.Dims, &v.Rows, &at); err != nil {
			return nil, err
		}
		v.ArchivedAt = time.UnixMilli(at).UTC()
		out = append(out, v)
	}
	return out, rows.Err()
}

// DropVectorSet deletes the set for (model, dims).
func (s *Store) DropVectorSet(ctx context.Context, model string, dims int) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM vector_archive WHERE model=? AND dims=?`, model, dims)
	if err != nil {
		return 0, fmt.Errorf("sqlitevec: drop vector set: %w", err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// LockVectorSwitch returns at once: SQLite admits one writer at a time, and
// the switch marker stops a second switch from keeping a half-switched set.
func (s *Store) LockVectorSwitch(context.Context) (func(), error) { return func() {}, nil }
