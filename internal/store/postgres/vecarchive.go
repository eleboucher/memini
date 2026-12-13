package postgres

import (
	"context"
	"fmt"

	"github.com/eleboucher/memini/internal/store"
)

var _ store.VectorArchiveStore = (*Store)(nil)

// VectorDims returns the width of the memories.embedding column.
func (s *Store) VectorDims(ctx context.Context) (int, error) { return s.EmbeddingWidth(ctx) }

// ArchiveVectors copies every live memory vector into vector_archive under
// (model, dims), replacing that set.
func (s *Store) ArchiveVectors(ctx context.Context, model string, dims int) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM vector_archive WHERE model=$1 AND dims=$2`, model, dims); err != nil {
		return 0, fmt.Errorf("postgres: clear vector set: %w", err)
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO vector_archive (model, dims, namespace, memory_id, fingerprint, embedding, archived_at)
		SELECT $1, $2, namespace, id, fingerprint, embedding::real[], now()
		  FROM memories WHERE embedding IS NOT NULL`, model, dims)
	if err != nil {
		return 0, fmt.Errorf("postgres: archive vectors: %w", err)
	}
	return int(tag.RowsAffected()), tx.Commit(ctx)
}

// ResizeVectors clears every vector, deletes the chunk rows (their embedding
// column is NOT NULL), changes both vector columns to dims and rebuilds the
// two vector indexes.
func (s *Store) ResizeVectors(ctx context.Context, dims int) error {
	if dims <= 0 {
		return fmt.Errorf("postgres: dims must be positive, got %d", dims)
	}
	with := vectorIndexWith(s.vchordLists, s.vchordProbes)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, q := range []string{
		`DROP INDEX IF EXISTS ` + memoriesVecIndex,
		`DROP INDEX IF EXISTS ` + chunksVecIndex,
		`DELETE FROM memory_chunks`,
		fmt.Sprintf(`ALTER TABLE memories ALTER COLUMN embedding TYPE vector(%d) USING NULL`, dims),
		fmt.Sprintf(`ALTER TABLE memory_chunks ALTER COLUMN embedding TYPE vector(%d)`, dims),
		`CREATE INDEX ` + memoriesVecIndex + ` ON memories USING vchordrq (embedding vector_l2_ops)` + with,
		`CREATE INDEX ` + chunksVecIndex + ` ON memory_chunks USING vchordrq (embedding vector_l2_ops)` + with,
	} {
		if _, err := tx.Exec(ctx, q); err != nil {
			return fmt.Errorf("postgres: resize vectors: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	// Pooled connections cache statements prepared against the old column
	// type; Postgres rejects each of them once with "cached plan must not
	// change result type". New connections prepare them afresh.
	s.pool.Reset()
	s.dims = dims
	return nil
}

// RestoreVectors writes the kept vectors of (model, dims) back for memories
// whose fingerprint still matches and drops their chunks.
func (s *Store) RestoreVectors(ctx context.Context, model string, dims int) ([]store.MemoryRef, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `
		UPDATE memories m SET embedding = a.embedding::vector
		  FROM vector_archive a
		 WHERE a.model = $1 AND a.dims = $2
		   AND m.namespace = a.namespace AND m.id = a.memory_id
		   AND m.fingerprint <> '' AND m.fingerprint = a.fingerprint
		RETURNING m.namespace, m.id`, model, dims)
	if err != nil {
		return nil, fmt.Errorf("postgres: restore vectors: %w", err)
	}
	var refs []store.MemoryRef
	for rows.Next() {
		var r store.MemoryRef
		if err := rows.Scan(&r.Namespace, &r.ID); err != nil {
			rows.Close()
			return nil, err
		}
		refs = append(refs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: restore vectors: %w", err)
	}
	if len(refs) > 0 {
		ids := make([]string, len(refs))
		for i, r := range refs {
			ids[i] = r.ID
		}
		if _, err := tx.Exec(ctx, `DELETE FROM memory_chunks WHERE memory_id = ANY($1)`, ids); err != nil {
			return nil, fmt.Errorf("postgres: drop chunks of restored memories: %w", err)
		}
	}
	return refs, tx.Commit(ctx)
}

// ListVectorSets returns the kept sets.
func (s *Store) ListVectorSets(ctx context.Context) ([]store.VectorSet, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT model, dims, count(*), max(archived_at) FROM vector_archive
		 GROUP BY model, dims ORDER BY model, dims`)
	if err != nil {
		return nil, fmt.Errorf("postgres: list vector sets: %w", err)
	}
	defer rows.Close()
	var out []store.VectorSet
	for rows.Next() {
		var v store.VectorSet
		if err := rows.Scan(&v.Model, &v.Dims, &v.Rows, &v.ArchivedAt); err != nil {
			return nil, err
		}
		v.ArchivedAt = v.ArchivedAt.UTC()
		out = append(out, v)
	}
	return out, rows.Err()
}

// DropVectorSet deletes the set for (model, dims).
func (s *Store) DropVectorSet(ctx context.Context, model string, dims int) (int, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM vector_archive WHERE model=$1 AND dims=$2`, model, dims)
	if err != nil {
		return 0, fmt.Errorf("postgres: drop vector set: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// vectorSwitchLock is the advisory lock key held for a vector switch.
const vectorSwitchLock = 0x6d656d696e690001

// LockVectorSwitch takes a session advisory lock on a dedicated connection, so
// two replicas starting together cannot both switch.
func (s *Store) LockVectorSwitch(ctx context.Context) (func(), error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, int64(vectorSwitchLock)); err != nil {
		conn.Release()
		return nil, fmt.Errorf("postgres: lock vector switch: %w", err)
	}
	return func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, int64(vectorSwitchLock))
		conn.Release()
	}, nil
}
