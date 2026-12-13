package service

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/extract"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// promoteBatch bounds how many episodic memories are distilled per LLM call.
const promoteBatch = 20

// promoteBatchTimeout bounds one distillation batch (LLM distill + fact writes
// + source stamping) so a slow provider cannot stall the promoter tick.
const promoteBatchTimeout = 90 * time.Second

// distillRetryKey is the metadata key counting failed Distill attempts for a
// source. A source that carries it and no promoted_at stamp is owed a retry,
// whatever its access count.
const distillRetryKey = "distill_retry"

// maxDistillAttempts bounds how often one source is sent to the distiller
// before it is left stamped, so a batch the model cannot handle stops being
// retried.
const maxDistillAttempts = 3

// distillEpisodeRunes bounds one episode's text in the distill prompt. A
// batch holds up to promoteBatch episodes, so an unbounded capture (a pasted
// log, a long tool transcript) could otherwise fill the model's context alone.
const distillEpisodeRunes = 8000

// RunPromoter periodically distills frequently-accessed short-term memories
// into durable semantic facts until ctx is cancelled. It is a no-op without a
// positive interval. Call once, typically in its own goroutine.
func (s *Service) RunPromoter(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := s.Promote(ctx); err != nil {
				slog.WarnContext(ctx, "promotion failed", "err", err)
			} else if n > 0 {
				slog.InfoContext(ctx, "promoted short-term memories to semantic", "facts", n)
			}
		}
	}
}

// Promote distills frequently-accessed, not-yet-promoted short-term memories
// (working and episodic) in each namespace into durable semantic facts (written
// via Remember so they get the similarity gate and consolidation dedup), then
// stamps the sources so they aren't reprocessed. Working memories that have
// proven valuable (AccessCount >= promoteMinAccess) are first retiered to
// episodic, then the combined pool is distilled. Without a distiller it falls
// back to the marker extractor, so usage-earned promotion also works on
// LLM-less deployments. Returns the number of facts written.
//
// With a JobStore promotion is durable: each batch of sources is claimed by a
// promote job, which Promote then drains (the job worker drains it too, and is
// what retries a failed one). See promote_job.go. A failed job is logged and
// retried, not an error from Promote; the facts it wrote still count.
func (s *Service) Promote(ctx context.Context) (int, error) {
	start := time.Now()
	defer func() { s.metrics.OpDuration("promote", time.Since(start)) }()
	namespaces, err := s.store.ListNamespaces(ctx)
	if err != nil {
		s.metrics.PromoteResult("error", 0)
		return 0, err
	}
	now := s.now()
	js, durable := s.jobStore()
	var jobs []store.Job
	total := 0
	for _, ns := range namespaces {
		// Broaden from episodic-only to the full short-term set: working is the
		// default intake tier, so the dominant pool now lives there.
		eps, err := s.store.List(ctx, ns, store.Filter{Tiers: []memory.Tier{memory.TierWorking, memory.TierEpisodic}, Now: s.now()}, 0)
		if err != nil {
			s.metrics.PromoteResult("error", total)
			return total, err
		}
		// Retier valuable working memories to episodic before durable extraction:
		// a working memory that was recalled enough to earn promotion has proven
		// worth keeping longer than the 72h intake TTL. Stamped so it isn't
		// re-retiered on the next tick.
		s.retierWorkingToEpisodic(ctx, ns, eps, now)
		if durable {
			jobs = append(jobs, s.claimPromoteBatches(ctx, js, ns, eps, now)...)
			continue
		}
		var pending []*memory.Memory
		for _, m := range eps {
			if (m.AccessCount >= s.promoteMinAccess || distillAttempts(m) > 0) && !alreadyPromoted(m) {
				pending = append(pending, m)
			}
		}
		for start := 0; start < len(pending); start += promoteBatch {
			end := min(start+promoteBatch, len(pending))
			batchCtx, cancel := context.WithTimeout(ctx, promoteBatchTimeout)
			n, err := s.promote(batchCtx, ns, pending[start:end], now)
			cancel()
			if err != nil {
				slog.WarnContext(ctx, "promote batch", "namespace", ns, "err", err)
				continue
			}
			total += n
		}
	}
	if durable {
		n, err := s.runPromoteJobs(ctx, js, jobs)
		total += n
		if err != nil {
			s.metrics.PromoteResult("error", total)
			return total, err
		}
	}
	s.metrics.PromoteResult("ok", total)
	return total, nil
}

