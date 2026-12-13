package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// consolidateCandidates is how many near-neighbours are offered to the LLM when
// deciding whether a new memory is novel, a refinement, or a contradiction.
// 10 matches mem0's candidate count; the LLM needs enough context to find the
// actual match when it ranks below the nearest by vector similarity alone.
const consolidateCandidates = 10

// consolidateCandidateRunes bounds each candidate's text in the consolidation
// prompt, so one very long memory cannot crowd out the rest or blow the
// model's context. A candidate cut to fit can still be superseded or linked,
// but not merged into: see askConsolidator.
const consolidateCandidateRunes = 2000

// Bounds on what a consolidator decision may write, in runes.
const (
	// A merge of two restatements has no reason to be much longer than both
	// together: past twice their combined length (plus slack for very short
	// inputs) the reply is treated as runaway output and discarded.
	mergeGrowthFactor = 2
	mergeSlackRunes   = 200
	// maxDecisionSummaryRunes bounds the one-line summary; a longer one is
	// dropped and the target keeps the summary it has.
	maxDecisionSummaryRunes = 500
	// maxPriorContentRunes bounds the replaced text kept in the activity log.
	maxPriorContentRunes = 8000
)

// Async-consolidation tuning.
const (
	defaultConsolidateQueueCap = 1024
	consolidateDrainTimeout    = 30 * time.Second
	// consolidateJobTimeout bounds one async consolidation job (LLM call +
	// re-embed + store writes) so a hung provider cannot stall the worker and
	// back the queue up behind it.
	consolidateJobTimeout = 60 * time.Second
)

// ConsolidateMode selects how the opt-in LLM consolidation pipeline runs.
type ConsolidateMode string

const (
	// ConsolidateAsync stores writes immediately and consolidates in the
	// background — writes never block on the LLM. The default.
	ConsolidateAsync ConsolidateMode = "async"
	// ConsolidateSync consolidates before returning, so a write reflects its
	// dedup/supersede outcome immediately (read-your-consolidated-writes).
	ConsolidateSync ConsolidateMode = "sync"
	// ConsolidateOff disables consolidation even when a consolidator is set.
	ConsolidateOff ConsolidateMode = "off"
)

// consolidateJob identifies an already-stored memory awaiting background
// consolidation.
type consolidateJob struct {
	namespace string
	id        string
	// flush, when non-nil, marks a sentinel job: the worker closes it instead
	// of consolidating, signalling that every job queued before it has been
	// processed.
	flush chan struct{}
}

// StartConsolidator runs the background consolidation worker until ctx is
// cancelled, then drains queued jobs within a bounded timeout. It is a no-op
// unless the service was built with a consolidator in async mode over a store
// without a JobStore (with one, RunJobWorker runs consolidation). Call once,
// typically in its own goroutine.
func (s *Service) StartConsolidator(ctx context.Context) {
	if s.consolidateQueue == nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			s.drainConsolidate()
			return
		case job := <-s.consolidateQueue:
			if job.flush != nil {
				close(job.flush)
				continue
			}
			s.metrics.ConsolidateQueueDepth(len(s.consolidateQueue))
			// Detach from the worker ctx so an in-flight job survives shutdown,
			// but bound it so a hung provider cannot park the worker forever.
			jobCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), consolidateJobTimeout)
			s.consolidateOne(jobCtx, job)
			cancel()
		}
	}
}

// drainConsolidate processes any remaining queued jobs after shutdown, bounded
// by consolidateDrainTimeout.
func (s *Service) drainConsolidate() {
	ctx, cancel := context.WithTimeout(context.Background(), consolidateDrainTimeout)
	defer cancel()
	for {
		select {
		case job := <-s.consolidateQueue:
			if job.flush != nil {
				close(job.flush)
				continue
			}
			s.consolidateOne(ctx, job)
			if ctx.Err() != nil {
				return
			}
		default:
			return
		}
	}
}

