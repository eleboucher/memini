package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// putTier stores a memory in an arbitrary tier; put only writes semantic ones.
func putTier(t *testing.T, st store.Store, e embed.Embedder, id, content string, tier memory.Tier) {
	t.Helper()
	vec, err := embed.EmbedOne(context.Background(), e, content)
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	now := time.Unix(1_700_000_000, 0).UTC()
	m := &memory.Memory{
		ID: id, Namespace: "ns", Tier: tier, Content: content,
		CreatedAt: now, UpdatedAt: now, LastAccessedAt: now, Embedding: vec,
	}
	if err := st.Upsert(context.Background(), m); err != nil {
		t.Fatalf("upsert %s: %v", id, err)
	}
}

// A decision may only act on a memory the consolidator was shown. An episodic
// memory is never offered (candidates are durable tiers only), so a decision
// naming one is a model error or an injected instruction and must change
// nothing.
func TestConsolidateOneRejectsNonCandidateTarget(t *testing.T) {
	for _, action := range []llm.Action{llm.ActionUpdate, llm.ActionSupersede} {
		t.Run(string(action), func(t *testing.T) {
			fc := &recordingConsolidator{}
			mx := newCountingMetrics()
			svc, st := newAsyncSvc(t, fc, 0.5, mx)
			e := embedtest.New(testDims)
			put(t, st, e, "a", "the sky is green")
			b := put(t, st, e, "b", "the sky is blue")
			putTier(t, st, e, "private", "a note that was never offered", memory.TierEpisodic)
			fc.dec = llm.Decision{Action: action, Target: "private", Content: "overwritten"}

			svc.consolidateOne(context.Background(), consolidateJob{namespace: "ns", id: b.ID})

			got, err := st.Get(context.Background(), "ns", "private")
			if err != nil {
				t.Fatalf("get private: %v", err)
			}
			if got.Content != "a note that was never offered" || got.SupersededBy != nil {
				t.Errorf("non-candidate was modified: content=%q superseded_by=%v", got.Content, got.SupersededBy)
			}
			src, err := st.Get(context.Background(), "ns", b.ID)
			if err != nil {
				t.Fatalf("get b: %v", err)
			}
			if src.SupersededBy != nil {
				t.Errorf("source was tombstoned onto a non-candidate: %v", *src.SupersededBy)
			}
			if mx.results["error"] != 1 {
				t.Errorf("rejected decision should count as an error, got %v", mx.results)
			}
		})
	}
}

func TestConsolidateSyncRejectsNonCandidateTarget(t *testing.T) {
	fc := &recordingConsolidator{}
	svc, st := newAsyncSvc(t, fc, 0, nil)
	svc.consolidateMode = ConsolidateSync
	e := embedtest.New(testDims)
	put(t, st, e, "a", "the sky is green")
	putTier(t, st, e, "private", "a note that was never offered", memory.TierEpisodic)
	fc.dec = llm.Decision{Action: llm.ActionUpdate, Target: "private", Content: "overwritten"}

	m, err := svc.Remember(context.Background(), RememberInput{
		Namespace: "ns", Content: "the sky is blue", Tier: memory.TierSemantic,
	})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	if m.ID == "private" || m.Content != "the sky is blue" {
		t.Errorf("write should be stored as its own memory, got id=%s content=%q", m.ID, m.Content)
	}
	got, err := st.Get(context.Background(), "ns", "private")
	if err != nil {
		t.Fatalf("get private: %v", err)
	}
	if got.Content != "a note that was never offered" {
		t.Errorf("non-candidate was overwritten: %q", got.Content)
	}
}

func TestConsolidateOneDropsNonCandidateLinks(t *testing.T) {
	fc := &recordingConsolidator{}
	svc, st := newAsyncSvc(t, fc, 0.5, nil)
	e := embedtest.New(testDims)
	a := put(t, st, e, "a", "the sky is green")
	b := put(t, st, e, "b", "the sky is blue")
	fc.dec = llm.Decision{Action: llm.ActionNew, LinkedIDs: []string{"ghost", a.ID}}

	svc.consolidateOne(context.Background(), consolidateJob{namespace: "ns", id: b.ID})

	got, err := st.Get(context.Background(), "ns", b.ID)
	if err != nil {
		t.Fatalf("get b: %v", err)
	}
	if !slices.Equal(got.LinkedMemoryIDs, []string{a.ID}) {
		t.Errorf("linked ids = %v, want only the offered candidate %s", got.LinkedMemoryIDs, a.ID)
	}
}

func TestConsolidateOneRejectsOversizedMerge(t *testing.T) {
	fc := &recordingConsolidator{}
	svc, st := newAsyncSvc(t, fc, 0.5, nil)
	e := embedtest.New(testDims)
	a := put(t, st, e, "a", "the sky is green")
	b := put(t, st, e, "b", "the sky is blue")
	fc.dec = llm.Decision{Action: llm.ActionUpdate, Target: a.ID, Content: strings.Repeat("filler ", 500)}

	svc.consolidateOne(context.Background(), consolidateJob{namespace: "ns", id: b.ID})

	got, err := st.Get(context.Background(), "ns", a.ID)
	if err != nil {
		t.Fatalf("get a: %v", err)
	}
	if got.Content != "the sky is green" {
		t.Errorf("oversized merge was applied: %d bytes", len(got.Content))
	}
}

