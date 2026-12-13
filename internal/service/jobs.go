package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// The durable job worker.
//
// Background work that calls an LLM is a row in memory_jobs rather than an
// entry on an in-memory channel, so a restart or a full queue loses nothing.
// A consolidation job commits in the same transaction as the memory it
// consolidates. The worker claims jobs with a lease, runs each one, and
// records the outcome against the claim that ran it: a lease that ran out
// means a second claim may run the same job, so every handler re-checks the
// rows it acts on and a repeat is harmless.

const (
	jobBatch = 4
	// jobLeaseTTL must exceed a whole batch (jobBatch * promoteBatchTimeout is
	// 6m) and MEMINI_LLM_TIMEOUT's 120s default, or a slow batch can be
	// claimed twice (pinned by TestJobLeaseCoversBatch).
	jobLeaseTTL    = 15 * time.Minute
	jobMaxAttempts = 5 // per rearm cycle
	jobMaxRearms   = 3 // then dead
	jobRearmAfter  = time.Hour
	// jobDeadRetention is how long a dead job is kept for inspection. Until
	// then its payload text stays in memory_jobs, and a dead promote job keeps
	// its sources from being promoted again.
	jobDeadRetention = 30 * 24 * time.Hour
	// jobPollFallback is the worker's poll interval when it is given a
	// non-positive one: disabling the repair worker must not silently stop
	// consolidation.
	jobPollFallback = 5 * time.Second
	// jobSweepFallback is the sweeper's interval when it is given a
	// non-positive one. MEMINI_BACKFILL_INTERVAL=0 turns the repair sweeper
	// off, but parked jobs must still be rearmed and, in the end, retired.
	jobSweepFallback = time.Minute
	// jobBackoffMax is the upper bound of jobBackoff.
	jobBackoffMax = repairBackoffBase + repairBackoffCap
)

// consolidatePayload is a consolidation job's payload. A job runs with no
// request context, so it carries who wrote the memory and with what
// authorship at write time.
type consolidatePayload struct {
	Actor      string            `json:"actor"`
	ActorKind  string            `json:"actor_kind"`
	Authorship memory.Authorship `json:"authorship"`
}

// jobBackoff is repairBackoff with a floor: repairBackoffBase +
// repairBackoff(attempts), so always in (repairBackoffBase, jobBackoffMax].
// repairBackoff alone is full jitter and can return a few nanoseconds, which
// SQLite's millisecond columns round to "due now"; a failed job would then be
// re-run inside the DrainJobs call that failed it.
func jobBackoff(attempts int) time.Duration {
	return repairBackoffBase + repairBackoff(attempts)
}

// jobSweepInterval is the sweeper's effective interval.
func jobSweepInterval(interval time.Duration) time.Duration {
	if interval <= 0 {
		return jobSweepFallback
	}
	return interval
}

// jobTimeout bounds one job of kind end to end.
func jobTimeout(kind store.JobKind) time.Duration {
	if kind == store.JobPromote {
		return promoteBatchTimeout
	}
	return consolidateJobTimeout
}

// jobStore returns the durable job queue when the backing store provides one.
func (s *Service) jobStore() (store.JobStore, bool) {
	js, ok := s.store.(store.JobStore)
	return js, ok
}

// jobKindRunnable reports whether this process can run jobs of kind. A
// consolidation job needs a consolidator; without one it stays queued, so a
// deployment without an LLM never claims, fails or retires one. A promotion
// job always runs: without a distiller it takes the heuristic path.
func (s *Service) jobKindRunnable(kind store.JobKind) bool {
	switch kind {
	case store.JobConsolidate:
		return s.consolidator != nil && s.consolidateMode != ConsolidateOff
	case store.JobPromote:
		return true
	default:
		return false
	}
}

// runnableJobKinds lists the kinds the worker claims, in the order it drains
// them.
func (s *Service) runnableJobKinds() []store.JobKind {
	var kinds []store.JobKind
	for _, k := range []store.JobKind{store.JobConsolidate, store.JobPromote} {
		if s.jobKindRunnable(k) {
			kinds = append(kinds, k)
		}
	}
	return kinds
}

// kickJobs wakes RunJobWorker without blocking. Edge-triggered like
// kickRepair: the work is a committed row, so a dropped wake loses nothing.
func (s *Service) kickJobs() {
	if s.jobKick == nil {
		return
	}
	select {
	case s.jobKick <- struct{}{}:
	default:
	}
}