// promote stamps the sources as promoted FIRST, then distills only the ones it
// stamped. Stamping first makes promotion idempotent: a later fact-write
// failure can't re-distill them next tick into duplicate (non-deterministically
// reworded) facts. The cost is losing this batch's facts on such a failure
// (logged, recoverable) rather than silently duplicating them.
//
// A Distill error is different: nothing was written, so there is nothing to
// duplicate, and the sources are released for a bounded number of retries
// (releaseForRetry). The promoter on a store without a JobStore,
// distill-on-write and the session batcher go through here, so all three get
// the same recovery. With a JobStore, Promote runs durable jobs instead
// (promote_job.go), which retry through the job table.
func (s *Service) promote(ctx context.Context, ns string, batch []*memory.Memory, now time.Time) (int, error) {
	stamped := s.stampPromoted(ctx, batch, now)
	if len(stamped) == 0 {
		return 0, nil
	}
	var facts []promoteFact
	if s.distiller == nil {
		facts = s.heuristicFacts(stamped)
	} else {
		var err error
		if facts, err = s.distillFacts(ctx, ns, stamped, now); err != nil {
			s.releaseForRetry(ctx, ns, stamped)
			return 0, err
		}
	}
	written := 0
	for _, f := range facts {
		in := f.input(ns)
		stored, err := s.Remember(ctx, in)
		if err != nil {
			slog.WarnContext(ctx, "promote: store fact", "namespace", ns, "err", err)
			continue
		}
		written++
		s.copyFactToHome(ctx, f, ns, stored, in)
	}
	return written, nil
}

// distillFacts distills sources into the facts promotion writes. Each episode
// carries a ref ("e<i>", its index in sources) so a fact can cite its sources.
//
// Provenance: every distilled fact records the episodic IDs it was distilled
// from. A fact that names valid episode refs gets exactly those sources
// (source_attribution "fact"); otherwise it falls back to the whole batch
// ("batch"). A single-source fact also gets the exact promoted_from pointer
// and inherits the source's session_id for the integrations' session-echo
// guard. Authorship is the least trusted of the fact's own sources.
func (s *Service) distillFacts(ctx context.Context, ns string, sources []*memory.Memory, now time.Time) ([]promoteFact, error) {
	episodes := make([]llm.Episode, len(sources))
	for i, m := range sources {
		// Escape role labels so recorded text cannot pose as a turn of the
		// distiller's own conversation; the ref lets each fact cite its sources.
		e := llm.Episode{Ref: "e" + strconv.Itoa(i), Content: llm.EscapeRoleLabels(clipRunes(m.Content, distillEpisodeRunes))}
		// Surface a captured failure (metadata.failed, set by the integrations)
		// into the content so the distiller can pair a failed turn with a later
		// success into a recovery procedure.
		if failedEpisode(m) {
			e.Content = "[failed] " + e.Content
		}
		if !m.CreatedAt.IsZero() {
			e.Date = m.CreatedAt.UTC().Format(time.DateOnly)
		}
		episodes[i] = e
	}
	home := s.sharedCaptureHome(sources, ns)
	distilled, err := s.distiller.Distill(ctx, llm.DistillInput{
		Episodes:      episodes,
		Now:           now.UTC().Format(time.DateOnly),
		PersonalScope: home != "",
	})
	if err != nil {
		return nil, err
	}

	var facts []promoteFact
	for _, f := range distilled {
		if strings.TrimSpace(f.Content) == "" {
			continue
		}
		srcs, exact := factSources(f.Sources, sources)
		sourceIDs := make([]string, len(srcs))
		for i, m := range srcs {
			sourceIDs[i] = m.ID
		}
		attribution := "batch"
		if exact {
			attribution = "fact"
		}
		meta := map[string]any{"source_ids": sourceIDs, "source_attribution": attribution}
		if cat := strings.ToLower(strings.TrimSpace(f.Category)); cat != "" {
			meta["distill_category"] = cat
		}
		if len(srcs) == 1 {
			meta["promoted_from"] = srcs[0].ID
			if sid, ok := srcs[0].Metadata["session_id"].(string); ok && sid != "" {
				meta["session_id"] = sid
			}
		}
		pf := promoteFact{
			Content: f.Content, Summary: f.Summary, Tier: tierForCategory(f.Category),
			Level: memory.LevelDeduced, Metadata: meta, Confidence: f.Confidence,
			AssessedImportance: f.Importance,
			Authorship:         leastTrustedOf(srcs),
		}
		if home != "" && personalPreference(f) {
			pf.CopyToHome = home
		}
		facts = append(facts, pf)
	}
	return facts, nil
}