// An update rewrites the target in place, so the text it replaces is recorded
// in the activity log first.
func TestConsolidateUpdateRecordsPriorContent(t *testing.T) {
	fc := &recordingConsolidator{}
	svc, st := newAsyncSvc(t, fc, 0.5, nil)
	svc.eventLogOn, svc.syncEventLog = true, true
	e := embedtest.New(testDims)
	a := put(t, st, e, "a", "the sky is green")
	b := put(t, st, e, "b", "the sky is blue")
	fc.dec = llm.Decision{Action: llm.ActionUpdate, Target: a.ID, Content: "the sky is azure"}

	svc.consolidateOne(context.Background(), consolidateJob{namespace: "ns", id: b.ID})

	page, err := svc.Events(context.Background(), EventsInput{Namespace: "ns", Kinds: []store.EventKind{store.EventUpdate}})
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	if len(page.Events) != 1 {
		t.Fatalf("want one update event, got %d", len(page.Events))
	}
	ev := page.Events[0]
	if ev.Detail["prior_content"] != "the sky is green" {
		t.Errorf("prior_content = %v, want the replaced text", ev.Detail["prior_content"])
	}
	if len(ev.Memories) != 1 || ev.Memories[0].ID != a.ID {
		t.Errorf("event should be recorded against the target %s, got %+v", a.ID, ev.Memories)
	}
}

func TestDedupLLMMergeRejectsNonCandidateTarget(t *testing.T) {
	fc := &recordingConsolidator{}
	svc, st := newAsyncSvc(t, fc, 0, nil)
	e := embedtest.New(testDims)
	a := put(t, st, e, "a", "the sky is green")
	putTier(t, st, e, "private", "a note that was never offered", memory.TierEpisodic)
	m := &memory.Memory{Namespace: "ns", Tier: memory.TierSemantic, Content: "the sky is blue"}
	above := []store.Scored{{Memory: a, Score: 0.9}}

	for _, action := range []llm.Action{llm.ActionUpdate, llm.ActionSupersede} {
		fc.dec = llm.Decision{Action: action, Target: "private", Content: "overwritten"}
		if hit, sid := svc.dedupLLMMerge(context.Background(), m, above); hit != nil || sid != "" {
			t.Errorf("%s: non-candidate target accepted: hit=%v supersede=%q", action, hit, sid)
		}
	}
	got, err := st.Get(context.Background(), "ns", "private")
	if err != nil {
		t.Fatalf("get private: %v", err)
	}
	if got.Content != "a note that was never offered" {
		t.Errorf("non-candidate was overwritten: %q", got.Content)
	}
}

func scoredIDs(prefix string, n int) []store.Scored {
	out := make([]store.Scored, n)
	for i := range out {
		out[i] = store.Scored{Memory: &memory.Memory{ID: fmt.Sprintf("%s%d", prefix, i)}}
	}
	return out
}

// The cap must not starve the keyword leg: it exists to catch value-swap
// contradictions the vector leg ranks low, so a full vector leg still leaves
// room for keyword-only hits. The top vector hit stays first for the gate.
func TestFuseCandidatesCapsAndKeepsBothLegs(t *testing.T) {
	// v0 is the memory itself, as in the async path where it tops its own
	// vector search. The keyword leg leads with a hit the vector leg lacks,
	// scored on the keyword scale.
	vec := scoredIDs("v", 11)
	for i := range vec {
		vec[i].Score = 0.9
	}
	kw := scoredIDs("k", 10)
	for i := range kw {
		kw[i].Score = 12.5
	}
	kw = append(kw[:1:1], append([]store.Scored{{Memory: vec[1].Memory, Score: 12.5}}, kw[1:]...)...)

	out := fuseCandidates(vec, kw, "v0", consolidateCandidates)

	if len(out) != consolidateCandidates {
		t.Fatalf("got %d candidates, want %d", len(out), consolidateCandidates)
	}
	if out[0].Memory.ID != "v1" || out[0].Score != 0.9 {
		t.Errorf("first candidate = %s (score %v), want the vector leg's v1 at 0.9", out[0].Memory.ID, out[0].Score)
	}
	seen := map[string]int{}
	kwOnly := 0
	for _, c := range out {
		seen[c.Memory.ID]++
		if strings.HasPrefix(c.Memory.ID, "k") {
			kwOnly++
		}
	}
	if seen["v0"] != 0 {
		t.Error("the excluded memory was offered")
	}
	for id, n := range seen {
		if n > 1 {
			t.Errorf("candidate %s offered %d times", id, n)
		}
	}
	if kwOnly == 0 {
		t.Error("no keyword-only candidate survived the cap")
	}
}