// attachConsolidateJob puts a consolidate JobSpec on m when consolidate is
// true, the mode is async and the store has a JobStore, so the job commits
// with the row. Otherwise it does nothing.
func (s *Service) attachConsolidateJob(ctx context.Context, m *memory.Memory, consolidate bool) {
	if !consolidate || s.consolidateMode != ConsolidateAsync {
		return
	}
	if _, ok := s.jobStore(); !ok {
		return
	}
	a := actorFromContext(ctx)
	payload, err := json.Marshal(consolidatePayload{Actor: a.name, ActorKind: a.kind, Authorship: m.Authorship})
	if err != nil {
		// A struct of strings always marshals.
		slog.WarnContext(ctx, "consolidate: encoding the job payload failed", "id", m.ID, "err", err)
		return
	}
	m.Jobs = append(m.Jobs, memory.JobSpec{Kind: string(store.JobConsolidate), Key: m.ID, Payload: payload})
}

// enqueueConsolidateJob queues a stored memory for consolidation on the job
// table, for a caller with no write to ride on. It reports whether the store
// has a JobStore and the mode is async; false means the caller falls back to
// enqueueConsolidate.
func (s *Service) enqueueConsolidateJob(ctx context.Context, m *memory.Memory) (bool, error) {
	js, ok := s.jobStore()
	if !ok || s.consolidateMode != ConsolidateAsync {
		return false, nil
	}
	payload, err := json.Marshal(consolidatePayload{ActorKind: "system", Authorship: m.Authorship})
	if err != nil {
		return true, err
	}
	if _, err := js.EnqueueJobs(ctx, []store.Job{{
		Kind: store.JobConsolidate, Key: m.ID, Namespace: m.Namespace, MemoryID: m.ID, Payload: payload,
	}}); err != nil {
		return true, err
	}
	s.kickJobs()
	return true, nil
}

// RunJobWorker claims and runs durable jobs until ctx is cancelled. A no-op
// without a JobStore. interval <= 0 selects jobPollFallback: disabling the
// repair worker must not silently stop consolidation. Call once, typically in
// its own goroutine.
func (s *Service) RunJobWorker(ctx context.Context, interval time.Duration) {
	js, ok := s.jobStore()
	if !ok {
		return
	}
	if interval <= 0 {
		interval = jobPollFallback
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		for _, kind := range s.runnableJobKinds() {
			s.drainJobsLogged(ctx, js, kind)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.jobKick:
		}
	}
}

// drainJobsLogged is the worker's batch driver: DrainJobs's walk, logging
// instead of returning errors, since a poll tick has nobody to report to.
func (s *Service) drainJobsLogged(ctx context.Context, js store.JobStore, kind store.JobKind) {
	for {
		n, _, err := s.runJobBatch(ctx, js, kind)
		if err != nil {
			slog.WarnContext(ctx, "jobs: claiming work failed, retrying next tick", "kind", string(kind), "err", err)
			return
		}
		if n < jobBatch || ctx.Err() != nil {
			return
		}
	}
}

// DrainJobs runs batches of kind until none is due and returns the number of
// jobs run. A no-op without a JobStore or for a kind this process cannot run.
func (s *Service) DrainJobs(ctx context.Context, kind store.JobKind) (int, error) {
	ran, _, err := s.drainJobs(ctx, kind)
	return ran, err
}

// drainJobs is DrainJobs, also returning the facts the jobs wrote (promotion
// only), counting jobs that then failed.
func (s *Service) drainJobs(ctx context.Context, kind store.JobKind) (ran, written int, err error) {
	js, ok := s.jobStore()
	if !ok || !s.jobKindRunnable(kind) {
		return 0, 0, nil
	}
	for {
		n, w, err := s.runJobBatch(ctx, js, kind)
		ran += n
		written += w
		if err != nil {
			return ran, written, err
		}
		if n < jobBatch || ctx.Err() != nil {
			return ran, written, nil
		}
	}
}

