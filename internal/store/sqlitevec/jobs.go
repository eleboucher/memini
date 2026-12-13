package sqlitevec

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// Durable job queue on sqlite (see store.JobStore). It follows the repair
// queue: one-statement claims with next_run_at as the lease, and caller-given
// instants for every other transition. created_at and updated_at are
// bookkeeping from the wall clock.

var _ store.JobStore = (*Store)(nil)

// insertJobTx inserts one job, pending and due immediately, unless (kind, key)
// exists or the job names a memory that is not in its namespace. The EXISTS
// guard turns a memory deleted before the enqueue into a skipped job rather
// than a foreign-key error. The SELECT's WHERE also keeps sqlite from parsing
// ON CONFLICT as a join constraint. Reports whether a row was inserted.
func insertJobTx(ctx context.Context, tx *sql.Tx, j store.Job, now time.Time) (bool, error) {
	payload := string(j.Payload)
	if payload == "" {
		payload = "{}"
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO memory_jobs (kind, dedup_key, namespace, memory_id, payload, next_run_at, created_at, updated_at)
		SELECT ?, ?, ?, NULLIF(?, ''), ?, 0, ?, ?
		 WHERE ? = '' OR EXISTS (SELECT 1 FROM memories WHERE id = ? AND namespace = ?)
		ON CONFLICT (kind, dedup_key) DO UPDATE
		   SET namespace = excluded.namespace, memory_id = excluded.memory_id, payload = excluded.payload,
		       state = 'pending', attempts = 0, rearms = 0, next_run_at = 0, last_error = '',
		       updated_at = excluded.updated_at
		 WHERE memory_jobs.state = 'dead'`,
		string(j.Kind), j.Key, j.Namespace, j.MemoryID, payload, ms(now), ms(now),
		j.MemoryID, j.MemoryID, j.Namespace)
	if err != nil {
		return false, fmt.Errorf("sqlitevec: enqueue job %s/%s: %w", j.Kind, j.Key, err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// enqueueSpecsTx inserts the jobs a memory carries into Upsert's transaction.
func enqueueSpecsTx(ctx context.Context, tx *sql.Tx, m *memory.Memory) error {
	now := time.Now()
	for _, spec := range m.Jobs {
		j := store.Job{Kind: store.JobKind(spec.Kind), Key: spec.Key, Namespace: m.Namespace, Payload: spec.Payload}
		if !spec.Batch {
			j.MemoryID = m.ID
		}
		if _, err := insertJobTx(ctx, tx, j, now); err != nil {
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now()
	var n int64
	for _, j := range jobs {
		ok, err := insertJobTx(ctx, tx, j, now)
		if err != nil {
			return 0, err
		}
		if ok {
			n++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// ClaimJobs implements store.JobStore. The UPDATE ... WHERE id IN (SELECT ...
// LIMIT n) RETURNING form is exclusive on sqlite for the reasons given on
// ClaimRepairs, and the cursor is drained fully for the same reason: the
// UPDATE has applied before the first row is read. RETURNING order is
// arbitrary, so the batch is returned in id order.
func (s *Store) ClaimJobs(ctx context.Context, kind store.JobKind, now time.Time,
	lease time.Duration, limit int) ([]store.Job, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		UPDATE memory_jobs
		   SET attempts = attempts + 1,
		       claims = claims + 1,
		       next_run_at = ?,
		       updated_at = ?
		 WHERE id IN (
		     SELECT id FROM memory_jobs
		      WHERE kind = ? AND state = 'pending' AND next_run_at <= ?
		      ORDER BY next_run_at, id
		      LIMIT ?)
		RETURNING id, kind, dedup_key, namespace, COALESCE(memory_id, ''), payload, state,
		          attempts, rearms, claims, last_error`,
		ms(now.Add(lease)), ms(now), string(kind), ms(now), limit)
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: claim jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []store.Job
	for rows.Next() {
		var j store.Job
		var k, st, payload string
		if err := rows.Scan(&j.ID, &k, &j.Key, &j.Namespace, &j.MemoryID, &payload, &st,
			&j.Attempts, &j.Rearms, &j.Claim, &j.LastError); err != nil {
			return nil, fmt.Errorf("sqlitevec: claim jobs: scan: %w", err)
		}
		j.Kind, j.State, j.Payload = store.JobKind(k), store.JobState(st), []byte(payload)
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlitevec: claim jobs: %w", err)
	}
	slices.SortFunc(out, func(a, b store.Job) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// claimedWrite runs a claim-scoped statement whose last two placeholders are
// the job id and the claim token, and reports whether the claim still owned
// the job.
func (s *Store) claimedWrite(ctx context.Context, op, q string, args ...any) (bool, error) {
	res, err := s.db.ExecContext(ctx, q+` WHERE id = ? AND claims = ? AND state = 'pending'`, args...)
	if err != nil {
		return false, fmt.Errorf("sqlitevec: %s: %w", op, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// SaveJobPayload implements store.JobStore.
func (s *Store) SaveJobPayload(ctx context.Context, id, claim int64, payload []byte) (bool, error) {
	p := string(payload)
	if p == "" {
		p = "{}"
	}
	return s.claimedWrite(ctx, "save job payload",
		`UPDATE memory_jobs SET payload = ?, updated_at = ?`, p, ms(time.Now()), id, claim)
}

// CompleteJob implements store.JobStore.
func (s *Store) CompleteJob(ctx context.Context, id, claim int64) (bool, error) {
	return s.claimedWrite(ctx, "complete job", `DELETE FROM memory_jobs`, id, claim)
}

// FailJob implements store.JobStore. Attempts are not touched: they were
// charged at claim time, so a crashed run and a failed run cost the same.
func (s *Store) FailJob(ctx context.Context, id, claim int64, lastErr string, nextRunAt time.Time) (bool, error) {
	return s.claimedWrite(ctx, "fail job",
		`UPDATE memory_jobs SET next_run_at = ?, last_error = ?, updated_at = ?`,
		ms(nextRunAt), truncErr(lastErr), ms(time.Now()), id, claim)
}

// ParkJob implements store.JobStore. The park instant goes in next_run_at,
// which RearmJobs compares against; a failed job is never claimable, so the
// column is free to mean "parked at".
func (s *Store) ParkJob(ctx context.Context, id, claim int64, lastErr string, now time.Time) (bool, error) {
	return s.claimedWrite(ctx, "park job",
		`UPDATE memory_jobs SET state = 'failed', next_run_at = ?, last_error = ?, updated_at = ?`,
		ms(now), truncErr(lastErr), ms(time.Now()), id, claim)
}

// MarkJobDead implements store.JobStore.
func (s *Store) MarkJobDead(ctx context.Context, id, claim int64, lastErr string, now time.Time) (bool, error) {
	return s.claimedWrite(ctx, "mark job dead",
		`UPDATE memory_jobs SET state = 'dead', next_run_at = ?, last_error = ?, updated_at = ?`,
		ms(now), truncErr(lastErr), ms(time.Now()), id, claim)
}

// RearmJobs implements store.JobStore.
func (s *Store) RearmJobs(ctx context.Context, failedBefore, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE memory_jobs
		   SET state = 'pending', attempts = 0, rearms = rearms + 1, next_run_at = ?, updated_at = ?
		 WHERE state = 'failed' AND next_run_at <= ?`,
		ms(now), ms(time.Now()), ms(failedBefore))
	if err != nil {
		return 0, fmt.Errorf("sqlitevec: rearm jobs: %w", err)
	}
	return res.RowsAffected()
}

// PurgeDeadJobs implements store.JobStore.
func (s *Store) PurgeDeadJobs(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM memory_jobs WHERE state = 'dead' AND updated_at < ?`, ms(before))
	if err != nil {
		return 0, fmt.Errorf("sqlitevec: purge dead jobs: %w", err)
	}
	return res.RowsAffected()
}

// JobExists implements store.JobStore.
func (s *Store) JobExists(ctx context.Context, kind store.JobKind, key string) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM memory_jobs WHERE kind = ? AND dedup_key = ?)`,
		string(kind), key).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("sqlitevec: job exists: %w", err)
	}
	return ok, nil
}

// JobStats implements store.JobStore.
func (s *Store) JobStats(ctx context.Context) ([]store.JobStat, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT j.kind, j.state, COUNT(*), MIN(j.created_at),
		       (SELECT l.last_error FROM memory_jobs l
		         WHERE l.kind = j.kind AND l.state = j.state
		         ORDER BY l.updated_at DESC, l.id DESC LIMIT 1)
		  FROM memory_jobs j
		 GROUP BY j.kind, j.state
		 ORDER BY j.kind, j.state`)
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: job stats: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []store.JobStat
	for rows.Next() {
		var st store.JobStat
		var kind, state string
		var oldest int64
		if err := rows.Scan(&kind, &state, &st.Count, &oldest, &st.LastError); err != nil {
			return nil, fmt.Errorf("sqlitevec: job stats: scan: %w", err)
		}
		st.Kind, st.State, st.OldestAt = store.JobKind(kind), store.JobState(state), fromMs(oldest)
		out = append(out, st)
	}
	return out, rows.Err()
}
