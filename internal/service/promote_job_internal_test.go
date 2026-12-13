package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// flakyStore fails the first Upsert of a durable-tier row whose content equals
// failOn, so a source (episodic) with the same text is never the one refused.
// Embedding the concrete store keeps every optional capability. onClaim, when
// set, runs after each Upsert that marks a source with a promote_job.
type flakyStore struct {
	*sqlitevec.Store
	failOn  string
	failed  bool
	onClaim func()
}

func (f *flakyStore) Upsert(ctx context.Context, m *memory.Memory) error {
	if !f.failed && m.Content == f.failOn && m.Tier.Term() == memory.LongTerm {
		f.failed = true
		return errors.New("disk full")
	}
	claiming := m.Metadata[promoteJobKey] != nil && m.Metadata["promoted_at"] == nil
	if err := f.Store.Upsert(ctx, m); err != nil {
		return err
	}
	if claiming && f.onClaim != nil {
		f.onClaim()
	}
	return nil
}

type promoteFixture struct {
	svc *Service
	st  *flakyStore
	now *time.Time
}

func newPromoteJobSvc(t *testing.T, fd llm.Distiller, failOn string) promoteFixture {
	t.Helper()
	raw, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "p.db"), testDims)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	now := time.Unix(1_700_000_000, 0).UTC()
	st := &flakyStore{Store: raw, failOn: failOn}
	opts := []Option{WithPromoteMinAccess(3), WithConsolidateMode(ConsolidateOff), WithSyncReinforce(),
		WithClock(func() time.Time { return now })}
	if fd != nil {
		opts = append(opts, WithDistiller(fd))
	}
	return promoteFixture{svc: New(st, embedtest.New(testDims), opts...), st: st, now: &now}
}