// runJobBatch claims and runs one batch, returning how many jobs it claimed
// and how many facts they wrote.
func (s *Service) runJobBatch(ctx context.Context, js store.JobStore, kind store.JobKind) (claimed, written int, err error) {
	jobs, err := js.ClaimJobs(ctx, kind, s.now(), jobLeaseTTL, jobBatch)
	if err != nil {
		return 0, 0, err
	}
	for i, job := range jobs {
		if ctx.Err() != nil {
			// Shutdown: release the rest so a restart picks them up at once
			// instead of waiting out the lease.
			s.releaseUnrunJobs(js, jobs[i:])
			return len(jobs), written, nil
		}
		written += s.runOneJob(ctx, js, job)
	}
	return len(jobs), written, nil
}

// releaseUnrunJobs returns jobs claimed but never started to the queue, due
// now. Detached, because the reason we are here is that ctx is done.
func (s *Service) releaseUnrunJobs(js store.JobStore, jobs []store.Job) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, job := range jobs {
		ok, err := js.FailJob(ctx, job.ID, job.Claim, "worker shutdown", s.now())
		s.logJobWrite(ctx, "release", job, ok, err)
	}
}

// runOneJob runs a claimed job and records its outcome against job.Claim. It
// returns the facts the job wrote, whether or not it then failed.
//
// The job and its outcome writes run on a context detached from the worker's,
// so a shutdown landing mid-job neither rolls back a write the job already
// decided on nor leaves a finished job looking unfinished.
func (s *Service) runOneJob(ctx context.Context, js store.JobStore, job store.Job) int {
	s.jobsInFlight.add()
	defer s.jobsInFlight.done()
	bg := context.WithoutCancel(ctx)

	if job.Attempts > jobMaxAttempts {
		// Only a lease that ran out (a crash mid-run) hands a job back past
		// its ceiling. Running it again would exceed the attempts it is owed.
		s.retireJob(bg, js, job, errors.New("lease expired with the attempt ceiling reached"))
		return 0
	}

	jctx, cancel := context.WithTimeout(bg, jobTimeout(job.Kind))
	written, err := s.dispatchJob(jctx, job)
	cancel()

	switch {
	case err == nil:
		ok, werr := js.CompleteJob(bg, job.ID, job.Claim)
		s.logJobWrite(bg, "complete", job, ok, werr)
	case job.Attempts < jobMaxAttempts:
		retry := jobBackoff(job.Attempts)
		ok, werr := js.FailJob(bg, job.ID, job.Claim, err.Error(), s.now().Add(retry))
		s.logJobWrite(bg, "fail", job, ok, werr)
		slog.WarnContext(bg, "jobs: attempt failed, backing off", "kind", string(job.Kind), "key", job.Key,
			"attempts", job.Attempts, "retry_in", retry, "err", err)
	default:
		s.retireJob(bg, js, job, err)
	}
	return written
}

// retireJob parks a job that used up its attempts for this cycle, or marks it
// dead once it has been rearmed jobMaxRearms times.
func (s *Service) retireJob(ctx context.Context, js store.JobStore, job store.Job, cause error) {
	if job.Rearms < jobMaxRearms {
		ok, err := js.ParkJob(ctx, job.ID, job.Claim, cause.Error(), s.now())
		s.logJobWrite(ctx, "park", job, ok, err)
		slog.ErrorContext(ctx, "jobs: parking a job after the attempt ceiling; it is rearmed later",
			"kind", string(job.Kind), "key", job.Key, "attempts", job.Attempts, "rearms", job.Rearms, "err", cause)
		return
	}
	ok, err := js.MarkJobDead(ctx, job.ID, job.Claim, cause.Error(), s.now())
	s.logJobWrite(ctx, "mark dead", job, ok, err)
	slog.ErrorContext(ctx, "jobs: giving up on a job after its last rearm; it is kept as dead",
		"kind", string(job.Kind), "key", job.Key, "attempts", job.Attempts, "rearms", job.Rearms, "err", cause)
}

// logJobWrite reports a claim-scoped outcome write. false means a later claim
// owns the job (or it is gone), which is not an error: that attempt records
// its own outcome.
func (s *Service) logJobWrite(ctx context.Context, op string, job store.Job, ok bool, err error) {
	switch {
	case err != nil:
		slog.WarnContext(ctx, "jobs: recording an outcome failed", "op", op,
			"kind", string(job.Kind), "key", job.Key, "err", err)
	case !ok:
		slog.DebugContext(ctx, "jobs: outcome dropped, a later claim owns the job", "op", op,
			"kind", string(job.Kind), "key", job.Key)
	}
}