// sharedCaptureHome returns the home every source in batch was captured
// with (MetaCaptureHome), or "" when the option is off, a source has none, the
// sources disagree, a source predates the option, or the home is ns itself.
func (s *Service) sharedCaptureHome(batch []*memory.Memory, ns string) string {
	if !s.personalToHome || len(batch) == 0 {
		return ""
	}
	home, _ := batch[0].Metadata[MetaCaptureHome].(string)
	for _, m := range batch {
		if h, _ := m.Metadata[MetaCaptureHome].(string); h != home || m.CreatedAt.Before(s.personalToHomeSince) {
			return ""
		}
	}
	if home == ns {
		return ""
	}
	return home
}

// copyFactToHome writes the copy of f that distillation marked for the
// capture home, if any (see copyToHome).
func (s *Service) copyFactToHome(ctx context.Context, f promoteFact, ns string, stored *memory.Memory, in RememberInput) {
	if f.CopyToHome != "" {
		s.copyToHome(ctx, f.CopyToHome, ns, stored, in)
	}
}

// personalPreference reports whether a distilled fact is one to copy to the
// home: a preference the model marked as personal.
func personalPreference(f llm.Fact) bool {
	return strings.EqualFold(strings.TrimSpace(f.Scope), "personal") &&
		strings.EqualFold(strings.TrimSpace(f.Category), "preference")
}

// copyToHome writes a copy of a distilled personal preference into home. The
// copy names the fact it was copied from, so it can be traced and removed.
func (s *Service) copyToHome(ctx context.Context, home, ns string, stored *memory.Memory, in RememberInput) {
	meta := maps.Clone(in.Metadata)
	meta["copied_from_namespace"] = ns
	if stored != nil {
		meta["copied_from_id"] = stored.ID
	}
	in.Namespace = home
	in.Metadata = meta
	if _, err := s.Remember(ctx, in); err != nil {
		slog.WarnContext(ctx, "promote: copy personal fact to home", "home", home, "err", err)
	}
}

// factSources returns the batch members a fact names and true, or the whole
// batch and false when refs is empty or any ref is not "e<i>" with 0 <= i < len(batch).
// Duplicate refs collapse; order follows the batch.
func factSources(refs []string, batch []*memory.Memory) ([]*memory.Memory, bool) {
	if len(refs) == 0 {
		return batch, false
	}
	named := make([]bool, len(batch))
	for _, ref := range refs {
		// Accept only the exact tokens promote emits: "e1", not "e01" or "e+1".
		i, err := strconv.Atoi(strings.TrimPrefix(ref, "e"))
		if err != nil || i < 0 || i >= len(batch) || ref != "e"+strconv.Itoa(i) {
			return batch, false
		}
		named[i] = true
	}
	out := make([]*memory.Memory, 0, len(refs))
	for i, m := range batch {
		if named[i] {
			out = append(out, m)
		}
	}
	return out, true
}

// DefaultPromoteWholeMaxChars bounds whole-content heuristic promotion, in
// runes: a source this short reads as a single statement, so it can become a
// fact verbatim. Runes, not bytes — a byte bound would deny promotion to
// non-ASCII prose at a third of the nominal length, however often it was
// recalled. Overridden by WithPromoteWholeMaxChars.
//
// Exported so the server's MEMINI_PROMOTE_WHOLE_MAX_CHARS default can be pinned
// against it: the env default is a struct tag and cannot reference this
// constant, so only a test keeps the two from drifting apart.
const DefaultPromoteWholeMaxChars = 240

// heuristicFacts is the LLM-less promotion path: each source is run through
// the marker extractor and the typed segments become durable facts (written
// via Remember, so they get fingerprint/write-dedup like distilled ones). A
// short source with no extractable segment becomes a semantic fact whole — it
// earned durability by being recalled repeatedly, even if it matches no
// marker. Write-time extraction already mined most sources at capture;
// fingerprint dedup turns those re-extractions into corroboration instead of
// duplicates.
func (s *Service) heuristicFacts(sources []*memory.Memory) []promoteFact {
	var facts []promoteFact
	for _, m := range sources {
		src := strings.TrimSpace(m.Content)
		if results := extract.TypedMode(src, s.extractStrict); len(results) > 0 {
			for _, r := range results {
				facts = append(facts, promoteFact{
					Content: r.Content, Tier: r.Kind.Tier(),
					Level:      memory.LevelExplicit,
					Tags:       []string{string(r.Kind)},
					Metadata:   map[string]any{"memory_type": string(r.Kind), "promoted_from": m.ID},
					Authorship: m.EffectiveAuthorship(),
				})
			}
		} else if src != "" && utf8.RuneCountInString(src) <= s.promoteWholeMaxChars {
			facts = append(facts, promoteFact{
				Content: src, Tier: memory.TierSemantic,
				Level:      memory.LevelExplicit,
				Metadata:   map[string]any{"promoted_from": m.ID},
				Authorship: m.EffectiveAuthorship(),
			})
		}
	}
	return facts
}

