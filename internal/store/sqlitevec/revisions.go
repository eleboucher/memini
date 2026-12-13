package sqlitevec

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

var _ store.RevisionStore = (*Store)(nil)

// SetRevisionCap sets how many revisions per memory a write keeps; n <= 0
// disables the in-write cap (retention pruning still applies). Safe to call
// while writes are running.
func (s *Store) SetRevisionCap(n int) { s.revisionCap.Store(int64(n)) }

// captureTextChange captures the stored row as a revision when m changes its
// content or summary. Byte comparison, not the fingerprint: the fingerprint is
// over normalised content and would miss a whitespace or case edit.
func (s *Store) captureTextChange(ctx context.Context, tx *sql.Tx, m *memory.Memory, oldContent, oldSummary string) error {
	if oldContent == m.Content && oldSummary == m.Summary {
		return nil
	}
	return s.captureRevision(ctx, tx, m.ID)
}

// captureRevision snapshots the stored row id into memory_revisions, before the
// caller's UPDATE rewrites it, inside the caller's transaction. The copy is
// made in SQL so no column travels through Go. seq is MAX+1 for the memory;
// the transaction holds SQLite's write lock, so two writers cannot both read
// the same MAX.
func (s *Store) captureRevision(ctx context.Context, tx *sql.Tx, id string) error {
	c, _ := store.RevisionCauseFrom(ctx)
	if c.Cause == "" {
		c.Cause = store.RevisionWrite
	}
	at := c.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	var seq int64
	err := tx.QueryRowContext(ctx, `INSERT INTO memory_revisions
		(memory_id, seq, content, summary, tags, importance, confidence, authorship, citations,
		 validation_state, validated_at, changed_at, actor, actor_kind, cause, reason)
		SELECT id, (SELECT COALESCE(MAX(seq), 0) + 1 FROM memory_revisions WHERE memory_id = ?1),
		       content, summary, tags, importance, confidence, authorship, citations,
		       validation_state, validated_at, ?2, ?3, ?4, ?5, ?6
		  FROM memories WHERE id = ?1
		RETURNING seq`,
		id, ms(at), c.Actor, c.ActorKind, c.Cause, c.Reason).Scan(&seq)
	if err != nil {
		return fmt.Errorf("sqlitevec: capture revision: %w", err)
	}
	if limit := s.revisionCap.Load(); limit > 0 {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM memory_revisions WHERE memory_id = ? AND seq <= ?`, id, seq-limit); err != nil {
			return fmt.Errorf("sqlitevec: cap revisions: %w", err)
		}
	}
	return nil
}

const revisionColumns = `r.memory_id, r.seq, r.content, r.summary, r.tags, r.importance, r.confidence,
	r.authorship, r.citations, r.validation_state, r.validated_at, r.changed_at,
	r.actor, r.actor_kind, r.cause, r.reason`

// ListRevisions implements store.RevisionStore.
func (s *Store) ListRevisions(ctx context.Context, namespace, id string, limit int) ([]store.Revision, error) {
	if limit <= 0 {
		limit = -1 // SQLite: no limit
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+revisionColumns+`
		FROM memory_revisions r JOIN memories m ON m.id = r.memory_id
		WHERE m.id = ? AND m.namespace = ?
		ORDER BY r.seq DESC LIMIT ?`, id, namespace, limit)
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: list revisions: %w", err)
	}
	defer func() { _ = rows.Close() }()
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
	r, err := scanRevision(s.db.QueryRowContext(ctx, `SELECT `+revisionColumns+`
		FROM memory_revisions r JOIN memories m ON m.id = r.memory_id
		WHERE m.id = ? AND m.namespace = ? AND r.seq = ?`, id, namespace, seq))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	return r, err
}

// PruneRevisions implements store.RevisionStore.
func (s *Store) PruneRevisions(ctx context.Context, olderThan time.Time, maxPerMemory int) (int64, error) {
	var n int64
	if !olderThan.IsZero() {
		res, err := s.db.ExecContext(ctx, `DELETE FROM memory_revisions WHERE changed_at < ?
			AND seq < (SELECT MAX(r.seq) FROM memory_revisions r WHERE r.memory_id = memory_revisions.memory_id)`,
			ms(olderThan))
		if err != nil {
			return n, fmt.Errorf("sqlitevec: prune revisions by age: %w", err)
		}
		k, _ := res.RowsAffected()
		n += k
	}
	if maxPerMemory > 0 {
		res, err := s.db.ExecContext(ctx, `DELETE FROM memory_revisions WHERE id IN (
			SELECT id FROM (SELECT id, ROW_NUMBER() OVER (PARTITION BY memory_id ORDER BY seq DESC) AS rn
			                  FROM memory_revisions)
			 WHERE rn > ?)`, maxPerMemory)
		if err != nil {
			return n, fmt.Errorf("sqlitevec: prune revisions by count: %w", err)
		}
		k, _ := res.RowsAffected()
		n += k
	}
	return n, nil
}

func scanRevision(sc scanner) (*store.Revision, error) {
	var (
		r                    store.Revision
		tagsJSON, citesJSON  string
		authorship, valState string
		confidence           sql.NullFloat64
		validatedAt          sql.NullInt64
		changedAt            int64
	)
	if err := sc.Scan(&r.MemoryID, &r.Seq, &r.Content, &r.Summary, &tagsJSON, &r.Importance, &confidence,
		&authorship, &citesJSON, &valState, &validatedAt, &changedAt,
		&r.Actor, &r.ActorKind, &r.Cause, &r.Reason); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(tagsJSON), &r.Tags); err != nil {
		return nil, fmt.Errorf("sqlitevec: decode revision tags: %w", err)
	}
	var err error
	if r.Citations, err = decodeCitations(citesJSON); err != nil {
		return nil, err
	}
	if confidence.Valid {
		v := confidence.Float64
		r.Confidence = &v
	}
	r.Authorship = memory.Authorship(authorship)
	r.Validation = memory.ValidationState(valState)
	if validatedAt.Valid {
		t := fromMs(validatedAt.Int64)
		r.ValidatedAt = &t
	}
	r.ChangedAt = fromMs(changedAt)
	return &r, nil
}