// FlushConsolidation blocks until every consolidation job queued before the
// call has been processed. Intended for benches and tests that must let
// consolidation settle before measuring.
//
// With a JobStore it runs the due consolidation jobs itself, then waits for
// any the job worker is running; it needs no running worker. A job that failed
// and is backing off is not due, so it is not waited for. Without a JobStore
// it is a no-op unless there is an async consolidator, and needs
// StartConsolidator running (otherwise it waits until ctx is done).
func (s *Service) FlushConsolidation(ctx context.Context) error {
	if _, ok := s.jobStore(); ok {
		if _, err := s.DrainJobs(ctx, store.JobConsolidate); err != nil {
			return err
		}
		return s.jobsInFlight.wait(ctx)
	}
	if s.consolidateQueue == nil {
		return nil
	}
	done := make(chan struct{})
	select {
	case s.consolidateQueue <- consolidateJob{flush: done}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// enqueueConsolidate queues a stored memory for background consolidation,
// dropping the job (best-effort) if the queue is saturated. With a JobStore
// the job is already a committed row (see attachConsolidateJob), so this only
// wakes the job worker.
func (s *Service) enqueueConsolidate(namespace, id string) {
	if _, ok := s.jobStore(); ok {
		s.kickJobs()
		return
	}
	if s.consolidateQueue == nil {
		return
	}
	select {
	case s.consolidateQueue <- consolidateJob{namespace: namespace, id: id}:
		s.metrics.ConsolidateQueueDepth(len(s.consolidateQueue))
	default:
		slog.Warn("consolidation queue full, dropping job", "namespace", namespace, "id", id)
		s.metrics.ConsolidateResult("dropped")
	}
}

// candidates returns the near-neighbour durable memories offered to the LLM for
// consolidation, optionally excluding excludeID (the memory itself, once stored).
// Uses hybrid retrieval: vector search for semantic similarity + keyword search
// for shared terms, fused via dedup-by-ID. Vector-only misses value-swap
// contradictions ("Postmark"→"SES") that share keywords but have different
// embeddings; the keyword leg catches those.
func (s *Service) candidates(ctx context.Context, m *memory.Memory, excludeID string) ([]store.Scored, error) {
	limit := consolidateCandidates
	if excludeID != "" {
		limit++ // room to drop the self-match
	}
	// ExcludeMetadata drops handoffs: they are procedural, so they would
	// otherwise be offered to the consolidator as neighbors of an ordinary
	// procedural write, which can merge content into one (ActionUpdate) or
	// tombstone it (ActionSupersede). A session prompt is not a claim to be
	// reconciled, and losing one to an unrelated write is silent data loss.
	f := store.Filter{Tiers: []memory.Tier{memory.TierSemantic, memory.TierProcedural},
		ExcludeMetadata: handoffExclusion(), Now: s.now()}

	// Vector leg: semantic similarity.
	vecCands, err := s.store.VectorSearch(ctx, m.Namespace, m.Embedding, f, limit)
	if err != nil {
		return nil, err
	}

	// Keyword leg: shared terms (BM25/FTS5). Catches value-swap contradictions
	// that share keywords but have different embeddings.
	kwCands, err := s.store.KeywordSearch(ctx, m.Namespace, m.Content, f, limit)
	if err != nil {
		// Best-effort: if keyword search fails, use vector results alone.
		kwCands = nil
	}

	return fuseCandidates(vecCands, kwCands, excludeID, consolidateCandidates), nil
}

// fuseCandidates merges the two legs into at most limit candidates, dropping
// excludeID and duplicates. It alternates between the legs, vector first, so
// the best vector hit that is not excludeID stays at index 0 (gated reads its
// score) and a full vector leg cannot push every keyword-only hit past the
// cap. The legs' scores are on different scales, so they are not compared.
func fuseCandidates(vec, kw []store.Scored, excludeID string, limit int) []store.Scored {
	isSelf := func(c store.Scored) bool { return c.Memory.ID == excludeID }
	legs := [][]store.Scored{
		slices.DeleteFunc(slices.Clone(vec), isSelf),
		slices.DeleteFunc(slices.Clone(kw), isSelf),
	}
	seen := make(map[string]struct{}, limit)
	out := make([]store.Scored, 0, limit)
	for i := 0; i < max(len(legs[0]), len(legs[1])) && len(out) < limit; i++ {
		for _, leg := range legs {
			if i >= len(leg) || len(out) >= limit {
				continue
			}
			if _, dup := seen[leg[i].Memory.ID]; dup {
				continue
			}
			seen[leg[i].Memory.ID] = struct{}{}
			out = append(out, leg[i])
		}
	}
	return out
}

// ConsolidateScoreFloor is the lowest score a vector candidate can have when
// embeddings are unit-norm: both stores score 1/(1+d) over L2 distance, and
// two unit vectors are at most 2 apart. A consolidation gate at or below it
// lets every write that has a vector neighbour through to the LLM.
const ConsolidateScoreFloor = 1.0 / 3

// gated reports whether the candidate set is too dissimilar to be worth an LLM
// call, and counts the verdict. cands must be best-first.
func (s *Service) gated(cands []store.Scored) bool {
	skip := len(cands) == 0 || cands[0].Score < s.consolidateMinScore
	s.metrics.ConsolidateGate(!skip)
	return skip
}

// errConsolidateSkipped is askConsolidator's answer when the decision must not
// be applied and asking again would give the same answer (an update whose
// target the prompt showed only in part). The write stays as it is; a durable
// job treats it as done, not as a failure to retry.
var errConsolidateSkipped = errors.New("consolidation skipped")

// askConsolidator builds the LLM input from cands and returns its decision. A
// transient LLM error is logged, counted and returned so the caller can fall
// back gracefully (sync) or retry the job (async); errConsolidateSkipped is
// returned for a decision skipped for good.
func (s *Service) askConsolidator(ctx context.Context, m *memory.Memory, cands []store.Scored) (llm.Decision, error) {
	in := llm.Input{New: m.Content, Tier: string(m.Tier)}
	cut := map[string]bool{}
	for _, c := range cands {
		content := clipRunes(c.Memory.Content, consolidateCandidateRunes)
		cut[c.Memory.ID] = len(content) < len(c.Memory.Content)
		in.Candidates = append(in.Candidates, llm.Candidate{ID: c.Memory.ID, Content: content})
	}
	dec, err := s.consolidator.Consolidate(ctx, in)
	if err == nil {
		dec, err = vetDecision(dec, in.New, in.Candidates)
	}
	if err != nil {
		// LLM is best-effort; a transient failure must not lose the write.
		slog.WarnContext(ctx, "consolidation failed, storing raw", "err", err)
		s.metrics.ConsolidateResult("error")
		return llm.Decision{}, err
	}
	if dec.Action == llm.ActionUpdate && cut[dec.Target] {
		// The merged text was written from a partial view of the target;
		// applying it would drop the part the model never saw.
		slog.DebugContext(ctx, "consolidation update skipped, target was truncated in the prompt, storing raw",
			"target", dec.Target)
		s.metrics.ConsolidateResult("skipped_truncated")
		return llm.Decision{}, errConsolidateSkipped
	}
	return dec, nil
}

// vetDecision checks a consolidator decision against the candidates it was
// shown, so a confused or prompt-injected model cannot reach past them: an
// update or supersede must name an offered candidate, linked IDs outside the
// offered set are dropped, and a merge far longer than its inputs is refused.
// An error means the decision must not be applied at all.
func vetDecision(dec llm.Decision, newContent string, offered []llm.Candidate) (llm.Decision, error) {
	byID := make(map[string]string, len(offered))
	for _, c := range offered {
		byID[c.ID] = c.Content
	}
	var linked []string
	for _, id := range dec.LinkedIDs {
		if _, ok := byID[id]; ok {
			linked = append(linked, id)
		}
	}
	dec.LinkedIDs = linked
	if utf8.RuneCountInString(dec.Summary) > maxDecisionSummaryRunes {
		dec.Summary = ""
	}
	if dec.Action == llm.ActionNew || dec.Target == "" {
		return dec, nil
	}
	target, ok := byID[dec.Target]
	if !ok {
		return llm.Decision{}, fmt.Errorf("consolidator named target %q, which was not an offered candidate", dec.Target)
	}
	if dec.Action == llm.ActionUpdate {
		limit := mergeGrowthFactor*(utf8.RuneCountInString(newContent)+utf8.RuneCountInString(target)) + mergeSlackRunes
		if n := utf8.RuneCountInString(dec.Content); n > limit {
			return llm.Decision{}, fmt.Errorf("consolidator returned a %d-rune merge for target %q, over the %d-rune bound", n, dec.Target, limit)
		}
	}
	return dec, nil
}

// clipRunes cuts s to at most n runes.
func clipRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// logConsolidatedUpdate records a consolidation update in the activity log
// together with the text it replaced. An update rewrites the target in place
// and nothing else keeps the earlier wording.
func (s *Service) logConsolidatedUpdate(ctx context.Context, target *memory.Memory, prior string) {
	detail := writeOutcomeDetail(target.Tier, "", nil)
	detail["consolidated"] = true
	detail["prior_content"] = clipRunes(prior, maxPriorContentRunes)
	s.logMemoryEvent(ctx, store.EventUpdate, target.Namespace, target, detail)
}

// consolidateSync runs the LLM pipeline for a new durable memory m that has not
// yet been stored. It returns (result, true, nil) when it fully handles the
// write (update/supersede), or (nil, false, nil) to fall through to a normal
// insert.
//
// callerImportance says the write carried an importance its caller chose (see
// explicitImportance), which bars the consolidator from stamping an assessment
// over it — the resolve step already cleared one, and this runs after it.
func (s *Service) consolidateSync(
	ctx context.Context, m *memory.Memory, callerImportance bool,
) (*memory.Memory, bool, error) {
	cands, err := s.candidates(ctx, m, "")
	if err != nil {
		// Consolidation is an enhancement, not part of storing the memory.
		// handled=false means "fall through to a normal insert", which is
		// exactly what the async twin does on the same failure.
		slog.WarnContext(ctx, "remember: consolidate search failed, storing without consolidation",
			"namespace", m.Namespace, "err", err)
		s.metrics.ConsolidateResult("error")
		return nil, false, nil
	}
	if s.gated(cands) {
		s.metrics.ConsolidateResult("gated")
		return nil, false, nil
	}
	dec, err := s.askConsolidator(ctx, m, cands)
	if err != nil {
		return nil, false, nil
	}

	m.LinkedMemoryIDs = dec.LinkedIDs
	// Covers the two branches that persist m itself (new, supersede); an update
	// discards m and stamps the target instead.
	if !callerImportance {
		stampAssessedImportance(m, dec)
	}

	switch dec.Action {
	case llm.ActionUpdate:
		return s.applyUpdate(ctx, m, dec)
	case llm.ActionSupersede:
		return s.applySupersede(ctx, m, dec)
	default: // ActionNew
		s.metrics.ConsolidateResult("new")
		return nil, false, nil
	}
}

// applyUpdate merges the new memory into an existing target, re-embedding the
// merged content. Falls through to a normal insert if the target is gone.
func (s *Service) applyUpdate(ctx context.Context, m *memory.Memory, dec llm.Decision) (*memory.Memory, bool, error) {
	if dec.Target == "" {
		s.metrics.ConsolidateResult("noop")
		return nil, false, nil
	}

	content := dec.Content
	if content == "" {
		content = m.Content
	}
	// Embed the merged content before reading the target: the embedding does not
	// depend on the target's stored state, so doing it first keeps the slow
	// network call out of the target's read-modify-write window (Get → mutate →
	// Upsert then stays in-memory).
	vec, err := s.embedBounded(ctx, s.indexText(content))
	if err != nil {
		// This bypassed the write path's degrade contract entirely: a flaky
		// embedder that answered the first embed and failed this one turned a
		// storable write into a 500. Fall through to a normal insert instead —
		// the memory is kept, just unmerged.
		slog.WarnContext(ctx, "remember: re-embedding the merged memory failed, storing it unmerged",
			"namespace", m.Namespace, "target", dec.Target, "err", err)
		s.metrics.ConsolidateResult("error")
		return nil, false, nil
	}
	target, err := s.store.Get(ctx, m.Namespace, dec.Target)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if invalidOrClosed(target, s.now()) {
		// Closed while the LLM decided: store m as its own memory rather than
		// rewrite a row a verdict took out of recall.
		s.metrics.ConsolidateResult("new")
		return nil, false, nil
	}
	if ranksBelow(m, target) {
		// Less trusted text never rewrites a more trusted fact: store m as a
		// new memory linked to the target, the same fall-through as ActionNew.
		linkTo(m, target.ID)
		s.metrics.ConsolidateResult("new")
		return nil, false, nil
	}
	prior := target.Content
	target.Content = content
	if dec.Summary != "" {
		target.Summary = dec.Summary
	}
	now := s.now()
	target.UpdatedAt = now
	target.Embedding = vec
	// Merging a new observation into an existing fact corroborates it: raise its
	// confidence one logistic step from its lazily-decayed current value.
	if target.Tier.Term() == memory.LongTerm && target.Confidence != nil {
		grown := memory.GrowConfidence(target.EffectiveConfidence(now))
		target.Confidence = &grown
	}
	stampAssessedImportance(target, dec)
	if err := s.store.Upsert(s.withRevisionCause(ctx, store.RevisionConsolidate, "merged "+m.ID), target); err != nil {
		return nil, false, err
	}
	s.logConsolidatedUpdate(ctx, target, prior)
	s.metrics.ConsolidateResult("update")
	return target, true, nil
}

// stampAssessedImportance records the consolidator's self-assessed importance on
// m, clamped to the storable range. A model that omitted the key leaves whatever
// assessment m already carries untouched, and so does a memory whose importance
// is not the system's to judge (see assessable).
func stampAssessedImportance(m *memory.Memory, dec llm.Decision) {
	if dec.Importance == nil || !assessable(m) {
		return
	}
	a := clampAssessedImportance(*dec.Importance)
	m.AssessedImportance = &a
}

// assessable reports whether the LLM may rate m's importance. It may when m
// already carries an assessment — by the write-time invariant such a row was
// never given an explicit importance, so this only refreshes an earlier rating —
// or when m still sits at its untouched tier seed. Any other value is either a
// caller's own signal or a quarantine zero, and an assessment would override it:
// EffectiveImportance reads the assessment first.
func assessable(m *memory.Memory) bool {
	if m.Metadata["quarantined"] == true {
		return false
	}
	return m.AssessedImportance != nil || m.Importance == memory.SeedImportance(m.Tier)
}

// applySupersede stores the new memory and tombstones the contradicted target.
func (s *Service) applySupersede(ctx context.Context, m *memory.Memory, dec llm.Decision) (*memory.Memory, bool, error) {
	if err := s.store.Upsert(ctx, m); err != nil {
		return nil, false, err
	}
	if dec.Target != "" {
		if err := s.store.SetSuperseded(ctx, m.Namespace, dec.Target, m.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			// Best-effort rollback: remove the new memory so we don't leave both
			// live. A contradiction has different content, so fsck's duplicate
			// detection won't flag the pair — a failed rollback is the one
			// moment we know contradictory state was left behind.
			if delErr := s.store.Delete(ctx, m.Namespace, m.ID); delErr != nil && !errors.Is(delErr, store.ErrNotFound) {
				slog.WarnContext(ctx, "consolidate: supersede rollback failed; contradictory memories left live",
					"namespace", m.Namespace, "new_id", m.ID, "target_id", dec.Target, "err", delErr)
			}
			return nil, false, err
		}
	}
	s.metrics.ConsolidateResult("supersede")
	return m, true, nil
}

// consolidateOne runs the consolidation pipeline for an already-stored memory
// (the in-memory queue's path). Failures are logged and counted by
// consolidateStored; nothing retries them here.
func (s *Service) consolidateOne(ctx context.Context, job consolidateJob) {
	_ = s.consolidateStored(ctx, job.namespace, job.id, "")
}

// consolidateStored runs the consolidation pipeline for an already-stored
// memory. Because the memory exists, update/supersede operate relative to it:
// an update merges into the target and tombstones this record; a supersede
// tombstones the target pointing at this record.
//
// It returns an error exactly where it records ConsolidateResult("error")
// (store read, re-embed, candidate search, consolidator call, target write),
// so a durable job retries those, and nil for every outcome a retry would
// only repeat: a memory gone, tombstoned or validity-closed, a gated search,
// a decision applied or found moot.
//
// writtenAs is the authorship the memory had when its job was queued ("" when
// unknown). It only lowers the rank the merge is judged at (see asyncUpdate);
// it is never written onto the memory.
func (s *Service) consolidateStored(ctx context.Context, namespace, id string, writtenAs memory.Authorship) error {
	m, err := s.store.Get(ctx, namespace, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil // deleted before we got to it
	}
	if err != nil {
		slog.WarnContext(ctx, "consolidate: get memory", "err", err)
		s.metrics.ConsolidateResult("error")
		return err
	}
	if m.SupersededBy != nil {
		return nil // already tombstoned by another path
	}
	if invalidOrClosed(m, s.now()) {
		// Closed after it was queued, which for a durable job can be hours:
		// never merge or link closed text.
		return nil
	}
	// Get omits the embedding; re-embed to search for candidates. The embedder
	// cache makes this near-free (the vector was just computed on the write).
	if m.Embedding, err = s.embedBounded(ctx, s.indexText(m.Content)); err != nil {
		slog.WarnContext(ctx, "consolidate: re-embed", "err", err)
		s.metrics.ConsolidateResult("error")
		return err
	}

	cands, err := s.candidates(ctx, m, m.ID)
	if err != nil {
		slog.WarnContext(ctx, "consolidate: search", "err", err)
		s.metrics.ConsolidateResult("error")
		return err
	}
	if s.gated(cands) {
		s.metrics.ConsolidateResult("gated")
		return nil
	}
	dec, err := s.askConsolidator(ctx, m, cands)
	if errors.Is(err, errConsolidateSkipped) {
		return nil
	}
	if err != nil {
		return err
	}

	switch dec.Action {
	case llm.ActionUpdate:
		return s.asyncUpdate(ctx, m, dec, writtenAs)
	case llm.ActionSupersede:
		return s.asyncSupersede(ctx, m, dec)
	default: // ActionNew
		if len(dec.LinkedIDs) > 0 {
			src, ok, err := s.linkStored(ctx, m, dec.LinkedIDs)
			if !ok {
				return err
			}
			m = src
		}
		s.metrics.ConsolidateResult("new")
		s.keepAssessedImportance(ctx, m, dec)
		return nil
	}
}

// linkStored adds ids to the links of the stored memory m as it stands now,
// not as it was read before the LLM call: a row deleted, tombstoned or closed
// meanwhile is left alone (ok false, nil error), and an edit made meanwhile is
// kept, re-embedded when its content changed. It returns the row it wrote. The
// write itself is best-effort; a failed re-read or re-embed is returned so a
// durable job retries.
func (s *Service) linkStored(ctx context.Context, m *memory.Memory, ids []string) (*memory.Memory, bool, error) {
	src, ok, err := s.liveForConsolidate(ctx, m.Namespace, m.ID, "stored memory")
	if !ok {
		return nil, false, err
	}
	for _, id := range ids {
		linkTo(src, id)
	}
	// Get omits the embedding; reuse m's when the text is unchanged.
	src.Embedding = m.Embedding
	if src.Content != m.Content {
		if src.Embedding, err = s.embedBounded(ctx, s.indexText(src.Content)); err != nil {
			slog.WarnContext(ctx, "consolidate: re-embed stored memory", "id", m.ID, "err", err)
			s.metrics.ConsolidateResult("error")
			return nil, false, err
		}
	}
	if err := s.store.Upsert(ctx, src); err != nil {
		slog.WarnContext(ctx, "consolidate: link stored memory", "id", m.ID, "err", err)
	}
	return src, true, nil
}

// keepAssessedImportance persists the consolidator's importance rating onto the
// already-stored memory m, so the importance-backfill job does not pay for a
// second LLM call to rate the same row. It stamps only a row that job would
// itself select: still unassessed and still at its tier seed (see assessable).
// Best-effort: on failure the row stays unassessed and the job rates it later.
func (s *Service) keepAssessedImportance(ctx context.Context, m *memory.Memory, dec llm.Decision) {
	if dec.Importance == nil || m.AssessedImportance != nil || !assessable(m) {
		return
	}
	v := clampAssessedImportance(*dec.Importance)
	if err := s.store.SetAssessedImportance(ctx, m.Namespace, m.ID, v, s.now()); err != nil && !errors.Is(err, store.ErrNotFound) {
		slog.WarnContext(ctx, "consolidate: stamp assessed importance", "id", m.ID, "err", err)
	}
}

// consolidatedFromKey is the target metadata key listing the sources merged
// into it, newest last, so a repeated job recognises a merge it already
// applied. consolidatedFromMax bounds the list.
const (
	consolidatedFromKey = "consolidated_from"
	consolidatedFromMax = 20
)

// consolidatedFrom returns the source ids recorded on m. Metadata read back
// from the store decodes a list as []any.
func consolidatedFrom(m *memory.Memory) []string {
	switch v := m.Metadata[consolidatedFromKey].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			if id, ok := e.(string); ok {
				out = append(out, id)
			}
		}
		return out
	default:
		return nil
	}
}

