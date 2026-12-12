package service

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// plainStore hides every optional capability, leaving the bare store.Store.
type plainStore struct{ store.Store }

type errConsolidator struct{ calls int }

func (e *errConsolidator) Consolidate(context.Context, llm.Input) (llm.Decision, error) {
	e.calls++
	return llm.Decision{}, errors.New("provider down")
}

//nolint:unparam // kind is general: every durable job kind is counted the same way
func jobCount(t *testing.T, st store.Store, kind store.JobKind, state store.JobState) int {
	t.Helper()
	stats, err := st.(store.JobStore).JobStats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range stats {
		if s.Kind == kind && s.State == state {
			return s.Count
		}
	}
	return 0
}

func TestJobBackoffBounds(t *testing.T) {
	for attempts := 0; attempts <= jobMaxAttempts+1; attempts++ {
		for range 200 {
			if d := jobBackoff(attempts); d <= repairBackoffBase || d > jobBackoffMax {
				t.Fatalf("jobBackoff(%d) = %v, want in (%v, %v]", attempts, d, repairBackoffBase, jobBackoffMax)
			}
		}
	}
}

// The maintainer's deployment: no consolidator. Nothing is queued and the worker idles.
func TestNoLLMWriteEnqueuesNoJob(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "n.db"), testDims)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := New(st, embedtest.New(testDims), WithSyncReinforce())
	if _, err := svc.Remember(ctx, RememberInput{Namespace: "ns", Content: "a durable fact", Tier: memory.TierSemantic}); err != nil {
		t.Fatal(err)
	}
	stats, err := st.JobStats(ctx)
	if err != nil || len(stats) != 0 || svc.consolidateQueue != nil {
		t.Fatalf("stats=%+v err=%v queue=%v; want no job and no queue without a consolidator", stats, err, svc.consolidateQueue)
	}
	if n, err := svc.DrainJobs(ctx, store.JobConsolidate); err != nil || n != 0 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	if err := svc.FlushConsolidation(ctx); err != nil {
		t.Fatalf("flush with nothing queued: %v", err)
	}
}

