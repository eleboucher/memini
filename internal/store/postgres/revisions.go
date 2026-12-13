package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

var _ store.RevisionStore = (*Store)(nil)

// SetRevisionCap sets how many revisions per memory a write keeps; n <= 0
// disables the in-write cap (retention pruning still applies). Safe to call
// while writes are running.
func (s *Store) SetRevisionCap(n int) { s.revisionCap.Store(int64(n)) }

// captureRevision snapshots the stored row id into memory_revisions, before the
// caller's upsert rewrites it, inside the caller's transaction. The copy is
// made in SQL so no column travels through Go. seq is MAX+1 for the memory;
// Upsert's SELECT ... FOR UPDATE on the memory serialises two writers of it,
// so they cannot both read the same MAX. A zero cause time takes the
// database's clock, as every other server-stamped time here does.
func (s *Store) captureRevision(ctx context.Context, tx pgx.Tx, id string) error {
	c, _ := store.RevisionCauseFrom(ctx)
	if c.Cause == "" {
		c.Cause = store.RevisionWrite
	}
	var at *time.Time
	if !c.At.IsZero() {
		at = &c.At
	}
	var seq int64
	err := tx.QueryRow(ctx, `INSERT INTO memory_revisions
		(memory_id, seq, content, summary, tags, importance, confidence, authorship, citations,
		 validation_state, validated_at, changed_at, actor, actor_kind, cause, reason)
		SELECT id, (SELECT COALESCE(MAX(seq), 0) + 1 FROM memory_revisions WHERE memory_id = $1),
		       content, summary, tags, importance, confidence, authorship, citations,
		       validation_state, validated_at, COALESCE($2::timestamptz, now()), $3, $4, $5, $6
		  FROM memories WHERE id = $1
		RETURNING seq`,
		id, at, c.Actor, c.ActorKind, c.Cause, c.Reason).Scan(&seq)
	if err != nil {
		return fmt.Errorf("postgres: capture revision: %w", err)
	}
	if limit := s.revisionCap.Load(); limit > 0 {
		if _, err := tx.Exec(ctx,
			`DELETE FROM memory_revisions WHERE memory_id = $1 AND seq <= $2`, id, seq-limit); err != nil {
			return fmt.Errorf("postgres: cap revisions: %w", err)
		}
	}
	return nil
}

const revisionColumns = `r.memory_id, r.seq, r.content, r.summary, r.tags, r.importance, r.confidence,
	r.authorship, r.citations, r.validation_state, r.validated_at, r.changed_at,
	r.actor, r.actor_kind, r.cause, r.reason`

// ListRevisions implements store.RevisionStore.
func (s *Store) ListRevisions(ctx context.Context, namespace, id string, limit int) ([]store.Revision, error) {
	var lim *int
	if limit > 0 {
		lim = &limit // NULL is no limit
	}
	rows, err := s.pool.Query(ctx, `SELECT `+revisionColumns+`
		FROM memory_revisions r JOIN memories m ON m.id = r.memory_id
		WHERE m.id = $1 AND m.namespace = $2
		ORDER BY r.seq DESC LIMIT $3`, id, namespace, lim)
	if err != nil {
		return nil, fmt.Errorf("postgres: list revisions: %w", err)
	}
	defer rows.Close()
	out := []store.Revision{}
	for rows.Next() {
		r, err := scanRevision(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// GetRevision implements store.RevisionStore.
func (s *Store) GetRevision(ctx context.Context, namespace, id string, seq int64) (*store.Revision, error) {
	r, err := scanRevision(s.pool.QueryRow(ctx, `SELECT `+revisionColumns+`
		FROM memory_revisions r JOIN memories m ON m.id = r.memory_id
		WHERE m.id = $1 AND m.namespace = $2 AND r.seq = $3`, id, namespace, seq))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	return r, err
}

// PruneRevisions implements store.RevisionStore.
func (s *Store) PruneRevisions(ctx context.Context, olderThan time.Time, maxPerMemory int) (int64, error) {
	var n int64
	if !olderThan.IsZero() {
		tag, err := s.pool.Exec(ctx, `DELETE FROM memory_revisions WHERE changed_at < $1
			AND seq < (SELECT MAX(r.seq) FROM memory_revisions r WHERE r.memory_id = memory_revisions.memory_id)`,
			olderThan)
		if err != nil {
			return n, fmt.Errorf("postgres: prune revisions by age: %w", err)
		}
		n += tag.RowsAffected()
	}
	if maxPerMemory > 0 {
		tag, err := s.pool.Exec(ctx, `DELETE FROM memory_revisions WHERE id IN (
			SELECT id FROM (SELECT id, ROW_NUMBER() OVER (PARTITION BY memory_id ORDER BY seq DESC) AS rn
			                  FROM memory_revisions) ranked
			 WHERE rn > $1)`, maxPerMemory)
		if err != nil {
			return n, fmt.Errorf("postgres: prune revisions by count: %w", err)
		}
		n += tag.RowsAffected()
	}
	return n, nil
}

func scanRevision(sc rowScanner) (*store.Revision, error) {
	var (
		r                    store.Revision
		citesBytes           []byte
		authorship, valState string
		confidence           sql.NullFloat64
		validatedAt          sql.NullTime
	)
	if err := sc.Scan(&r.MemoryID, &r.Seq, &r.Content, &r.Summary, &r.Tags, &r.Importance, &confidence,
		&authorship, &citesBytes, &valState, &validatedAt, &r.ChangedAt,
		&r.Actor, &r.ActorKind, &r.Cause, &r.Reason); err != nil {
		return nil, err
	}
	var err error
	if r.Citations, err = decodeCitations(citesBytes); err != nil {
		return nil, err
	}
	if confidence.Valid {
		v := confidence.Float64
		r.Confidence = &v
	}
	r.Authorship = memory.Authorship(authorship)
	r.Validation = memory.ValidationState(valState)
	if validatedAt.Valid {
		t := validatedAt.Time.UTC()
		r.ValidatedAt = &t
	}
	r.ChangedAt = r.ChangedAt.UTC()
	return &r, nil
}