func TestConsolidatePromptIsBounded(t *testing.T) {
	fc := &recordingConsolidator{dec: llm.Decision{Action: llm.ActionNew}}
	svc, st := newAsyncSvc(t, fc, 0, nil)
	e := embedtest.New(testDims)
	long := strings.Repeat(" and the sky is very wide", 400)
	for i := range 25 {
		put(t, st, e, fmt.Sprintf("m%d", i), fmt.Sprintf("the sky is shade %d%s", i, long))
	}
	put(t, st, e, "new", "the sky is blue")

	svc.consolidateOne(context.Background(), consolidateJob{namespace: "ns", id: "new"})

	if fc.called != 1 {
		t.Fatalf("consolidator called %d times, want 1", fc.called)
	}
	if n := len(fc.last.Candidates); n == 0 || n > consolidateCandidates {
		t.Fatalf("offered %d candidates, want 1..%d", n, consolidateCandidates)
	}
	for _, c := range fc.last.Candidates {
		if n := utf8.RuneCountInString(c.Content); n > consolidateCandidateRunes {
			t.Errorf("candidate %s sent with %d runes, over the %d cap", c.ID, n, consolidateCandidateRunes)
		}
	}
}

// A merge written from a truncated view of the target would drop the part of
// the target the model never saw, so such an update is refused.
func TestConsolidateRefusesUpdateOfTruncatedTarget(t *testing.T) {
	fc := &recordingConsolidator{}
	mx := newCountingMetrics()
	svc, st := newAsyncSvc(t, fc, 0, mx)
	e := embedtest.New(testDims)
	full := "the sky is green" + strings.Repeat(" and the sky is very wide", 400)
	a := put(t, st, e, "a", full)
	b := put(t, st, e, "b", "the sky is green today")
	fc.dec = llm.Decision{Action: llm.ActionUpdate, Target: a.ID, Content: "the sky is green"}

	svc.consolidateOne(context.Background(), consolidateJob{namespace: "ns", id: b.ID})

	got, err := st.Get(context.Background(), "ns", a.ID)
	if err != nil {
		t.Fatalf("get a: %v", err)
	}
	if got.Content != full {
		t.Errorf("truncated target was overwritten with %d bytes", len(got.Content))
	}
	if mx.results["skipped_truncated"] != 1 || mx.results["error"] != 0 {
		t.Errorf("results = %v, want one skipped_truncated and no error", mx.results)
	}
}

// The async consolidation call already asks the model for an importance
// score. Keeping it means the importance-backfill job has nothing left to
// rate on these rows.
func TestConsolidateOneKeepsImportanceOnNewAndSupersede(t *testing.T) {
	for _, action := range []llm.Action{llm.ActionNew, llm.ActionSupersede} {
		t.Run(string(action), func(t *testing.T) {
			fc := &recordingConsolidator{}
			svc, st := newAsyncSvc(t, fc, 0.5, nil)
			e := embedtest.New(testDims)
			a := put(t, st, e, "a", "the sky is green")
			b := put(t, st, e, "b", "the sky is blue")
			b.Importance = memory.SeedImportance(b.Tier)
			if err := st.Upsert(context.Background(), b); err != nil {
				t.Fatalf("upsert: %v", err)
			}
			fc.dec = llm.Decision{Action: action, Importance: new(0.8)}
			if action == llm.ActionSupersede {
				fc.dec.Target = a.ID
			}

			svc.consolidateOne(context.Background(), consolidateJob{namespace: "ns", id: b.ID})

			got, err := st.Get(context.Background(), "ns", b.ID)
			if err != nil {
				t.Fatalf("get b: %v", err)
			}
			if got.AssessedImportance == nil || *got.AssessedImportance != 0.8 {
				t.Fatalf("assessed importance = %v, want 0.8", got.AssessedImportance)
			}
			if !got.UpdatedAt.Equal(b.UpdatedAt) {
				t.Errorf("stamping an assessment bumped updated_at: %v -> %v", b.UpdatedAt, got.UpdatedAt)
			}
			owed, err := maintenance.AssessImportancePreview(context.Background(), st,
				maintenance.AssessOptions{}, b.CreatedAt.Add(2*time.Hour))
			if err != nil {
				t.Fatalf("assess preview: %v", err)
			}
			if owed != 0 {
				t.Errorf("the importance backfill would still rate %d rows", owed)
			}
		})
	}
}

// A row whose importance the caller chose is not the model's to rate.
func TestConsolidateOneLeavesCallerImportanceAlone(t *testing.T) {
	fc := &recordingConsolidator{dec: llm.Decision{Action: llm.ActionNew, Importance: new(0.8)}}
	svc, st := newAsyncSvc(t, fc, 0.5, nil)
	e := embedtest.New(testDims)
	put(t, st, e, "a", "the sky is green")
	b := put(t, st, e, "b", "the sky is blue")
	b.Importance = 0.33
	if err := st.Upsert(context.Background(), b); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	svc.consolidateOne(context.Background(), consolidateJob{namespace: "ns", id: b.ID})

	got, err := st.Get(context.Background(), "ns", b.ID)
	if err != nil {
		t.Fatalf("get b: %v", err)
	}
	if got.AssessedImportance != nil {
		t.Errorf("assessment %v stamped over a caller-chosen importance", *got.AssessedImportance)
	}
}