func factsWithKey(t *testing.T, st store.Store) map[string]string { // promote_key -> content
	t.Helper()
	mems, err := st.List(context.Background(), "ns", store.Filter{
		Tiers: []memory.Tier{memory.TierSemantic, memory.TierProcedural}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, m := range mems {
		if k, ok := m.Metadata[promoteKey].(string); ok {
			out[k] = m.Content
		}
	}
	return out
}

func TestPromoteRetryWritesEachFactOnce(t *testing.T) {
	ctx := context.Background()
	fd := &fakeDistiller{facts: []llm.Fact{
		{Content: "user prefers Go for services", Summary: "lang"},
		{Content: "deploys happen on Tuesdays", Summary: "deploys"}}}
	f := newPromoteJobSvc(t, fd, "deploys happen on Tuesdays")
	putEpisodic(t, f.st, embedtest.New(testDims), "hot1", "wrote a lot of go code and deployed tuesday", 5)

	n, err := f.svc.Promote(ctx)
	if err != nil || n != 1 || fd.calls != 1 {
		t.Fatalf("first run: n=%d err=%v calls=%d; want 1 fact written, 1 distill", n, err, fd.calls)
	}
	src, _ := f.st.Get(ctx, "ns", "hot1")
	if src.Metadata["promoted_at"] != nil || src.Metadata[promoteJobKey] == nil {
		t.Fatalf("after a partial run the source must be claimed but not stamped: %v", src.Metadata)
	}
	*f.now = f.now.Add(jobBackoffMax + time.Second)
	n, err = f.svc.Promote(ctx)
	if err != nil || n != 1 || fd.calls != 1 {
		t.Fatalf("retry: n=%d err=%v calls=%d; want the missing fact written from the saved payload, no new distill", n, err, fd.calls)
	}
	key := src.Metadata[promoteJobKey].(string)
	got := factsWithKey(t, f.st)
	if len(got) != 2 || got[key+":0"] != "user prefers Go for services" || got[key+":1"] != "deploys happen on Tuesdays" {
		t.Fatalf("facts = %v", got)
	}
	src, _ = f.st.Get(ctx, "ns", "hot1")
	if src.Metadata["promoted_at"] == nil || jobCount(t, f.st, store.JobPromote, store.JobPending) != 0 {
		t.Fatal("after the retry the source must be stamped and the job gone")
	}
	if n, _ = f.svc.Promote(ctx); n != 0 || fd.calls != 1 {
		t.Fatalf("third run wrote %d facts with %d distills; want nothing", n, fd.calls)
	}
}

func TestPromoteDistillFailureKeepsTheBatchForRetry(t *testing.T) {
	ctx := context.Background()
	fd := &fakeDistiller{err: errors.New("distill boom")}
	f := newPromoteJobSvc(t, fd, "")
	putEpisodic(t, f.st, embedtest.New(testDims), "hot1", "wrote a lot of go code", 5)

	if n, err := f.svc.Promote(ctx); err != nil || n != 0 || fd.calls != 1 {
		t.Fatalf("n=%d err=%v calls=%d", n, err, fd.calls)
	}
	if n, _ := f.svc.Promote(ctx); n != 0 || fd.calls != 1 {
		t.Fatalf("a job in backoff ran again: calls=%d", fd.calls)
	}
	fd.err, fd.facts = nil, []llm.Fact{{Content: "user writes Go", Summary: "lang"}}
	*f.now = f.now.Add(jobBackoffMax + time.Second)
	if n, err := f.svc.Promote(ctx); err != nil || n != 1 || fd.calls != 2 || len(fd.last.Episodes) != 1 {
		t.Fatalf("after recovery: n=%d err=%v calls=%d; want the same source distilled once more", n, err, fd.calls)
	}
}

func TestPromoteHonoursStampFromOlderBinary(t *testing.T) {
	ctx := context.Background()
	fd := &fakeDistiller{facts: []llm.Fact{{Content: "x", Summary: "x"}}}
	f := newPromoteJobSvc(t, fd, "")
	e := embedtest.New(testDims)
	putEpisodic(t, f.st, e, "old", "already distilled by an older build", 5)
	m, _ := f.st.Get(ctx, "ns", "old")
	m.Metadata = map[string]any{"promoted_at": "2026-01-01T00:00:00Z"}
	m.Embedding, _ = embed.EmbedOne(ctx, e, m.Content)
	if err := f.st.Upsert(ctx, m); err != nil {
		t.Fatal(err)
	}
	if n, err := f.svc.Promote(ctx); err != nil || n != 0 || fd.calls != 0 {
		t.Fatalf("n=%d err=%v calls=%d; want a stamped source skipped", n, err, fd.calls)
	}
}

func TestHeuristicPromotionSurvivesAFailedWrite(t *testing.T) {
	ctx := context.Background()
	// No markers and under 240 runes, so the heuristic promotes it whole as one semantic fact.
	const src = "sprint retro is every second friday at 3pm"
	f := newPromoteJobSvc(t, nil, src) // no LLM; the fact write fails once
	putEpisodic(t, f.st, embedtest.New(testDims), "hot1", src, 5)

	if n, err := f.svc.Promote(ctx); err != nil || n != 0 {
		t.Fatalf("first run = %d, %v; want 0 facts (the write failed) and no error", n, err)
	}
	s, _ := f.st.Get(ctx, "ns", "hot1")
	if s.Metadata["promoted_at"] != nil || s.Metadata[promoteJobKey] == nil {
		t.Fatalf("after the failed write the source must be claimed but not stamped: %v", s.Metadata)
	}
	*f.now = f.now.Add(jobBackoffMax + time.Second)
	if n, err := f.svc.Promote(ctx); err != nil || n != 1 {
		t.Fatalf("retry = %d, %v; want the one fact written", n, err)
	}
	got := factsWithKey(t, f.st)
	if len(got) != 1 || got[s.Metadata[promoteJobKey].(string)+":0"] != src {
		t.Fatalf("durable facts = %v, want exactly the source text under key <job>:0", got)
	}
	s, _ = f.st.Get(ctx, "ns", "hot1")
	if s.Metadata["promoted_at"] == nil {
		t.Fatal("source not stamped after the retry")
	}
	if k, _ := f.svc.Promote(ctx); k != 0 {
		t.Fatalf("a finished source was promoted again (%d)", k)
	}
}

// Without an LLM a queued promotion survives a restart: a new Service over
// the same database (nothing carried in memory) finishes the job from the
// payload the first process saved.
func TestHeuristicPromotionResumesAfterRestart(t *testing.T) {
	ctx := context.Background()
	const src = "the staging database is rebuilt every sunday night"
	f := newPromoteJobSvc(t, nil, src)
	putEpisodic(t, f.st, embedtest.New(testDims), "hot1", src, 5)
	if n, err := f.svc.Promote(ctx); err != nil || n != 0 {
		t.Fatalf("first run = %d, %v; want the write to fail", n, err)
	}

	*f.now = f.now.Add(jobBackoffMax + time.Second)
	restarted := New(f.st, embedtest.New(testDims), WithPromoteMinAccess(3), WithConsolidateMode(ConsolidateOff),
		WithSyncReinforce(), WithClock(func() time.Time { return *f.now }))
	ran, err := restarted.DrainJobs(ctx, store.JobPromote)
	if err != nil || ran != 1 {
		t.Fatalf("the worker of the restarted process ran %d jobs (%v), want 1", ran, err)
	}
	s, _ := f.st.Get(ctx, "ns", "hot1")
	if got := factsWithKey(t, f.st); len(got) != 1 || got[s.Metadata[promoteJobKey].(string)+":0"] != src {
		t.Fatalf("durable facts = %v", got)
	}
	if s.Metadata["promoted_at"] == nil || jobCount(t, f.st, store.JobPromote, store.JobPending) != 0 {
		t.Fatal("after the restart the source must be stamped and the job gone")
	}
}

// The job is enqueued only once every source of its batch is marked, so a
// worker that runs while the batch is still being claimed finds nothing and
// cannot run part of it.
func TestPromoteMidClaimWorkerRunsNoPartialBatch(t *testing.T) {
	ctx := context.Background()
	f := newPromoteJobSvc(t, nil, "")
	e := embedtest.New(testDims)
	putEpisodic(t, f.st, e, "a", "the build cache lives under /var/cache/ci", 5)
	putEpisodic(t, f.st, e, "b", "release notes are drafted on mondays", 5)

	marks, ranMid, pendingMid := 0, -1, -1
	f.st.onClaim = func() {
		marks++
		if marks == 1 {
			var err error
			if ranMid, err = f.svc.DrainJobs(ctx, store.JobPromote); err != nil {
				t.Errorf("drain mid-claim: %v", err)
			}
			pendingMid = jobCount(t, f.st, store.JobPromote, store.JobPending)
		}
	}
	n, err := f.svc.Promote(ctx)
	if err != nil || n != 2 {
		t.Fatalf("Promote = %d, %v; want both facts", n, err)
	}
	if marks != 2 || ranMid != 0 || pendingMid != 0 {
		t.Fatalf("marks=%d; a worker run after the first mark ran %d jobs with %d pending, want none", marks, ranMid, pendingMid)
	}
	a, _ := f.st.Get(ctx, "ns", "a")
	b, _ := f.st.Get(ctx, "ns", "b")
	key := a.Metadata[promoteJobKey]
	if key == nil || b.Metadata[promoteJobKey] != key || a.Metadata["promoted_at"] == nil || b.Metadata["promoted_at"] == nil {
		t.Fatalf("both sources must be claimed by one job and stamped: %v / %v", a.Metadata, b.Metadata)
	}
	if got := factsWithKey(t, f.st); len(got) != 2 {
		t.Fatalf("facts = %v, want one per source", got)
	}
}

// A source marked by a process that stopped before it enqueued the job is
// stranded: it carries a promote_job whose job does not exist. A later tick
// selects it again under a fresh key.
func TestPromoteReselectsStrandedSource(t *testing.T) {
	ctx := context.Background()
	const src = "the on-call rotation changes every wednesday"
	f := newPromoteJobSvc(t, nil, "")
	e := embedtest.New(testDims)
	putEpisodic(t, f.st, e, "a", src, 5)
	a, _ := f.st.Get(ctx, "ns", "a")
	a.Metadata = map[string]any{promoteJobKey: "lost"}
	a.Embedding, _ = embed.EmbedOne(ctx, e, a.Content)
	if err := f.st.Upsert(ctx, a); err != nil {
		t.Fatal(err)
	}

	if n, err := f.svc.Promote(ctx); err != nil || n != 1 {
		t.Fatalf("Promote = %d, %v; want the stranded source promoted", n, err)
	}
	a, _ = f.st.Get(ctx, "ns", "a")
	key, _ := a.Metadata[promoteJobKey].(string)
	if key == "" || key == "lost" || a.Metadata["promoted_at"] == nil {
		t.Fatalf("the stranded source must be claimed under a fresh key and stamped: %v", a.Metadata)
	}
	if got := factsWithKey(t, f.st); len(got) != 1 || got[key+":0"] != src {
		t.Fatalf("facts = %v", got)
	}
}

// seedClaimedSource stores source "a" below the access gate (only the job
// reaches it), marked by job "K" whose payload names sourceIDs.
func seedClaimedSource(t *testing.T, f promoteFixture, content, payload string) {
	t.Helper()
	ctx := context.Background()
	e := embedtest.New(testDims)
	putEpisodic(t, f.st, e, "a", content, 1)
	a, _ := f.st.Get(ctx, "ns", "a")
	a.Metadata = map[string]any{promoteJobKey: "K"}
	a.Embedding, _ = embed.EmbedOne(ctx, e, a.Content)
	a.Jobs = []memory.JobSpec{{Kind: string(store.JobPromote), Key: "K", Batch: true, Payload: []byte(payload)}}
	if err := f.st.Upsert(ctx, a); err != nil {
		t.Fatal(err)
	}
}

func TestPromoteJobIgnoresSourcesItNeverClaimed(t *testing.T) {
	ctx := context.Background()
	fd := &fakeDistiller{facts: []llm.Fact{{Content: "a fact", Summary: "f"}}}
	f := newPromoteJobSvc(t, fd, "")
	putEpisodic(t, f.st, embedtest.New(testDims), "b", "unclaimed source", 1)
	seedClaimedSource(t, f, "claimed source", `{"source_ids":["a","b"]}`)
	if _, err := f.svc.DrainJobs(ctx, store.JobPromote); err != nil {
		t.Fatal(err)
	}
	if fd.calls != 1 || len(fd.last.Episodes) != 1 || fd.last.Episodes[0].Content != "claimed source" {
		t.Fatalf("distilled %+v, want only the claimed source", fd.last.Episodes)
	}
	b, _ := f.st.Get(ctx, "ns", "b")
	if b.Metadata["promoted_at"] != nil {
		t.Fatal("an unclaimed source was stamped")
	}
}

func TestPromoteJobSkipsSourceInvalidatedAfterClaim(t *testing.T) {
	runClosedSourceJob(t, false, func(t *testing.T, f promoteFixture) {
		if err := f.st.ApplyVerdict(context.Background(), "ns", "a", store.Verdict{
			State: memory.ValidationInvalid, Reason: "refuted", At: *f.now}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestPromoteJobSkipsForgottenSource(t *testing.T) {
	runClosedSourceJob(t, true, func(t *testing.T, f promoteFixture) {
		if err := f.st.Delete(context.Background(), "ns", "a"); err != nil {
			t.Fatal(err)
		}
	})
}

// runClosedSourceJob checks that a queued job whose source was closed by
// remove while it waited completes and writes nothing, with or without an LLM.
func runClosedSourceJob(t *testing.T, gone bool, remove func(t *testing.T, f promoteFixture)) {
	t.Helper()
	for _, withLLM := range []bool{false, true} {
		name := "heuristic"
		if withLLM {
			name = "distiller"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			var fd *fakeDistiller
			var dist llm.Distiller
			if withLLM {
				fd = &fakeDistiller{facts: []llm.Fact{{Content: "a fact", Summary: "f"}}}
				dist = fd
			}
			f := newPromoteJobSvc(t, dist, "")
			seedClaimedSource(t, f, "the release branch is cut every thursday", `{"source_ids":["a"]}`)
			remove(t, f)
			if ran, err := f.svc.DrainJobs(ctx, store.JobPromote); err != nil || ran != 1 {
				t.Fatalf("DrainJobs = %d, %v; want the batch job run", ran, err)
			}
			if got := factsWithKey(t, f.st); len(got) != 0 {
				t.Fatalf("facts = %v, want none", got)
			}
			a, err := f.st.Get(ctx, "ns", "a")
			if gone {
				if !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("Get = %v, want ErrNotFound", err)
				}
			} else if err != nil || a.Metadata["promoted_at"] != nil {
				t.Fatalf("source = %v, %v; want it unstamped", a, err)
			}
			if jobCount(t, f.st, store.JobPromote, store.JobPending) != 0 {
				t.Fatal("the job must complete with nothing to do")
			}
			if fd != nil && fd.calls != 0 {
				t.Fatalf("distiller called %d times", fd.calls)
			}
		})
	}
}

func TestPromoteRetryNeverRewritesAnAppliedFact(t *testing.T) {
	const fact0, fact1 = "user prefers Go for services", "deploys happen on Tuesdays"
	// live returns the rows recall could see that hold content.
	live := func(t *testing.T, st store.Store, content string) []*memory.Memory {
		t.Helper()
		mems, err := st.List(context.Background(), "ns", store.Filter{
			Tiers: []memory.Tier{memory.TierSemantic, memory.TierProcedural}}, 100)
		if err != nil {
			t.Fatal(err)
		}
		var out []*memory.Memory
		for _, m := range mems {
			if m.Content == content {
				out = append(out, m)
			}
		}
		return out
	}
	cases := []struct {
		name      string
		preseed   bool                                            // fact 0's text is already a durable memory
		remove    func(t *testing.T, f promoteFixture, id string) // what happens to fact 0 between attempts
		wantLive0 int
	}{
		{name: "invalidated", remove: func(t *testing.T, f promoteFixture, id string) {
			if err := f.st.ApplyVerdict(context.Background(), "ns", id, store.Verdict{
				State: memory.ValidationInvalid, Reason: "refuted", At: *f.now}); err != nil {
				t.Fatal(err)
			}
		}, wantLive0: 0},
		{name: "forgotten", remove: func(t *testing.T, f promoteFixture, id string) {
			if err := f.st.Delete(context.Background(), "ns", id); err != nil {
				t.Fatal(err)
			}
		}, wantLive0: 0},
		{name: "dedup-folded", preseed: true, wantLive0: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			fd := &fakeDistiller{facts: []llm.Fact{{Content: fact0, Summary: "lang"}, {Content: fact1, Summary: "deploys"}}}
			f := newPromoteJobSvc(t, fd, fact1) // the first write of fact 1 fails
			e := embedtest.New(testDims)
			if c.preseed {
				put(t, f.st, e, "existing", fact0) // same fingerprint: Remember folds fact 0 into it
			}
			putEpisodic(t, f.st, e, "hot1", "wrote a lot of go code and deployed tuesday", 5)

			if n, err := f.svc.Promote(ctx); err != nil || n != 1 {
				t.Fatalf("first run = %d, %v; want fact 0 applied and fact 1 failed", n, err)
			}
			before := live(t, f.st, fact0)
			if len(before) != 1 {
				t.Fatalf("after the first run %d live rows hold fact 0, want 1", len(before))
			}
			if c.preseed && (before[0].ID != "existing" || len(factsWithKey(t, f.st)) != 0) {
				t.Fatalf("fixture: fact 0 was not folded into the existing memory (%s, keys %v)", before[0].ID, factsWithKey(t, f.st))
			}
			if c.remove != nil {
				c.remove(t, f, before[0].ID)
			}

			*f.now = f.now.Add(jobBackoffMax + time.Second)
			if n, err := f.svc.Promote(ctx); err != nil || n != 1 || fd.calls != 1 {
				t.Fatalf("retry = %d, %v, distills=%d; want fact 1 only, from the saved payload", n, err, fd.calls)
			}
			after := live(t, f.st, fact0)
			if len(after) != c.wantLive0 {
				t.Fatalf("%d live rows hold fact 0 after the retry, want %d: the retry wrote it again", len(after), c.wantLive0)
			}
			if c.preseed && (after[0].AccessCount != before[0].AccessCount || !after[0].UpdatedAt.Equal(before[0].UpdatedAt) ||
				(after[0].Confidence != nil && *after[0].Confidence != *before[0].Confidence)) {
				t.Fatalf("the retry touched the folded memory again: %+v -> %+v", before[0], after[0])
			}
			if got := live(t, f.st, fact1); len(got) != 1 {
				t.Fatalf("%d rows hold fact 1, want 1", len(got))
			}
			src, _ := f.st.Get(ctx, "ns", "hot1")
			if src.Metadata["promoted_at"] == nil || jobCount(t, f.st, store.JobPromote, store.JobPending) != 0 {
				t.Fatal("after the retry the source must be stamped and the job gone")
			}
			if n, _ := f.svc.Promote(ctx); n != 0 {
				t.Fatalf("a third run wrote %d facts", n)
			}
		})
	}
}

// A retry writes no fact whose source was invalidated or forgotten after the
// distill step: the sources a fact names are read again before it is written.
func TestPromoteRetrySkipsFactsOfSourcesClosedAfterDistill(t *testing.T) {
	const src = "the release branch is cut every thursday"
	closers := map[string]func(t *testing.T, f promoteFixture){
		"invalidated": func(t *testing.T, f promoteFixture) {
			if err := f.st.ApplyVerdict(context.Background(), "ns", "hot1", store.Verdict{
				State: memory.ValidationInvalid, Reason: "refuted", At: *f.now}); err != nil {
				t.Fatal(err)
			}
		},
		"forgotten": func(t *testing.T, f promoteFixture) {
			if err := f.st.Delete(context.Background(), "ns", "hot1"); err != nil {
				t.Fatal(err)
			}
		},
	}
	for _, withLLM := range []bool{false, true} {
		for cname, closeSrc := range closers {
			name := "heuristic/" + cname
			if withLLM {
				name = "distiller/" + cname
			}
			t.Run(name, func(t *testing.T) {
				ctx := context.Background()
				var dist llm.Distiller
				fact := src // the heuristic promotes a short markerless source whole
				if withLLM {
					fact = "releases are cut on thursdays"
					dist = &fakeDistiller{facts: []llm.Fact{{Content: fact, Summary: "release"}}}
				}
				f := newPromoteJobSvc(t, dist, fact) // the first write of the fact fails
				putEpisodic(t, f.st, embedtest.New(testDims), "hot1", src, 5)
				if n, err := f.svc.Promote(ctx); err != nil || n != 0 {
					t.Fatalf("first run = %d, %v; want the write to fail", n, err)
				}
				if jobCount(t, f.st, store.JobPromote, store.JobPending) != 1 {
					t.Fatal("fixture: the job must wait for a retry")
				}
				closeSrc(t, f)

				*f.now = f.now.Add(jobBackoffMax + time.Second)
				if n, err := f.svc.Promote(ctx); err != nil || n != 0 {
					t.Fatalf("retry = %d, %v; want nothing written", n, err)
				}
				if got := factsWithKey(t, f.st); len(got) != 0 {
					t.Fatalf("facts = %v, want none from a closed source", got)
				}
				if jobCount(t, f.st, store.JobPromote, store.JobPending) != 0 {
					t.Fatal("the job must complete with nothing to write")
				}
			})
		}
	}
}

// deleteAfterList deletes victim once, right after the first List returns, so
// promotion acts on a listing holding a row that no longer exists.
type deleteAfterList struct {
	store.Store
	victim string
}

func (d *deleteAfterList) List(ctx context.Context, ns string, f store.Filter, limit int) ([]*memory.Memory, error) {
	page, err := d.Store.List(ctx, ns, f, limit)
	if d.victim != "" {
		_ = d.Delete(ctx, ns, d.victim)
		d.victim = ""
	}
	return page, err
}

// The working-to-episodic retier reads each candidate again before writing
// it, so a row deleted after the listing is not re-inserted by the Upsert.
func TestPromoteRetierDoesNotResurrectADeletedRow(t *testing.T) {
	raw, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "p.db"), testDims)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	e := embedtest.New(testDims)
	base := time.Unix(1_700_000_000, 0).UTC()
	for _, id := range []string{"a", "b"} {
		vec, _ := embed.EmbedOne(context.Background(), e, "scratch "+id)
		if err := raw.Upsert(context.Background(), &memory.Memory{
			ID: id, Namespace: "ns", Tier: memory.TierWorking, Content: "scratch " + id, AccessCount: 5,
			CreatedAt: base, UpdatedAt: base, LastAccessedAt: base, Embedding: vec,
		}); err != nil {
			t.Fatal(err)
		}
	}
	st := &deleteAfterList{Store: raw, victim: "a"}
	fd := &fakeDistiller{}
	svc := New(st, e, WithDistiller(fd), WithPromoteMinAccess(3), WithConsolidateMode(ConsolidateOff),
		WithSyncReinforce(), WithClock(func() time.Time { return base }))
	if _, err := svc.Promote(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Get(context.Background(), "ns", "a"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted row came back: %v", err)
	}
	if m, err := raw.Get(context.Background(), "ns", "b"); err != nil || m.Tier != memory.TierEpisodic {
		t.Fatalf("live row not retiered: %v, %v", m, err)
	}
}