// A memory marked invalid while its job waited is not merged into anything.
func TestConsolidationJobSkipsInvalidatedMemory(t *testing.T) {
	ctx := context.Background()
	fc := &recordingConsolidator{dec: llm.Decision{Action: llm.ActionUpdate, Target: "old", Content: "the sky is azure blue"}}
	svc, st := newAsyncSvc(t, fc, 0, nil)
	put(t, st, embedtest.New(testDims), "old", "the sky is blue")
	m, err := svc.Remember(ctx, RememberInput{Namespace: "ns", Content: "the sky is azure", Tier: memory.TierSemantic})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApplyVerdict(ctx, "ns", m.ID, store.Verdict{
		State: memory.ValidationInvalid, Reason: "refuted", At: time.Unix(1_700_000_000, 0).UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := svc.FlushConsolidation(ctx); err != nil {
		t.Fatal(err)
	}
	old, _ := st.Get(ctx, "ns", "old")
	if fc.called != 0 || old.Content != "the sky is blue" || jobCount(t, st, store.JobConsolidate, store.JobPending) != 0 {
		t.Fatalf("called=%d target=%q pending=%d; want the job completed without consulting the LLM",
			fc.called, old.Content, jobCount(t, st, store.JobConsolidate, store.JobPending))
	}
}

func TestJobLeaseCoversBatch(t *testing.T) {
	worst := time.Duration(jobBatch) * max(consolidateJobTimeout, promoteBatchTimeout)
	if jobLeaseTTL <= worst || jobLeaseTTL <= 120*time.Second {
		t.Fatalf("jobLeaseTTL (%v) must exceed a full batch (%v) and the 120s LLM timeout", jobLeaseTTL, worst)
	}
}

func TestRememberEnqueuesDurableConsolidation(t *testing.T) {
	fc := &recordingConsolidator{dec: llm.Decision{Action: llm.ActionNew}}
	svc, st := newAsyncSvc(t, fc, 0, nil)
	put(t, st, embedtest.New(testDims), "old", "the sky is blue")
	ctx := WithActor(context.Background(), "alice", "key")
	m, err := svc.Remember(ctx, RememberInput{Namespace: "ns", Content: "the sky is azure", Tier: memory.TierSemantic})
	if err != nil {
		t.Fatal(err)
	}
	if fc.called != 0 || svc.consolidateQueue != nil {
		t.Fatalf("called=%d queue=%v; want a durable job and no in-memory queue", fc.called, svc.consolidateQueue)
	}
	if n := jobCount(t, st, store.JobConsolidate, store.JobPending); n != 1 {
		t.Fatalf("pending consolidate jobs = %d, want 1", n)
	}
	jobs, err := st.(store.JobStore).ClaimJobs(ctx, store.JobConsolidate, time.Unix(1_700_000_000, 0), time.Minute, 1)
	if err != nil || len(jobs) != 1 || jobs[0].MemoryID != m.ID || jobs[0].Key != m.ID {
		t.Fatalf("job = %+v, %v", jobs, err)
	}
	var p consolidatePayload
	if err := json.Unmarshal(jobs[0].Payload, &p); err != nil || p.Actor != "alice" || p.ActorKind != "key" || p.Authorship != m.Authorship {
		t.Fatalf("payload = %+v, %v", p, err)
	}
}

// A second service on the same database stands in for a restarted process.
func TestConsolidationSurvivesRestart(t *testing.T) {
	fc := &recordingConsolidator{dec: llm.Decision{Action: llm.ActionNew}}
	svc, st := newAsyncSvc(t, fc, 0, nil)
	put(t, st, embedtest.New(testDims), "old", "the sky is blue")
	if _, err := svc.Remember(context.Background(), RememberInput{
		Namespace: "ns", Content: "the sky is azure", Tier: memory.TierSemantic}); err != nil {
		t.Fatal(err)
	}
	restarted := New(st, embedtest.New(testDims), WithConsolidator(fc),
		WithConsolidateMode(ConsolidateAsync), WithConsolidateMinScore(0))
	if err := restarted.FlushConsolidation(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fc.called != 1 || jobCount(t, st, store.JobConsolidate, store.JobPending) != 0 {
		t.Fatalf("called=%d, pending=%d; want the job run once and removed",
			fc.called, jobCount(t, st, store.JobConsolidate, store.JobPending))
	}
}

func TestConsolidationRepeatIsHarmless(t *testing.T) {
	ctx := context.Background()
	fc := &recordingConsolidator{dec: llm.Decision{Action: llm.ActionUpdate, Target: "old", Content: "the sky is azure blue"}}
	svc, st := newAsyncSvc(t, fc, 0, nil)
	conf := 0.5
	old := put(t, st, embedtest.New(testDims), "old", "the sky is blue")
	old.Confidence = &conf
	if err := st.Upsert(ctx, old); err != nil {
		t.Fatal(err)
	}
	m, err := svc.Remember(ctx, RememberInput{Namespace: "ns", Content: "the sky is azure", Tier: memory.TierSemantic})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.FlushConsolidation(ctx); err != nil {
		t.Fatal(err)
	}
	after, _ := st.Get(ctx, "ns", "old")
	// Replay: the crash window is "target written, source not yet tombstoned".
	if err := st.Restore(ctx, "ns", m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.(store.JobStore).EnqueueJobs(ctx, []store.Job{{
		Kind: store.JobConsolidate, Key: m.ID, Namespace: "ns", MemoryID: m.ID, Payload: []byte(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	if err := svc.FlushConsolidation(ctx); err != nil {
		t.Fatal(err)
	}
	again, _ := st.Get(ctx, "ns", "old")
	if again.Content != "the sky is azure blue" || *again.Confidence != *after.Confidence {
		t.Fatalf("repeat changed the target: %q, confidence %v -> %v", again.Content, *after.Confidence, *again.Confidence)
	}
	revs, _ := st.(store.RevisionStore).ListRevisions(ctx, "ns", "old", 0)
	if len(revs) != 1 || revs[0].Content != "the sky is blue" || revs[0].Cause != store.RevisionConsolidate {
		t.Fatalf("revisions = %+v, want exactly one, from the first merge", revs)
	}
	src, _ := st.Get(ctx, "ns", m.ID)
	if src.SupersededBy == nil || *src.SupersededBy != "old" {
		t.Fatal("the repeat did not re-tombstone the merged source")
	}
}

func TestJobDiesAfterThreeRearmCycles(t *testing.T) {
	ctx := context.Background()
	fc := &errConsolidator{}
	now := time.Unix(1_700_000_000, 0).UTC()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "j.db"), testDims)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := New(st, embedtest.New(testDims), WithConsolidator(fc), WithConsolidateMode(ConsolidateAsync),
		WithConsolidateMinScore(0), WithClock(func() time.Time { return now }))
	put(t, st, embedtest.New(testDims), "old", "the sky is blue")
	if _, err := svc.Remember(ctx, RememberInput{Namespace: "ns", Content: "the sky is azure", Tier: memory.TierSemantic}); err != nil {
		t.Fatal(err)
	}
	for cycle := 0; cycle <= jobMaxRearms; cycle++ {
		for range jobMaxAttempts {
			if _, err := svc.DrainJobs(ctx, store.JobConsolidate); err != nil {
				t.Fatal(err)
			}
			now = now.Add(jobBackoffMax + time.Second) // past any backoff
		}
		if cycle < jobMaxRearms {
			if n := jobCount(t, st, store.JobConsolidate, store.JobFailed); n != 1 {
				t.Fatalf("cycle %d: parked jobs = %d, want 1", cycle, n)
			}
			now = now.Add(jobRearmAfter)
			if err := svc.SweepJobs(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	if fc.calls != jobMaxAttempts*(jobMaxRearms+1) {
		t.Fatalf("consolidator calls = %d, want %d", fc.calls, jobMaxAttempts*(jobMaxRearms+1))
	}
	if jobCount(t, st, store.JobConsolidate, store.JobDead) != 1 {
		t.Fatal("the job was not marked dead and kept")
	}
	now = now.Add(24 * time.Hour)
	_ = svc.SweepJobs(ctx)
	if n, _ := svc.DrainJobs(ctx, store.JobConsolidate); n != 0 {
		t.Fatalf("a dead job ran again (%d)", n)
	}
}

func TestInMemoryQueueRemainsWithoutJobStore(t *testing.T) {
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "p.db"), testDims)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	fc := &recordingConsolidator{dec: llm.Decision{Action: llm.ActionNew}}
	svc := New(plainStore{st}, embedtest.New(testDims), WithConsolidator(fc), WithConsolidateMode(ConsolidateAsync))
	if _, err := svc.Remember(context.Background(), RememberInput{
		Namespace: "ns", Content: "a durable fact", Tier: memory.TierSemantic}); err != nil {
		t.Fatal(err)
	}
	if len(svc.consolidateQueue) != 1 {
		t.Fatalf("queued = %d, want 1 on the in-memory queue", len(svc.consolidateQueue))
	}
}

func TestJobWorkerBoundsJobContext(t *testing.T) {
	fc := &deadlineCapturingConsolidator{gotDeadline: make(chan bool, 1)}
	svc, st := newAsyncSvc(t, fc, 0, nil) // gate 0 → any candidate reaches the LLM
	put(t, st, embedtest.New(testDims), "a", "the sky is blue")
	if _, err := svc.Remember(context.Background(), RememberInput{
		Namespace: "ns", Content: "the sky is azure", Tier: memory.TierSemantic}); err != nil {
		t.Fatal(err)
	}

	go svc.RunJobWorker(t.Context(), 10*time.Millisecond)

	select {
	case ok := <-fc.gotDeadline:
		if !ok {
			t.Error("consolidation job ctx had no deadline; the worker must bound each job")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("consolidator was not called within 2s")
	}
}

// outcomeJobStore records which claim-scoped outcome a runner wrote, so a test
// can drive runOneJob with a hand-built claim.
type outcomeJobStore struct {
	store.JobStore
	calls []string
}

func (o *outcomeJobStore) CompleteJob(context.Context, int64, int64) (bool, error) {
	o.calls = append(o.calls, "complete")
	return true, nil
}

func (o *outcomeJobStore) FailJob(context.Context, int64, int64, string, time.Time) (bool, error) {
	o.calls = append(o.calls, "fail")
	return true, nil
}

func (o *outcomeJobStore) ParkJob(context.Context, int64, int64, string, time.Time) (bool, error) {
	o.calls = append(o.calls, "park")
	return true, nil
}

func (o *outcomeJobStore) MarkJobDead(context.Context, int64, int64, string, time.Time) (bool, error) {
	o.calls = append(o.calls, "dead")
	return true, nil
}

// A lease that ran out after a crash hands the job back with its attempts
// already past the ceiling. It is retired without being run again.
func TestJobPastCeilingIsRetiredWithoutRunning(t *testing.T) {
	for _, c := range []struct {
		rearms int
		want   string
	}{
		{0, "park"},
		{jobMaxRearms - 1, "park"},
		{jobMaxRearms, "dead"},
	} {
		fc := &recordingConsolidator{dec: llm.Decision{Action: llm.ActionNew}}
		svc, st := newAsyncSvc(t, fc, 0, nil)
		put(t, st, embedtest.New(testDims), "a", "the sky is blue")
		put(t, st, embedtest.New(testDims), "b", "the sky is azure")
		js := &outcomeJobStore{}
		svc.runOneJob(context.Background(), js, store.Job{
			ID: 1, Claim: 7, Kind: store.JobConsolidate, Key: "b", Namespace: "ns", MemoryID: "b",
			Payload: []byte(`{}`), Attempts: jobMaxAttempts + 1, Rearms: c.rearms,
		})
		if fc.called != 0 || !slices.Equal(js.calls, []string{c.want}) {
			t.Fatalf("rearms=%d: consolidator called %d times, outcomes %v; want only %q",
				c.rearms, fc.called, js.calls, c.want)
		}
	}
}

// At the ceiling itself the job still runs; only its failure retires it.
func TestJobAtCeilingRunsOnce(t *testing.T) {
	fc := &recordingConsolidator{dec: llm.Decision{Action: llm.ActionNew}}
	svc, st := newAsyncSvc(t, fc, 0, nil)
	put(t, st, embedtest.New(testDims), "a", "the sky is blue")
	put(t, st, embedtest.New(testDims), "b", "the sky is azure")
	js := &outcomeJobStore{}
	svc.runOneJob(context.Background(), js, store.Job{
		ID: 1, Claim: 7, Kind: store.JobConsolidate, Key: "b", Namespace: "ns", MemoryID: "b",
		Payload: []byte(`{}`), Attempts: jobMaxAttempts,
	})
	if fc.called != 1 || !slices.Equal(js.calls, []string{"complete"}) {
		t.Fatalf("called=%d outcomes=%v; want one run, completed", fc.called, js.calls)
	}
}

// MEMINI_BACKFILL_INTERVAL=0 turns the repair sweeper off; parked jobs must
// still be rearmed and retired, so the job sweeper falls back to its own cadence.
func TestJobSweeperRunsWithoutInterval(t *testing.T) {
	if got := jobSweepInterval(0); got != jobSweepFallback {
		t.Fatalf("jobSweepInterval(0) = %v, want %v", got, jobSweepFallback)
	}
	if got := jobSweepInterval(-time.Second); got != jobSweepFallback {
		t.Fatalf("jobSweepInterval(-1s) = %v, want %v", got, jobSweepFallback)
	}
	if got := jobSweepInterval(time.Minute * 3); got != 3*time.Minute {
		t.Fatalf("jobSweepInterval(3m) = %v", got)
	}
	svc, _ := newAsyncSvc(t, &recordingConsolidator{}, 0, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { svc.RunJobSweeper(ctx, 0); close(done) }()
	select {
	case <-done:
		t.Fatal("RunJobSweeper returned at once for a zero interval; want it to run on the fallback")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("RunJobSweeper did not stop on cancel")
	}
}

// The payload's authorship only lowers the rank the merge is judged at; it is
// never written onto the memory.
func TestConsolidationJobRanksAtWriteAuthorship(t *testing.T) {
	for _, c := range []struct {
		name            string
		stored, payload memory.Authorship
	}{
		{"payload lower", memory.AuthorshipAgent, memory.AuthorshipCaptured},
		{"payload cannot raise", memory.AuthorshipCaptured, memory.AuthorshipAgent},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			fc := &recordingConsolidator{dec: llm.Decision{Action: llm.ActionUpdate, Target: "a", Content: "the sky is azure"}}
			svc, st := newAsyncSvc(t, fc, 0, nil)
			e := embedtest.New(testDims)
			putAuthoredFact(t, st, e, "a", "the sky is blue", memory.AuthorshipAgent)
			putAuthoredFact(t, st, e, "b", "the sky is blue and wide", c.stored)
			payload, _ := json.Marshal(consolidatePayload{Authorship: c.payload})
			if _, err := st.(store.JobStore).EnqueueJobs(ctx, []store.Job{{
				Kind: store.JobConsolidate, Key: "b", Namespace: "ns", MemoryID: "b", Payload: payload}}); err != nil {
				t.Fatal(err)
			}
			if err := svc.FlushConsolidation(ctx); err != nil {
				t.Fatal(err)
			}
			a, _ := st.Get(ctx, "ns", "a")
			b, _ := st.Get(ctx, "ns", "b")
			if fc.called != 1 || a.Content != "the sky is blue" || b.SupersededBy != nil {
				t.Fatalf("called=%d target=%q source superseded=%v; want a link, not a merge",
					fc.called, a.Content, b.SupersededBy)
			}
			if b.Authorship != c.stored {
				t.Fatalf("source authorship = %q, want the stored %q kept", b.Authorship, c.stored)
			}
			if !slices.Contains(b.LinkedMemoryIDs, "a") {
				t.Fatalf("links = %v, want the target linked", b.LinkedMemoryIDs)
			}
		})
	}
}