// recordConsolidatedFrom appends id to m's consolidated_from list, keeping the
// last consolidatedFromMax entries.
func recordConsolidatedFrom(m *memory.Memory, id string) {
	ids := append(consolidatedFrom(m), id)
	if len(ids) > consolidatedFromMax {
		ids = ids[len(ids)-consolidatedFromMax:]
	}
	if m.Metadata == nil {
		m.Metadata = map[string]any{}
	}
	m.Metadata[consolidatedFromKey] = ids
}

// asyncUpdate merges the stored memory m into target, re-embeds, persists the
// target, and tombstones m onto target (the merged result lives in target).
// writtenAs is described on consolidateStored.
func (s *Service) asyncUpdate(ctx context.Context, m *memory.Memory, dec llm.Decision, writtenAs memory.Authorship) error {
	if dec.Target == "" || dec.Target == m.ID {
		s.metrics.ConsolidateResult("noop")
		return nil
	}

	content := dec.Content
	if content == "" {
		content = m.Content
	}
	// Embed before reading the target so the target's read-modify-write window
	// (Get → mutate → Upsert) holds no slow network call.
	vec, err := s.embedBounded(ctx, s.indexText(content))
	if err != nil {
		slog.WarnContext(ctx, "consolidate: re-embed", "err", err)
		s.metrics.ConsolidateResult("error")
		return err
	}
	// m was read before the LLM call. If a verdict closed it meanwhile, its
	// refuted text must not be merged into the live target.
	src, ok, err := s.liveForConsolidate(ctx, m.Namespace, m.ID, "source")
	if !ok {
		return err
	}
	// A target closed while the LLM decided is left alone too: rewriting it
	// would put new text on a row a verdict took out of recall, and
	// tombstoning m onto it would hide m as well.
	target, ok, err := s.liveForConsolidate(ctx, m.Namespace, dec.Target, "target")
	if !ok {
		return err
	}
	if slices.Contains(consolidatedFrom(target), m.ID) {
		// A repeat of a merge already written (the process stopped before
		// the tombstone below): finish it without rewriting the target or
		// growing its confidence a second time.
		s.tombstoneMerged(ctx, m, dec.Target)
		s.metrics.ConsolidateResult("noop")
		return nil
	}
	if ranksBelow(rankedAs(m, writtenAs), target) {
		// Less trusted text never rewrites a more trusted fact: keep m as its
		// own memory linked to the target, as the ActionNew branch does. The
		// links go onto the row as re-read after the LLM call, added to the
		// ones it carries, so a change made meanwhile is not written over.
		for _, id := range dec.LinkedIDs {
			linkTo(src, id)
		}
		linkTo(src, target.ID)
		// Get omits the embedding; reuse m's when the text is unchanged.
		src.Embedding = m.Embedding
		if src.Content != m.Content {
			if src.Embedding, err = s.embedBounded(ctx, s.indexText(src.Content)); err != nil {
				slog.WarnContext(ctx, "consolidate: re-embed stored memory", "id", m.ID, "err", err)
				s.metrics.ConsolidateResult("error")
				return err
			}
		}
		if err := s.store.Upsert(ctx, src); err != nil {
			slog.WarnContext(ctx, "consolidate: link stored memory", "id", m.ID, "err", err)
		}
		s.metrics.ConsolidateResult("new")
		return nil
	}

	now := s.now()
	prior := target.Content
	target.Content = content
	if dec.Summary != "" {
		target.Summary = dec.Summary
	}
	target.UpdatedAt = now
	target.Embedding = vec
	if target.Tier.Term() == memory.LongTerm && target.Confidence != nil {
		grown := memory.GrowConfidence(target.EffectiveConfidence(now))
		target.Confidence = &grown
	}
	stampAssessedImportance(target, dec)
	recordConsolidatedFrom(target, m.ID)
	if err := s.store.Upsert(s.withRevisionCause(ctx, store.RevisionConsolidate, "merged "+m.ID), target); err != nil {
		slog.WarnContext(ctx, "consolidate: upsert target", "err", err)
		s.metrics.ConsolidateResult("error")
		return err
	}
	s.logConsolidatedUpdate(ctx, target, prior)
	s.tombstoneMerged(ctx, m, dec.Target)
	s.metrics.ConsolidateResult("update")
	return nil
}

