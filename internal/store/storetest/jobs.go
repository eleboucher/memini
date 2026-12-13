package storetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// testJobs pins the durable job queue: idempotent enqueue, jobs committed with
// the Upsert that carries them, exclusive claims, claim-scoped writes that a
// superseded claim cannot make (including across a rearm), park, rearm and
// dead, and the delete, reassign and namespace-delete rules.
func testJobs(t *testing.T, st store.Store, dims int) { //nolint:gocyclo // one walk over shared fixtures
	js, ok := st.(store.JobStore)
	if !ok {
		t.Skip("store does not implement store.JobStore")
	}
	ctx := context.Background()
	hour := time.Hour
	// Each subtest uses its own kind, so it stays isolated on a shared database.
	kindOf := func(t *testing.T) store.JobKind { return store.JobKind("t:" + t.Name()) }
	claim := func(t *testing.T, k store.JobKind, n int) []store.Job {
		t.Helper()
		got, err := js.ClaimJobs(ctx, k, time.Now(), hour, n)
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		return got
	}
	enqueue := func(t *testing.T, j store.Job) {
		t.Helper()
		if n, err := js.EnqueueJobs(ctx, []store.Job{j}); err != nil || n != 1 {
			t.Fatalf("enqueue = %d, %v; want 1", n, err)
		}
	}
	// expire makes a claimed job due again without touching its attempt count:
	// the row a worker that died mid-job leaves behind once its lease runs out.
	expire := func(t *testing.T, j store.Job) {
		t.Helper()
		if ok, err := js.FailJob(ctx, j.ID, j.Claim, "", time.Now().Add(-time.Minute)); err != nil || !ok {
			t.Fatalf("expire lease = %v, %v", ok, err)
		}
	}
	exists := func(t *testing.T, k store.JobKind, key string) bool {
		t.Helper()
		ok, err := js.JobExists(ctx, k, key)
		if err != nil {
			t.Fatalf("job exists: %v", err)
		}
		return ok
	}
	statOf := func(t *testing.T, k store.JobKind, s store.JobState) store.JobStat {
		t.Helper()
		stats, err := js.JobStats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range stats {
			if st.Kind == k && st.State == s {
				return st
			}
		}
		return store.JobStat{}
	}

	t.Run("EnqueueIsIdempotent", func(t *testing.T) {
		const key = "one"
		k, ns := kindOf(t), freshNS(t, st)
		j := store.Job{Kind: k, Key: key, Namespace: ns, Payload: []byte(`{"n":1}`)}
		enqueue(t, j)
		if n, err := js.EnqueueJobs(ctx, []store.Job{j}); err != nil || n != 0 {
			t.Fatalf("second enqueue = %d, %v; want 0", n, err)
		}
		got := claim(t, k, 10)
		if len(got) != 1 || got[0].Attempts != 1 || got[0].Rearms != 0 || got[0].MemoryID != "" ||
			got[0].Namespace != ns || got[0].Key != key || got[0].Kind != k || got[0].State != store.JobPending {
			t.Fatalf("claimed %+v", got)
		}
		var p map[string]int
		if err := json.Unmarshal(got[0].Payload, &p); err != nil || p["n"] != 1 {
			t.Fatalf("payload = %s, %v", got[0].Payload, err)
		}
		if again := claim(t, k, 10); len(again) != 0 {
			t.Fatalf("a leased job was claimed again: %+v", again)
		}
		// Idempotent in every state, not only while pending.
		if ok, err := js.ParkJob(ctx, got[0].ID, got[0].Claim, "x", time.Now()); err != nil || !ok {
			t.Fatalf("park = %v, %v", ok, err)
		}
		if n, err := js.EnqueueJobs(ctx, []store.Job{j}); err != nil || n != 0 {
			t.Fatalf("enqueue over a parked job = %d, %v; want 0", n, err)
		}
	})

	t.Run("EnqueueForAMissingMemoryIsSkipped", func(t *testing.T) {
		k, ns := kindOf(t), freshNS(t, st)
		n, err := js.EnqueueJobs(ctx, []store.Job{
			{Kind: k, Key: "orphan", Namespace: ns, MemoryID: id(ns, "never-written"), Payload: []byte(`{}`)}})
		if err != nil || n != 0 {
			t.Fatalf("enqueue for a missing memory = %d, %v; want 0, nil", n, err)
		}
		m := mem(ns, "a", "exists", vec(dims, 1))
		mustUpsert(t, st, m)
		n, err = js.EnqueueJobs(ctx, []store.Job{
			{Kind: k, Key: "wrong-ns", Namespace: ns + "-other", MemoryID: m.ID, Payload: []byte(`{}`)},
			{Kind: k, Key: "ok", Namespace: ns, MemoryID: m.ID, Payload: []byte(`{}`)}})
		if err != nil || n != 1 {
			t.Fatalf("enqueue = %d, %v; want only the job in the memory's own namespace", n, err)
		}
		if got := claim(t, k, 10); len(got) != 1 || got[0].Key != "ok" || got[0].MemoryID != m.ID {
			t.Fatalf("claimed %+v", got)
		}
	})

	t.Run("JobsRideTheUpsertTransaction", func(t *testing.T) {
		k, ns := kindOf(t), freshNS(t, st)
		m := mem(ns, "a", "carries a job", vec(dims, 1))
		m.Jobs = []memory.JobSpec{{Kind: string(k), Key: m.ID, Payload: []byte(`{}`)}}
		mustUpsert(t, st, m)
		if m.Jobs != nil {
			t.Fatal("Upsert must clear Memory.Jobs after commit")
		}
		// A write the store refuses enqueues nothing.
		thief := mem(ns+"-other", "x", "conflict", vec(dims, 1))
		thief.ID = m.ID
		thief.Jobs = []memory.JobSpec{{Kind: string(k), Key: "stolen", Payload: []byte(`{}`)}}
		if err := st.Upsert(ctx, thief); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("cross-namespace upsert: %v, want ErrConflict", err)
		}
		if thief.Jobs == nil {
			t.Fatal("a refused Upsert cleared Memory.Jobs")
		}
		got := claim(t, k, 10)
		if len(got) != 1 || got[0].MemoryID != m.ID || got[0].Namespace != ns {
			t.Fatalf("claimed %+v, want exactly the committed write's job", got)
		}
	})

	t.Run("ClaimIsExclusiveUnderConcurrency", func(t *testing.T) {
		k, ns := kindOf(t), freshNS(t, st)
		const rows = 40
		for i := range rows {
			enqueue(t, store.Job{Kind: k, Key: fmt.Sprintf("j%02d", i), Namespace: ns, Payload: []byte(`{}`)})
		}
		var mu sync.Mutex
		seen := map[string]int{}
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				for {
					got, err := js.ClaimJobs(ctx, k, time.Now(), hour, 3)
					if err != nil {
						t.Errorf("claim: %v", err)
						return
					}
					if len(got) == 0 {
						return
					}
					mu.Lock()
					for _, j := range got {
						seen[j.Key]++
					}
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if len(seen) != rows {
			t.Fatalf("claimed %d distinct jobs, want %d", len(seen), rows)
		}
		for key, n := range seen {
			if n != 1 {
				t.Fatalf("job %s claimed %d times", key, n)
			}
		}
	})

	// staleWritesRejected asserts every claim-scoped write from a superseded
	// claim is refused and changes nothing.
	staleWritesRejected := func(t *testing.T, j store.Job) {
		t.Helper()
		for name, write := range map[string]func() (bool, error){
			"complete": func() (bool, error) { return js.CompleteJob(ctx, j.ID, j.Claim) },
			"save":     func() (bool, error) { return js.SaveJobPayload(ctx, j.ID, j.Claim, []byte(`{"late":true}`)) },
			"fail":     func() (bool, error) { return js.FailJob(ctx, j.ID, j.Claim, "late", time.Now()) },
			"park":     func() (bool, error) { return js.ParkJob(ctx, j.ID, j.Claim, "late", time.Now()) },
			"dead":     func() (bool, error) { return js.MarkJobDead(ctx, j.ID, j.Claim, "late", time.Now()) },
		} {
			if ok, err := write(); err != nil || ok {
				t.Fatalf("%s from superseded claim %d = %v, %v; want false, nil", name, j.Claim, ok, err)
			}
		}
	}

	t.Run("LateCompletionFromASupersededAttemptIsRejected", func(t *testing.T) {
		k, ns := kindOf(t), freshNS(t, st)
		enqueue(t, store.Job{Kind: k, Key: "slow", Namespace: ns, Payload: []byte(`{}`)})
		first := claim(t, k, 1)[0]
		expire(t, first)
		second := claim(t, k, 1)
		if len(second) != 1 || second[0].ID != first.ID || second[0].Attempts != 2 || second[0].Claim == first.Claim {
			t.Fatalf("re-claim after lease expiry = %+v, want the same job at attempt 2 under a new claim", second)
		}
		staleWritesRejected(t, first)
		if ok, err := js.SaveJobPayload(ctx, first.ID, second[0].Claim, []byte(`{"facts":2}`)); err != nil || !ok {
			t.Fatalf("save from the live claim = %v, %v", ok, err)
		}
		expire(t, second[0])
		third := claim(t, k, 1)
		if len(third) != 1 || string(third[0].Payload) == "{}" {
			t.Fatalf("saved payload did not survive a re-claim: %+v", third)
		}
		var p map[string]int
		if err := json.Unmarshal(third[0].Payload, &p); err != nil || p["facts"] != 2 {
			t.Fatalf("payload = %s, %v", third[0].Payload, err)
		}
		if ok, err := js.CompleteJob(ctx, first.ID, third[0].Claim); err != nil || !ok {
			t.Fatalf("complete from the live claim = %v, %v", ok, err)
		}
		if s := statOf(t, k, store.JobPending); s.Count != 0 {
			t.Fatalf("a completed job is still listed: %+v", s)
		}
		if ok, err := js.CompleteJob(ctx, first.ID, third[0].Claim); err != nil || ok {
			t.Fatalf("complete of a gone job = %v, %v; want false, nil", ok, err)
		}
	})

	// RearmJobs resets attempts, so a claim taken before a rearm can share its
	// attempt number with one taken after. The claim token must still tell them
	// apart.
	t.Run("StaleClaimFromBeforeARearmIsRejected", func(t *testing.T) {
		k, ns := kindOf(t), freshNS(t, st)
		enqueue(t, store.Job{Kind: k, Key: "rearmed", Namespace: ns, Payload: []byte(`{}`)})
		before := claim(t, k, 1)[0]
		if ok, err := js.ParkJob(ctx, before.ID, before.Claim, "boom", time.Now().Add(-2*time.Hour)); err != nil || !ok {
			t.Fatalf("park = %v, %v", ok, err)
		}
		if n, err := js.RearmJobs(ctx, time.Now().Add(-time.Hour), time.Now()); err != nil || n < 1 {
			t.Fatalf("rearm = %d, %v", n, err)
		}
		after := claim(t, k, 1)
		if len(after) != 1 || after[0].ID != before.ID || after[0].Attempts != before.Attempts || after[0].Rearms != 1 {
			t.Fatalf("after rearm: %+v, want the same job at the same attempt number in rearm cycle 1", after)
		}
		if after[0].Claim == before.Claim {
			t.Fatalf("claim token %d repeated across a rearm", before.Claim)
		}
		staleWritesRejected(t, before)
		if ok, err := js.CompleteJob(ctx, before.ID, after[0].Claim); err != nil || !ok {
			t.Fatalf("complete from the live claim = %v, %v", ok, err)
		}
	})

	t.Run("ParkRearmDead", func(t *testing.T) {
		k, ns := kindOf(t), freshNS(t, st)
		start := time.Now().Truncate(time.Millisecond)
		enqueue(t, store.Job{Kind: k, Key: "poison", Namespace: ns, Payload: []byte(`{}`)})
		j := claim(t, k, 1)[0]
		parkedAt := time.Now().Add(-2 * time.Hour)
		if ok, err := js.ParkJob(ctx, j.ID, j.Claim, "boom", parkedAt); err != nil || !ok {
			t.Fatalf("park = %v, %v", ok, err)
		}
		if s := statOf(t, k, store.JobFailed); s.Count != 1 || s.LastError != "boom" {
			t.Fatalf("failed stat = %+v", s)
		}
		if got := claim(t, k, 1); len(got) != 0 {
			t.Fatal("a parked job was claimed")
		}
		if _, err := js.RearmJobs(ctx, time.Now().Add(-3*time.Hour), time.Now()); err != nil {
			t.Fatal(err)
		}
		if got := claim(t, k, 1); len(got) != 0 {
			t.Fatal("a job parked inside the rest window was rearmed")
		}
		if n, err := js.RearmJobs(ctx, time.Now().Add(-time.Hour), time.Now()); err != nil || n < 1 {
			t.Fatalf("rearm = %d, %v", n, err)
		}
		got := claim(t, k, 1)
		if len(got) != 1 || got[0].Attempts != 1 || got[0].Rearms != 1 {
			t.Fatalf("after rearm: %+v, want attempt 1 of rearm cycle 1", got)
		}
		if ok, err := js.MarkJobDead(ctx, j.ID, got[0].Claim, "gave up", time.Now()); err != nil || !ok {
			t.Fatalf("mark dead = %v, %v", ok, err)
		}
		if _, err := js.RearmJobs(ctx, time.Now().Add(time.Hour), time.Now()); err != nil {
			t.Fatal(err)
		}
		if got := claim(t, k, 1); len(got) != 0 {
			t.Fatal("a dead job was rearmed or claimed")
		}
		s := statOf(t, k, store.JobDead)
		if s.Count != 1 || s.LastError != "gave up" {
			t.Fatalf("dead stat = %+v, want the job kept for inspection", s)
		}
		// created_at is the store's clock (the database's on Postgres), so
		// allow for skew; compared at ms precision, the coarser backend's.
		oldest := s.OldestAt.Truncate(time.Millisecond)
		if oldest.Before(start.Add(-time.Minute)) || oldest.After(time.Now().Add(time.Minute)) {
			t.Fatalf("dead stat OldestAt = %v, want about %v", s.OldestAt, start)
		}
		if s := statOf(t, k, store.JobFailed); s.Count != 0 {
			t.Fatalf("failed stat after dead = %+v", s)
		}
	})

	t.Run("JobExists", func(t *testing.T) {
		k, ns := kindOf(t), freshNS(t, st)
		if exists(t, k, "e") {
			t.Fatal("job exists before enqueue")
		}
		enqueue(t, store.Job{Kind: k, Key: "e", Namespace: ns, Payload: []byte(`{}`)})
		if !exists(t, k, "e") {
			t.Fatal("pending job not found")
		}
		if exists(t, k+":other", "e") || exists(t, k, "e2") {
			t.Fatal("lookup must match both kind and key")
		}
		j := claim(t, k, 1)[0]
		if !exists(t, k, "e") {
			t.Fatal("claimed job not found")
		}
		if ok, err := js.MarkJobDead(ctx, j.ID, j.Claim, "x", time.Now()); err != nil || !ok {
			t.Fatalf("mark dead = %v, %v", ok, err)
		}
		if !exists(t, k, "e") {
			t.Fatal("dead job not found")
		}
		enqueue(t, store.Job{Kind: k, Key: "done", Namespace: ns, Payload: []byte(`{}`)})
		d := claim(t, k, 1)[0]
		if ok, err := js.CompleteJob(ctx, d.ID, d.Claim); err != nil || !ok {
			t.Fatalf("complete = %v, %v", ok, err)
		}
		if exists(t, k, "done") {
			t.Fatal("completed job still exists")
		}
	})

	t.Run("DeadJobReplacedAndPurged", func(t *testing.T) {
		k, ns := kindOf(t), freshNS(t, st)
		const key = "again"
		enqueue(t, store.Job{Kind: k, Key: key, Namespace: ns, Payload: []byte(`{"v":1}`)})
		if n, err := js.EnqueueJobs(ctx, []store.Job{{Kind: k, Key: key, Namespace: ns, Payload: []byte(`{"v":2}`)}}); err != nil || n != 0 {
			t.Fatalf("enqueue over a pending job = %d, %v; want it skipped", n, err)
		}
		j := claim(t, k, 1)[0]
		if ok, err := js.MarkJobDead(ctx, j.ID, j.Claim, "gave up", time.Now()); err != nil || !ok {
			t.Fatalf("mark dead = %v, %v", ok, err)
		}
		// A new job with the dead job's key replaces it, so the work is not
		// blocked for good by one bad run.
		enqueue(t, store.Job{Kind: k, Key: key, Namespace: ns, Payload: []byte(`{"v":3}`)})
		got := claim(t, k, 1)
		if len(got) != 1 || got[0].Attempts != 1 || got[0].Rearms != 0 {
			t.Fatalf("replaced job = %+v, want a fresh first attempt", got)
		}
		var p struct{ V int }
		if err := json.Unmarshal(got[0].Payload, &p); err != nil || p.V != 3 {
			t.Fatalf("replaced payload = %s (%v), want the new one", got[0].Payload, err)
		}
		if s := statOf(t, k, store.JobDead); s.Count != 0 {
			t.Fatalf("dead stat after the replacement = %+v", s)
		}
		if ok, err := js.MarkJobDead(ctx, got[0].ID, got[0].Claim, "gave up again", time.Now()); err != nil || !ok {
			t.Fatalf("mark dead = %v, %v", ok, err)
		}
		if _, err := js.PurgeDeadJobs(ctx, time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		if !exists(t, k, key) {
			t.Fatal("a job dead for less than the cutoff was purged")
		}
		// Postgres stamps updated_at with the database clock; the margin covers skew.
		if n, err := js.PurgeDeadJobs(ctx, time.Now().Add(time.Minute)); err != nil || n < 1 {
			t.Fatalf("purge = %d, %v", n, err)
		}
		if exists(t, k, key) {
			t.Fatal("a dead job past the cutoff was kept")
		}
	})

	t.Run("DeleteCascadesMemoryJobsOnly", func(t *testing.T) {
		k, ns := kindOf(t), freshNS(t, st)
		m := mem(ns, "a", "doomed", vec(dims, 1))
		m.Jobs = []memory.JobSpec{
			{Kind: string(k), Key: "tied", Payload: []byte(`{}`)},
			{Kind: string(k), Key: "batch", Payload: []byte(`{}`), Batch: true},
		}
		mustUpsert(t, st, m)
		if err := st.Delete(ctx, ns, m.ID); err != nil {
			t.Fatal(err)
		}
		got := claim(t, k, 10)
		if len(got) != 1 || got[0].Key != "batch" || got[0].MemoryID != "" {
			t.Fatalf("after delete: %+v, want only the batch job", got)
		}
	})

	t.Run("ReassignMovesMemoryJobs", func(t *testing.T) {
		k, ns := kindOf(t), freshNS(t, st)
		to := ns + "-to"
		// The moved row lands outside ns, so a rerun on a kept database must
		// clear the destination too.
		if _, err := st.DeleteNamespace(ctx, to); err != nil {
			t.Fatal(err)
		}
		m := mem(ns, "a", "moving", vec(dims, 1))
		m.Jobs = []memory.JobSpec{{Kind: string(k), Key: m.ID, Payload: []byte(`{}`)}}
		mustUpsert(t, st, m)
		if _, err := st.Reassign(ctx, ns, []string{m.ID}, to); err != nil {
			t.Fatal(err)
		}
		if got := claim(t, k, 1); len(got) != 1 || got[0].Namespace != to || got[0].MemoryID != m.ID {
			t.Fatalf("after reassign: %+v, want namespace %q", got, to)
		}
	})

	t.Run("DeleteNamespaceDropsBatchJobs", func(t *testing.T) {
		k, ns := kindOf(t), freshNS(t, st)
		enqueue(t, store.Job{Kind: k, Key: "b", Namespace: ns, Payload: []byte(`{}`)})
		if _, err := st.DeleteNamespace(ctx, ns); err != nil {
			t.Fatal(err)
		}
		if got := claim(t, k, 1); len(got) != 0 {
			t.Fatalf("a job outlived its namespace: %+v", got)
		}
		if exists(t, k, "b") {
			t.Fatal("a job outlived its namespace")
		}
	})
}