// dispatchJob routes a claimed job to its handler, returning the facts it
// wrote (promotion only).
func (s *Service) dispatchJob(ctx context.Context, job store.Job) (int, error) {
	switch job.Kind {
	case store.JobConsolidate:
		return 0, s.runConsolidateJob(ctx, job)
	case store.JobPromote:
		return s.runPromoteJob(ctx, job)
	default:
		return 0, fmt.Errorf("no handler for job kind %q", job.Kind)
	}
}

// runConsolidateJob consolidates the memory a job names, as the actor that
// wrote it.
func (s *Service) runConsolidateJob(ctx context.Context, job store.Job) error {
	var p consolidatePayload
	if len(job.Payload) > 0 {
		if err := json.Unmarshal(job.Payload, &p); err != nil {
			return fmt.Errorf("decode consolidate payload: %w", err)
		}
	}
	if job.MemoryID == "" {
		return nil
	}
	return s.consolidateStored(WithActor(ctx, p.Actor, p.ActorKind), job.Namespace, job.MemoryID, p.Authorship)
}

// RunJobSweeper rearms parked jobs every interval and logs dead-job counts. A
// non-positive interval selects jobSweepFallback. A no-op without a JobStore.
func (s *Service) RunJobSweeper(ctx context.Context, interval time.Duration) {
	if _, ok := s.jobStore(); !ok {
		return
	}
	t := time.NewTicker(jobSweepInterval(interval))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.SweepJobs(ctx); err != nil {
				slog.WarnContext(ctx, "job sweep failed", "err", err)
			}
		}
	}
}

// SweepJobs runs one sweep: rearm jobs parked at least jobRearmAfter ago,
// delete jobs dead for longer than jobDeadRetention, and log the dead-job count
// of each kind when it changed.
func (s *Service) SweepJobs(ctx context.Context) error {
	js, ok := s.jobStore()
	if !ok {
		return nil
	}
	now := s.now()
	n, err := js.RearmJobs(ctx, now.Add(-jobRearmAfter), now)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.InfoContext(ctx, "job sweep: rearmed parked jobs after their rest period", "count", n)
		s.kickJobs()
	}
	purged, err := js.PurgeDeadJobs(ctx, now.Add(-jobDeadRetention))
	if err != nil {
		return err
	}
	if purged > 0 {
		slog.InfoContext(ctx, "job sweep: deleted dead jobs past their retention", "count", purged, "retention", jobDeadRetention)
	}
	stats, err := js.JobStats(ctx)
	if err != nil {
		return err
	}
	dead := map[store.JobKind]store.JobStat{}
	for _, st := range stats {
		if st.State == store.JobDead {
			dead[st.Kind] = st
		}
	}
	s.jobDead.report(ctx, dead)
	return nil
}

// deadJobLog remembers the dead-job count last logged per kind, so the sweep
// logs a change rather than the same count every tick.
type deadJobLog struct {
	mu   sync.Mutex
	seen map[store.JobKind]int
}

func (d *deadJobLog) report(ctx context.Context, dead map[store.JobKind]store.JobStat) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.seen == nil {
		d.seen = map[store.JobKind]int{}
	}
	for kind, st := range dead {
		if d.seen[kind] == st.Count {
			continue
		}
		d.seen[kind] = st.Count
		slog.WarnContext(ctx, "job sweep: dead jobs are kept for inspection in memory_jobs for 30 days",
			"kind", string(kind), "count", st.Count, "last_error", st.LastError)
	}
	for kind := range d.seen {
		if _, ok := dead[kind]; !ok {
			delete(d.seen, kind)
		}
	}
}

// jobTracker counts the jobs this process is running, so FlushConsolidation
// can wait for the worker's in-flight jobs. A sync.WaitGroup does not fit:
// its Add from zero must not race a Wait, and the worker adds at any time.
type jobTracker struct {
	mu   sync.Mutex
	n    int
	idle chan struct{} // closed when n returns to 0
}

func (j *jobTracker) add() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.n == 0 {
		j.idle = make(chan struct{})
	}
	j.n++
}

func (j *jobTracker) done() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.n--
	if j.n == 0 {
		close(j.idle)
	}
}

// wait blocks until no job is running or ctx is done.
func (j *jobTracker) wait(ctx context.Context) error {
	j.mu.Lock()
	if j.n == 0 {
		j.mu.Unlock()
		return nil
	}
	idle := j.idle
	j.mu.Unlock()
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
