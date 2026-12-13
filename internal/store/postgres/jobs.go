package postgres

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// Durable job queue on postgres (see store.JobStore). It follows the repair
// queue: the claim lease is computed by the database clock (now() in SQL), so
// replicas agree on when a job is due again, and the now parameter of
// ClaimJobs is ignored. Every other instant is the caller's, written as given.

var _ store.JobStore = (*Store)(nil)

// insertJobTx inserts one job, pending and due now, unless (kind, key) exists
// or the job names a memory that is not in its namespace. The EXISTS guard
// turns a memory deleted before the enqueue into a skipped job rather than a
// foreign-key error. Reports whether a row was inserted.
func insertJobTx(ctx context.Context, tx pgx.Tx, j store.Job) (bool, error) {
	payload := string(j.Payload)
	if payload == "" {
		payload = "{}"
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO memory_jobs (kind, dedup_key, namespace, memory_id, payload)
		SELECT $1, $2, $3, NULLIF($4, ''), $5::jsonb
		 WHERE $4 = '' OR EXISTS (SELECT 1 FROM memories WHERE id = $4 AND namespace = $3)
		ON CONFLICT (kind, dedup_key) DO UPDATE
		   SET namespace = excluded.namespace, memory_id = excluded.memory_id, payload = excluded.payload,
		       state = 'pending', attempts = 0, rearms = 0, next_run_at = now(), last_error = '',
		       updated_at = now()
		 WHERE memory_jobs.state = 'dead'`,
		string(j.Kind), j.Key, j.Namespace, j.MemoryID, payload)
	if err != nil {
		return false, fmt.Errorf("postgres: enqueue job %s/%s: %w", j.Kind, j.Key, err)
	}
	return tag.RowsAffected() > 0, nil
}

// enqueueSpecsTx inserts the jobs a memory carries into Upsert's transaction.
func enqueueSpecsTx(ctx context.Context, tx pgx.Tx, m *memory.Memory) error {
	for _, spec := range m.Jobs {
		j := store.Job{Kind: store.JobKind(spec.Kind), Key: spec.Key, Namespace: m.Namespace, Payload: spec.Payload}
		if !spec.Batch {
			j.MemoryID = m.ID
		}
		if _, err := insertJobTx(ctx, tx, j); err != nil {
			return err
		}
	}
	return nil
}

// EnqueueJobs implements store.JobStore.
func (s *Store) EnqueueJobs(ctx context.Context, jobs []store.Job) (int64, error) {
	if len(jobs) == 0 {
		return 0, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var n int64
	for _, j := range jobs {
		ok, err := insertJobTx(ctx, tx, j)
		if err != nil {
			return 0, err
		}
		if ok {
			n++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return n, nil
}

// ClaimJobs implements store.JobStore. FOR UPDATE SKIP LOCKED lets concurrent
// claimants take disjoint rows without blocking each other. RETURNING order
// is arbitrary, so the batch is returned in id order.
func (s *Store) ClaimJobs(ctx context.Context, kind store.JobKind, _ time.Time,
	lease time.Duration, limit int) ([]store.Job, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		WITH claimed AS (
		    SELECT id FROM memory_jobs
		     WHERE kind = $1 AND state = 'pending' AND next_run_at <= now()
		     ORDER BY next_run_at, id
		     LIMIT $2
		     FOR UPDATE SKIP LOCKED)
		UPDATE memory_jobs j
		   SET attempts = j.attempts + 1,
		       claims = j.claims + 1,
		       next_run_at = now() + $3::interval,
		       updated_at = now()
		  FROM claimed
		 WHERE j.id = claimed.id
		RETURNING j.id, j.kind, j.dedup_key, j.namespace, COALESCE(j.memory_id, ''), j.payload::text,
		          j.state, j.attempts, j.rearms, j.claims, j.last_error`,
		string(kind), limit, lease)
	if err != nil {
		return nil, fmt.Errorf("postgres: claim jobs: %w", err)
	}
	defer rows.Close()
	var out []store.Job
	for rows.Next() {
		var j store.Job
		var k, st, payload string
		if err := rows.Scan(&j.ID, &k, &j.Key, &j.Namespace, &j.MemoryID, &payload, &st,
			&j.Attempts, &j.Rearms, &j.Claim, &j.LastError); err != nil {
			return nil, fmt.Errorf("postgres: claim jobs: scan: %w", err)
		}
		j.Kind, j.State, j.Payload = store.JobKind(k), store.JobState(st), []byte(payload)
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: claim jobs: %w", err)
	}
	slices.SortFunc(out, func(a, b store.Job) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// claimedWrite runs a claim-scoped statement whose placeholders $1 and $2 are
// the job id and the claim token, and reports whether the claim still owned
// the job.
func (s *Store) claimedWrite(ctx context.Context, op, q string, args ...any) (bool, error) {
	tag, err := s.pool.Exec(ctx, q+` WHERE id = $1 AND claims = $2 AND state = 'pending'`, args...)
	if err != nil {
		return false, fmt.Errorf("postgres: %s: %w", op, err)
	}
	return tag.RowsAffected() > 0, nil
}

// SaveJobPayload implements store.JobStore.
func (s *Store) SaveJobPayload(ctx context.Context, id, claim int64, payload []byte) (bool, error) {
	p := string(payload)
	if p == "" {
		p = "{}"
	}
	return s.claimedWrite(ctx, "save job payload",
		`UPDATE memory_jobs SET payload = $3::jsonb, updated_at = now()`, id, claim, p)
}

// CompleteJob implements store.JobStore.
func (s *Store) CompleteJob(ctx context.Context, id, claim int64) (bool, error) {
	return s.claimedWrite(ctx, "complete job", `DELETE FROM memory_jobs`, id, claim)
}

// FailJob implements store.JobStore. Attempts are not touched: they were
// charged at claim time, so a crashed run and a failed run cost the same.
func (s *Store) FailJob(ctx context.Context, id, claim int64, lastErr string, nextRunAt time.Time) (bool, error) {
	return s.claimedWrite(ctx, "fail job",
		`UPDATE memory_jobs SET next_run_at = $3, last_error = $4, updated_at = now()`,
		id, claim, nextRunAt.UTC(), truncErr(lastErr))
}

// ParkJob implements store.JobStore. The park instant goes in next_run_at,
// which RearmJobs compares against; a failed job is never claimable, so the
// column is free to mean "parked at".
func (s *Store) ParkJob(ctx context.Context, id, claim int64, lastErr string, now time.Time) (bool, error) {
	return s.claimedWrite(ctx, "park job",
		`UPDATE memory_jobs SET state = 'failed', next_run_at = $3, last_error = $4, updated_at = now()`,
		id, claim, now.UTC(), truncErr(lastErr))
}

// MarkJobDead implements store.JobStore.
func (s *Store) MarkJobDead(ctx context.Context, id, claim int64, lastErr string, now time.Time) (bool, error) {
	return s.claimedWrite(ctx, "mark job dead",
		`UPDATE memory_jobs SET state = 'dead', next_run_at = $3, last_error = $4, updated_at = now()`,
		id, claim, now.UTC(), truncErr(lastErr))
}

// RearmJobs implements store.JobStore.
func (s *Store) RearmJobs(ctx context.Context, failedBefore, now time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE memory_jobs
		   SET state = 'pending', attempts = 0, rearms = rearms + 1, next_run_at = $1, updated_at = now()
		 WHERE state = 'failed' AND next_run_at <= $2`,
		now.UTC(), failedBefore.UTC())
	if err != nil {
		return 0, fmt.Errorf("postgres: rearm jobs: %w", err)
	}
	return tag.RowsAffected(), nil
}

// PurgeDeadJobs implements store.JobStore.
func (s *Store) PurgeDeadJobs(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM memory_jobs WHERE state = 'dead' AND updated_at < $1`, before.UTC())
	if err != nil {
		return 0, fmt.Errorf("postgres: purge dead jobs: %w", err)
	}
	return tag.RowsAffected(), nil
}

// JobExists implements store.JobStore.
func (s *Store) JobExists(ctx context.Context, kind store.JobKind, key string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM memory_jobs WHERE kind = $1 AND dedup_key = $2)`,
		string(kind), key).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("postgres: job exists: %w", err)
	}
	return ok, nil
}

// JobStats implements store.JobStore.
func (s *Store) JobStats(ctx context.Context) ([]store.JobStat, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT j.kind, j.state, COUNT(*), MIN(j.created_at),
		       (SELECT l.last_error FROM memory_jobs l
		         WHERE l.kind = j.kind AND l.state = j.state
		         ORDER BY l.updated_at DESC, l.id DESC LIMIT 1)
		  FROM memory_jobs j
		 GROUP BY j.kind, j.state
		 ORDER BY j.kind, j.state`)
	if err != nil {
		return nil, fmt.Errorf("postgres: job stats: %w", err)
	}
	defer rows.Close()
	var out []store.JobStat
	for rows.Next() {
		var st store.JobStat
		var kind, state string
		var oldest time.Time
		if err := rows.Scan(&kind, &state, &st.Count, &oldest, &st.LastError); err != nil {
			return nil, fmt.Errorf("postgres: job stats: scan: %w", err)
		}
		st.Kind, st.State, st.OldestAt = store.JobKind(kind), store.JobState(state), oldest.UTC()
		out = append(out, st)
	}
	return out, rows.Err()
}