// tombstoneMerged supersedes the merged source m onto target. A tombstone
// rather than a hard delete: a prior supersede may point another memory at
// m.ID, and deleting m would orphan that.
func (s *Service) tombstoneMerged(ctx context.Context, m *memory.Memory, target string) {
	if err := s.store.SetSuperseded(ctx, m.Namespace, m.ID, target); err != nil && !errors.Is(err, store.ErrNotFound) {
		slog.WarnContext(ctx, "consolidate: tombstone merged source", "err", err)
	}
}

// rankedAs returns m for a rank comparison at the least trusted of its stored
// authorship and writtenAs. The result is a copy whenever it differs, so the
// lowered value never reaches a write of m: authorship only goes down through
// the write path, never through a job's payload.
func rankedAs(m *memory.Memory, writtenAs memory.Authorship) *memory.Memory {
	a := memory.LeastTrusted(writtenAs, m.EffectiveAuthorship())
	if a == m.EffectiveAuthorship() {
		return m
	}
	probe := *m
	probe.Authorship = a
	return &probe
}

// asyncSupersede tombstones target, pointing it at the already-stored memory m.
func (s *Service) asyncSupersede(ctx context.Context, m *memory.Memory, dec llm.Decision) error {
	if dec.Target == "" || dec.Target == m.ID {
		s.metrics.ConsolidateResult("noop")
		return nil
	}
	// Both rows were judged before the LLM call: a source closed meanwhile is
	// a refuted claim that must not retire a live fact, and a closed target
	// has nothing left to supersede.
	if _, ok, err := s.liveForConsolidate(ctx, m.Namespace, m.ID, "source"); !ok {
		return err
	}
	if _, ok, err := s.liveForConsolidate(ctx, m.Namespace, dec.Target, "target"); !ok {
		return err
	}
	if err := s.store.SetSuperseded(ctx, m.Namespace, dec.Target, m.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		slog.WarnContext(ctx, "consolidate: supersede target", "err", err)
		s.metrics.ConsolidateResult("error")
		return err
	}
	s.keepAssessedImportance(ctx, m, dec)
	s.metrics.ConsolidateResult("supersede")
	return nil
}

// liveForConsolidate re-reads a row an async job is about to act on and
// returns it with true while it is still live. A row that is gone, superseded,
// invalid or past its valid_to records a noop and returns false with a nil
// error; a read error records an error and returns it. Either way the caller
// leaves every row as it is.
func (s *Service) liveForConsolidate(ctx context.Context, ns, id, role string) (*memory.Memory, bool, error) {
	cur, err := s.store.Get(ctx, ns, id)
	if errors.Is(err, store.ErrNotFound) {
		s.metrics.ConsolidateResult("noop")
		return nil, false, nil
	}
	if err != nil {
		slog.WarnContext(ctx, "consolidate: re-read "+role, "id", id, "err", err)
		s.metrics.ConsolidateResult("error")
		return nil, false, err
	}
	if cur.SupersededBy != nil || invalidOrClosed(cur, s.now()) {
		s.metrics.ConsolidateResult("noop")
		return nil, false, nil
	}
	return cur, true, nil
}