// tierForCategory routes a distilled fact to a tier by its category: a
// "procedure" (including error→recovery) is procedural; "preference" and "fact"
// (and any unknown/empty value) are semantic.
func tierForCategory(category string) memory.Tier {
	if strings.EqualFold(strings.TrimSpace(category), "procedure") {
		return memory.TierProcedural
	}
	return memory.TierSemantic
}

// failedEpisode reports whether a source episodic was captured from a failed
// turn or command (metadata.failed, set by the integrations and the plugin).
func failedEpisode(m *memory.Memory) bool {
	if m.Metadata == nil {
		return false
	}
	v, ok := m.Metadata["failed"].(bool)
	return ok && v
}

// stampPromoted marks each source with metadata["promoted_at"] and returns the
// ones it stamped. Each source is re-read first, and one that is gone,
// superseded, invalidated, past its valid_to or already stamped since the
// promoter listed it is dropped: the listing's filter alone would let a row
// closed mid-tick be promoted back into a new fact. Stamping the re-read row also keeps a stale
// listing copy from being written back. Best-effort: a per-source Upsert
// failure is logged and skipped (that source stays eligible for the next
// tick). Get omits embeddings, so re-embed to satisfy Upsert's dim check.
func (s *Service) stampPromoted(ctx context.Context, listed []*memory.Memory, now time.Time) []*memory.Memory {
	batch := make([]*memory.Memory, 0, len(listed))
	for _, m := range listed {
		cur, err := s.store.Get(ctx, m.Namespace, m.ID)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				slog.WarnContext(ctx, "promote: re-read source", "id", m.ID, "err", err)
			}
			continue
		}
		if !promotable(cur, now) {
			continue
		}
		batch = append(batch, cur)
	}
	stamped, _ := s.markSources(ctx, batch, "promoted_at", now.UTC().Format(time.RFC3339), now)
	return stamped
}

// promotable reports whether a re-read source may still be promoted: not
// superseded, not invalidated or past its valid_to, and not already stamped.
func promotable(m *memory.Memory, now time.Time) bool {
	return m.SupersededBy == nil && !invalidOrClosed(m, now) && !alreadyPromoted(m)
}

// markSources sets metadata[key] = value on each re-read source and writes it
// back, returning the ones written and the first write error. A per-source
// Upsert failure is logged and the rest are still written. Get omits
// embeddings, so the sources are re-embedded to satisfy Upsert's dim check.
func (s *Service) markSources(ctx context.Context, batch []*memory.Memory, key, value string, now time.Time) ([]*memory.Memory, error) {
	if len(batch) == 0 {
		return nil, nil
	}
	texts := make([]string, len(batch))
	for i, m := range batch {
		texts[i] = s.indexText(m.Content)
	}
	vecs, err := s.embedder.Embed(embed.WithBackground(ctx), texts)
	if err != nil {
		slog.WarnContext(ctx, "promote: embed sources", "key", key, "err", err)
		return nil, err
	}
	var firstErr error
	marked := make([]*memory.Memory, 0, len(batch))
	for i, m := range batch {
		if m.Metadata == nil {
			m.Metadata = map[string]any{}
		}
		m.Metadata[key] = value
		m.Embedding = vecs[i]
		m.UpdatedAt = now
		if err := s.store.Upsert(ctx, m); err != nil {
			slog.WarnContext(ctx, "promote: mark source", "id", m.ID, "key", key, "err", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		marked = append(marked, m)
	}
	return marked, firstErr
}

// releaseForRetry undoes the promoted_at stamp on sources whose Distill call
// failed and counts the attempt, so the promoter picks them up again
// regardless of access count. A source that has used up maxDistillAttempts
// stays stamped. The batch context is usually what just expired, so the writes
// run detached from it. Each source is re-read first, so a row deleted during
// the call stays deleted and an edit made during it is kept. Best-effort: a
// source whose re-read, re-embed or write fails stays stamped.
func (s *Service) releaseForRetry(ctx context.Context, ns string, stamped []*memory.Memory) {
	wctx, cancel := store.DurableCtx(ctx)
	defer cancel()
	for _, old := range stamped {
		m, err := s.store.Get(wctx, old.Namespace, old.ID)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				slog.WarnContext(ctx, "promote: re-read source for retry", "namespace", ns, "id", old.ID, "err", err)
			}
			continue
		}
		// Get omits the embedding; reuse the stamped copy's when the text is unchanged.
		m.Embedding = old.Embedding
		if m.Content != old.Content {
			if m.Embedding, err = s.embedBounded(wctx, s.indexText(m.Content)); err != nil {
				slog.WarnContext(ctx, "promote: re-embed source for retry", "namespace", ns, "id", m.ID, "err", err)
				continue
			}
		}
		if m.Metadata == nil {
			m.Metadata = map[string]any{}
		}
		attempts := distillAttempts(m) + 1
		m.Metadata[distillRetryKey] = attempts
		if attempts < maxDistillAttempts {
			delete(m.Metadata, "promoted_at")
		} else {
			slog.WarnContext(ctx, "promote: giving up on a source after repeated distill failures",
				"namespace", ns, "id", m.ID, "attempts", attempts)
		}
		if err := s.store.Upsert(wctx, m); err != nil {
			slog.WarnContext(ctx, "promote: release source for retry", "namespace", ns, "id", m.ID, "err", err)
		}
	}
}

// distillAttempts is how many Distill calls have failed for m. The count is
// an int when just set and a float64 once it has been through the store.
func distillAttempts(m *memory.Memory) int {
	switch v := m.Metadata[distillRetryKey].(type) {
	case int:
		return v
	case float64:
		return int(v)
	}
	return 0
}

// alreadyPromoted reports whether a memory has been distilled before.
func alreadyPromoted(m *memory.Memory) bool {
	if m.Metadata == nil {
		return false
	}
	_, ok := m.Metadata["promoted_at"]
	return ok
}

// retieredToEpisodic is the metadata stamp marking a working memory that was
// promoted to episodic, so it isn't re-retiered on the next tick.
const retieredToEpisodic = "episodic"

// retierWorkingToEpisodic promotes working memories that have been recalled
// enough to clear promoteMinAccess from the 72h intake tier to episodic (30d
// TTL), so content that proved valuable survives longer than raw scratch. Each
// candidate is read again first and decided on its current state, so a row
// deleted or edited since the listing is neither re-inserted nor overwritten;
// a retiered row replaces the listed one in mems. Get omits the embedding, so
// it is recomputed for Upsert's dim check; an embed failure skips the retier
// rather than failing the promote pass. Stamped with
// metadata["retiered_to"]="episodic" so it isn't re-retiered next tick.
// Best-effort: a per-memory failure is logged and skipped.
func (s *Service) retierWorkingToEpisodic(ctx context.Context, ns string, mems []*memory.Memory, now time.Time) {
	for i, m := range mems {
		if !s.retierable(m) {
			continue
		}
		cur, err := s.store.Get(ctx, ns, m.ID)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				slog.WarnContext(ctx, "promote: retier re-read", "namespace", ns, "id", m.ID, "err", err)
			}
			continue
		}
		// An expired, superseded or closed row is out of the listing's live
		// set; retiering it would extend its TTL and bring it back.
		if !s.retierable(cur) || cur.Expired(now) || cur.SupersededBy != nil || invalidOrClosed(cur, now) {
			continue
		}
		vecs, err := s.embedder.Embed(embed.WithBackground(ctx), []string{s.indexText(cur.Content)})
		if err != nil {
			slog.WarnContext(ctx, "promote: retier embed", "namespace", ns, "id", cur.ID, "err", err)
			continue
		}
		cur.Tier = memory.TierEpisodic
		cur.Embedding = vecs[0]
		cur.UpdatedAt = now
		exp := now.Add(memory.TierEpisodic.DefaultTTL())
		cur.ExpiresAt = &exp
		if cur.Metadata == nil {
			cur.Metadata = map[string]any{}
		}
		cur.Metadata["retiered_to"] = retieredToEpisodic
		if err := s.store.Upsert(ctx, cur); err != nil {
			slog.WarnContext(ctx, "promote: retier to episodic", "namespace", ns, "id", cur.ID, "err", err)
			continue
		}
		mems[i] = cur
	}
}

// retierable reports whether m is a working memory that has earned the retier
// to episodic and has not had it yet.
func (s *Service) retierable(m *memory.Memory) bool {
	if m.Tier != memory.TierWorking || m.AccessCount < s.promoteMinAccess {
		return false
	}
	v, _ := m.Metadata["retiered_to"].(string)
	return v != retieredToEpisodic
}
