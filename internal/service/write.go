package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"strings"
	"time"

	"github.com/eleboucher/memini/internal/contradict"
	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/extract"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/redact"
	"github.com/eleboucher/memini/internal/sanitize"
	"github.com/eleboucher/memini/internal/store"
)

// RememberInput describes a memory to store. Only Namespace and Content are
// required; an omitted Tier is classified from the content (episodic when
// unclear) and TTL follows the tier default.
type RememberInput struct {
	Namespace string
	// Home is the caller's personal namespace (X-Memini-Home / MEMINI_HOME).
	// Consumed by resolveVisibility when Visibility is "personal".
	Home string
	// Visibility steers which namespace the write actually lands in: ""/
	// "project" (default) is Namespace itself; "personal" is Home; anything
	// else must name an ancestor of Namespace (by exact path or unambiguous
	// last segment). See resolveVisibility for the full resolution and the
	// tier clamp (episodic/working writes always stay in Namespace).
	Visibility string
	Content    string
	Tier       memory.Tier
	Summary    string
	Tags       []string
	Metadata   map[string]any
	Importance float64
	// TTL overrides the tier default. A negative TTL means "never expire".
	TTL *time.Duration
	// ID upserts an existing memory when set; otherwise a new ID is generated.
	ID string
	// Confidence overrides the seed corroboration for a durable fact (e.g. a
	// trusted import). nil uses the default seed. Ignored for short-term tiers.
	Confidence *float64
	// AssessedImportance carries the LLM's own read of how important the content
	// is. Set by the promote/consolidate paths only, never by external callers —
	// those set Importance, which clears the assessment (see below).
	AssessedImportance *float64
	// ClearAssessedImportance forces that clear even when the incoming
	// Importance equals the stored one. Update seeds Importance from the stored
	// row on every edit, so value equality alone cannot distinguish "the caller
	// chose this number" from "the caller touched nothing"; Update sets this
	// when the edit really carried an importance.
	ClearAssessedImportance bool
	// ValidFrom / ValidTo set the interval the fact was true, for recording
	// historical facts that time-travel (AsOf) recall can surface. ValidFrom
	// defaults to now (or the existing row on update); ValidTo defaults to open.
	ValidFrom *time.Time
	ValidTo   *time.Time
	// SkipDistill stores the write without write-time fact building (LLM
	// distillation or the marker extractor), whatever the server is configured
	// to do. For bulk imports, where one LLM call per record is not wanted.
	SkipDistill bool
	// Level labels the derivation provenance at write time: explicit (user-stated
	// or heuristic) vs deduced (LLM-distilled). Empty string means legacy/unknown
	// and falls through to "no constraint" in filter operations.
	Level memory.Level
	// MergeHint (output-only) is set to a non-nil MergeHint when the write's
	// nearest same-tier candidate landed in the merge-hint band. The caller
	// passes the address of a local `*MergeHint`; after the call it holds the
	// hint (or remains nil). nil disables hint reporting.
	MergeHint *MergeHint
	// AutoSuperseded (output-only) is set to true when the write triggered a
	// background supersede. The caller passes the address of a local bool.
	// nil disables reporting.
	AutoSuperseded *bool
	// Reinforced (output-only) is set to true when the write did NOT create a new
	// memory: the fact was already known, so the existing memory was strengthened
	// (reinforced/corroborated) and returned instead.
	//
	// This matters because Remember returns a non-nil Memory on those paths, so a
	// caller cannot otherwise tell "I stored a new fact" from "that was already
	// known". Two paths reach it: the exact-restatement fingerprint fast path, and
	// the write-dedup coalesce action when the incoming phrasing is not richer
	// than the stored one. An agent told `stored: true` in either case believes it
	// created something it did not, and the id it gets back belongs to a memory it
	// did not write — which is exactly the memory it would then go and clobber.
	//
	// The caller passes the address of a local bool; nil disables reporting.
	Reinforced *bool
	// EffectiveTier (output-only) receives the tier the write RESOLVED to —
	// the explicit tier when one was given, otherwise the auto-classified or
	// default tier. It is populated as soon as validation succeeds, so it is
	// set even when the value gate drops the write and Remember returns
	// (nil, nil): without it a caller reporting a dropped write back to an
	// agent can only echo the raw input tier, which is "" when the agent
	// omitted it.
	//
	// The caller passes the address of a local memory.Tier; nil disables
	// reporting.
	EffectiveTier *memory.Tier
	// Notices (output-only) receives a notice for each character cap that acted
	// on this write (see writeNotices). It is set to nil when the write returns
	// a memory other than the one it created, or nothing at all. The caller
	// passes the address of a local slice; nil disables reporting.
	Notices *[]Notice
	// Author names the NAMED API key that authenticated this write (set by
	// the REST/MCP handlers from the request principal — see
	// internal/api/rest's principalFromContext / internal/apiauth.Principal).
	// "" for the admin key or an unauthenticated/auth-disabled request, which
	// stamp no author at all. stampAuthor writes this into
	// metadata["author"]; whether a client-supplied value survives depends on
	// AuthorAdmin — see its doc.
	Author string
	// AuthorAdmin reports that the named key behind Author is an admin key
	// (apiauth.Principal.Admin). A non-admin key's Author is authoritative:
	// stampAuthor overwrites any client-supplied metadata.author with it. An
	// admin key may supply its own (an importer replaying original authors), and
	// is stamped only when it supplies none. Ignored when Author is "".
	AuthorAdmin bool
	// handoffAuthor, set by Update when it leaves a handoff's content alone,
	// is the author to keep instead of the request's actor. See stampHandoff.
	handoffAuthor *actor
	// Authorship is who the caller says wrote the content; "" means the route
	// default. It can only lower trust: the stored value is the less trusted of
	// this and what the server infers (see resolveAuthorship). A captured or
	// imported declaration also brings the automatic-write limits.
	Authorship memory.Authorship
	// Citations are the sources the claim rests on, stored as given (see
	// memory.ValidateCitations). An update by ID replaces the stored set, like
	// Tags. A write that resolves to an existing memory (fingerprint or dedup)
	// returns that memory unchanged; its citations are not merged.
	Citations []memory.Citation
	// automatic marks a derived fact written by this package (distillation,
	// heuristic promotion): the automatic-write limits apply to it.
	automatic bool
	// viaUpdate marks a write made by Service.Update: a deliberate edit, so the
	// automatic-write limits do not apply and authorship is left as stored.
	viaUpdate bool
}

// scrubInput redacts live credentials from a write before it is persisted, so a
// database compromise yields no usable tokens/keys. A no-op when redaction is
// disabled (WithSecretRedaction(false)).
func (s *Service) scrubInput(in RememberInput) RememberInput {
	if !s.redactSecrets {
		return in
	}
	in.Content = redact.Secrets(in.Content)
	in.Summary = redact.Secrets(in.Summary)
	in.Metadata = redact.Metadata(in.Metadata)
	if len(in.Tags) > 0 {
		tags := make([]string, len(in.Tags))
		for i, t := range in.Tags {
			tags[i] = redact.Secrets(t)
		}
		in.Tags = tags
	}
	return in
}

// sanitizeContent applies write-path content hygiene: it always strips
// unambiguous corruption (invalid UTF-8, control/non-character codepoints) from
// content/summary, and — when quarantine is enabled — downranks script-salad
// writes (Importance=0 + metadata.quarantined) rather than rejecting them. It
// returns an error when the content is empty after cleaning (pure binary
// garbage). Leaves valid text in any language untouched.
func (s *Service) sanitizeContent(ctx context.Context, in RememberInput, tier memory.Tier) (RememberInput, error) {
	origBytes := len(in.Content) + len(in.Summary)
	in.Content = sanitize.Clean(in.Content)
	in.Summary = sanitize.Clean(in.Summary)
	if removed := origBytes - (len(in.Content) + len(in.Summary)); removed > 0 {
		s.metrics.WriteSanitized("cleaned")
		// Debug, not Warn: this runs for every deployment, so keep it off the
		// default log. It surfaces how often corruption is actually arriving.
		slog.DebugContext(ctx, "remember: stripped corrupted bytes from content",
			"namespace", in.Namespace, "removed_bytes", removed)
	}
	if in.Content == "" {
		return in, invalidInputf("remember: content is empty after sanitization")
	}
	// Off by default: the heuristic can misjudge rare legitimate mixed-script
	// text, so it only downranks (never rejects) — the memory stays inspectable.
	if s.quarantineGarbled && sanitize.Garbled(in.Content) {
		in.Importance = 0
		if in.Metadata == nil {
			in.Metadata = map[string]any{}
		}
		in.Metadata["quarantined"] = true
		s.metrics.WriteSanitized("quarantined")
		// Audit trail: only fires when an operator opted in, so it can't add
		// noise to other deployments. Lets them catch false positives on
		// legitimate mixed-script content.
		slog.WarnContext(ctx, "remember: quarantined garbled content (downranked, not rejected)",
			"namespace", in.Namespace, "tier", string(tier))
	}
	return in, nil
}

// validateRememberInput checks the required fields, resolves the tier (an
// omitted tier defaults to working — the intake tier — but the marker
// heuristic can classify a terse, unhedged decision/preference/problem
// statement directly into a durable tier; classification only ever raises
// the tier from the working default, never lowers it, so a miss costs
// nothing), and resolves in.Namespace against Visibility/Home via
// resolveVisibility.
//
// Visibility resolution is folded in here — rather than left as a separate
// step in Remember — for two reasons: resolveVisibility's tier clamp must
// see the FINAL, post-classification tier (see its doc comment), which this
// function already computes; and doing so keeps Remember's own error
// handling to one `if err != nil` for the whole validate+resolve phase
// instead of two, which is also what keeps this the single place upstream
// of the rest of the write pipeline (dedup gate, fingerprint check,
// distillation, extraction) that touches in.Namespace, so everything below
// it sees the resolved target rather than the request primary (gap G4).
//
// The returned tier is "" for the namespace/content errors and the
// offending tier for an invalid-tier/visibility error, matching the metric
// label the caller records. The returned RememberInput carries the resolved
// Namespace only on success; an error return leaves it as given, which the
// caller never uses since it discards in on that path.
// classifyMaxChars bounds the tier heuristic for a write that named no tier;
// see Service.classifyMaxChars.
func validateRememberInput(in RememberInput, classifyMaxChars int) (RememberInput, memory.Tier, error) {
	if in.Namespace == "" {
		return in, "", invalidInputf("remember: namespace is required")
	}
	if in.Content == "" {
		return in, "", invalidInputf("remember: content is required")
	}
	tier := in.Tier
	if tier == "" {
		tier = defaultTier(in, classifyMaxChars)
	}
	if !tier.Valid() {
		return in, tier, invalidInputf("remember: invalid tier %q", tier)
	}
	if in.Level != "" && !in.Level.Valid() {
		return in, tier, invalidInputf("remember: invalid level %q", in.Level)
	}
	if !in.Authorship.Valid() {
		return in, tier, invalidInputf("remember: invalid authorship %q: want agent|imported|captured", in.Authorship)
	}
	if err := validateHandoffSlot(in); err != nil {
		return in, tier, err
	}
	if err := memory.ValidateCitations(in.Citations); err != nil {
		return in, tier, invalidInputf("remember: %v", err)
	}
	ns, err := resolveVisibility(in, tier)
	if err != nil {
		return in, tier, err
	}
	in.Namespace = ns
	return in, tier, nil
}

// defaultTier picks the tier for a write that named none. A handoff goes
// straight to procedural: its content is a whole session prompt, far past
// extract.ClassifyWith's max, so the classifier would silently park it in the
// working tier and expire it in 72 hours — exactly the memory that must
// outlive the session that wrote it. Every other write falls back to working
// unless a marker classifies it durable.
func defaultTier(in RememberInput, classifyMaxChars int) memory.Tier {
	if isHandoff(in.Tags) {
		return memory.TierProcedural
	}
	if kind, ok := extract.ClassifyWith(in.Content, classifyMaxChars); ok {
		return kind.Tier()
	}
	return memory.TierWorking
}

// reusableVector returns the stored vector when this write is an update that
// leaves content byte-identical, so a tags-, metadata- or importance-only edit
// costs no embedder call. ok is false when the caller must embed for real.
//
// in.Content is compared after scrubInput/sanitizeContent have rewritten it, so
// it is the exact string embedForRemember would send to the embedder — equality
// with the stored content makes the reused vector identical to the one a
// re-embed would produce, not merely close. (Writes get no queryPrefix; that is
// recall-only.)
//
// The vector is read back through the store rather than off existing.Embedding,
// which is always empty: Get omits the vector from every read path (see
// memory.Memory.Embedding). Reusing that empty slice would hand Upsert a
// zero-length embedding, which it reads as "drop the vector" — silently
// evicting the memory from semantic recall on every metadata edit.
//
// A vectorless row (degraded write, pending_embed) has nothing to reuse and
// falls through to a real embed: that is the documented recovery path, and
// GetEmbedding reporting (nil, nil) rather than an error is what keeps it
// distinct from a missing row. A GetEmbedding error also falls through — a
// redundant embed is strictly better than failing a write that would otherwise
// succeed.
func (s *Service) reusableVector(ctx context.Context, in *RememberInput, existing *memory.Memory) ([]float32, bool) {
	if existing == nil || existing.Content != in.Content {
		return nil, false
	}
	vec, err := s.store.GetEmbedding(ctx, in.Namespace, in.ID)
	if err != nil {
		slog.WarnContext(ctx, "remember: reading the stored vector failed, re-embedding instead",
			"namespace", in.Namespace, "id", in.ID, "err", err)
		return nil, false
	}
	if len(vec) == 0 {
		return nil, false
	}
	// The row carries a valid vector for exactly this content, so it is not
	// degraded — mirror the embed success path and clear any stale flag.
	delete(in.Metadata, "pending_embed")
	return vec, true
}

// embedForRemember embeds fresh write content, or reuses the stored vector when
// an update leaves content unchanged (see reusableVector). When
// writeEmbedTimeout is set
// (> 0), the embed is bounded and a timeout or error degrades the write: it
// returns a nil vector (the caller stores the memory keyword-searchable only)
// and stamps the memory.PendingEmbedKey metadata flag so a background backfill
// can pick it up later, rather than failing the write. writeEmbedTimeout <= 0
// keeps the embed unbounded and any error fatal — the pre-fallback,
// fail-fast default. in.Metadata is mutated in place (allocated if nil),
// mirroring stampClassifiedTier/scrubInput: callers that share a Metadata map
// across writes will see the flag too.
func (s *Service) embedForRemember(ctx context.Context, in *RememberInput, existing *memory.Memory) ([]float32, error) {
	if vec, ok := s.reusableVector(ctx, in, existing); ok {
		return vec, nil
	}
	if s.writeEmbedTimeout <= 0 {
		vec, err := embed.EmbedOne(ctx, s.embedder, s.indexText(in.Content))
		if err != nil {
			return nil, fmt.Errorf("remember: embed: %w", err)
		}
		delete(in.Metadata, memory.PendingEmbedKey)
		return vec, nil
	}
	ectx, cancel := context.WithTimeout(embed.WithFallback(ctx), s.writeEmbedTimeout)
	defer cancel()
	vec, err := embed.EmbedOne(ectx, s.embedder, s.indexText(in.Content))
	if err == nil {
		// Clear a pre-existing pending_embed flag: this row is being
		// re-embedded (e.g. memory_update after the embedder recovered) and
		// now carries a fresh vector, so it must not still read as degraded —
		// a stale flag would falsely report degraded:"pending_embed" to the
		// caller, inflate the backfill gauge, and cause a redundant
		// re-embed next tick. delete on a nil map is a no-op, so this is
		// safe even when in.Metadata was never set.
		delete(in.Metadata, memory.PendingEmbedKey)
		return vec, nil
	}
	reason := "embed_error"
	if errors.Is(err, context.DeadlineExceeded) {
		reason = "embed_timeout"
	}
	slog.WarnContext(ctx, "remember: content embed failed, storing without vector",
		"namespace", in.Namespace, "reason", reason, "err", err)
	s.metrics.RememberDegraded(reason)
	if in.Metadata == nil {
		in.Metadata = map[string]any{}
	}
	in.Metadata[memory.PendingEmbedKey] = memory.PendingEmbedValue
	return nil, nil
}

// degradedRepairState is the repair state a write should commit alongside
// itself: pending when the embed did not produce a vector, none otherwise.
//
// Returning it rather than mutating in place keeps Remember free of another
// branch — it is already at its cyclomatic ceiling, so any added `if` fails
// lint. The value rides on the Memory into Upsert, so a degraded write and the
// record that it needs repairing commit in one transaction: there is no enqueue
// that can be lost between them, which is the whole reason repair state lives
// on the row rather than in a job table.
func degradedRepairState(vec []float32) string {
	if len(vec) == 0 {
		return string(store.RepairPending)
	}
	return ""
}

// Remember embeds and stores a memory, returning the persisted record.
func (s *Service) Remember(ctx context.Context, in RememberInput) (*memory.Memory, error) {
	start := time.Now()
	defer func() {
		s.metrics.OpDuration("remember", time.Since(start))
	}()
	in = limitAutomatic(in)
	in, tier, err := validateRememberInput(in, s.classifyMaxChars)
	if err != nil {
		s.metrics.RememberResult("error", string(tier))
		return nil, err
	}
	reportEffectiveTier(in.EffectiveTier, tier)
	reportNotices(in.Notices, writeNotices(in, tier, noticeCaps{
		embedMaxItemChars: s.embedMaxItemChars, chunkEmbed: s.chunkEmbed, classifyMaxChars: s.classifyMaxChars,
	}))
	in = s.stampClassifiedTier(in, tier)
	in = stampAuthor(in)
	in = stampHandoff(ctx, in)
	in = s.stampCaptureHome(in, tier)

	// Scrub live credentials before anything persists them — content, the
	// embedding, and the dedup fingerprint are all computed on the redacted
	// text, so a leaked database yields no usable tokens/keys.
	in = s.scrubInput(in)

	// Content hygiene: strip unambiguous corruption (always) and downrank
	// script-salad (opt-in). Rejects a write that is empty after cleaning.
	in, err = s.sanitizeContent(ctx, in, tier)
	if err != nil {
		s.metrics.RememberResult("error", string(tier))
		return nil, err
	}

	// Turn-capture hygiene + episodic value gate: strip harness boilerplate
	// from an auto-captured conversation turn (mutates in.Content — see
	// dropsAsCaptureOrLowSignal), then drop low-signal per-turn chatter ("keep
	// going", "ok") before it embeds and lands in episodic memory for 90 days.
	// Only captures are stripped and only episodic is gated, so durable writes
	// and promotion are unaffected. A drop returns (nil, nil) — accepted, not
	// stored.
	if s.dropsAsCaptureOrLowSignal(tier, &in) {
		s.metrics.RememberResult("dropped", string(tier))
		clearNotices(in.Notices)
		return nil, nil
	}

	// Exact-restatement fast path: a fresh write whose normalized content already
	// exists live in this tier reinforces that memory instead of duplicating it,
	// before embedding so an exact repeat costs no embedder call.
	//
	// Report it. The memory returned here is one the caller did not write, and an
	// agent told only "stored" would believe it created a new fact.
	if existing, ok := s.fingerprintHit(ctx, in, tier); ok {
		s.metrics.RememberResult("ok", string(tier))
		markReinforced(in.Reinforced)
		return existing, nil
	}

	// An update by ID preserves the existing row's validity start and confidence;
	// load it so the upsert below doesn't reset them. This runs before the embed
	// because embedForRemember reuses the loaded row's stored vector when the
	// update leaves content unchanged (see reusableVector). A create skips it
	// entirely — in.ID is empty — so the fresh-write path pays nothing.
	existing, err := s.loadExisting(ctx, in)
	if err != nil {
		s.metrics.RememberResult("error", string(tier))
		return nil, err
	}
	in = keepElevation(in, existing)

	vec, err := s.embedForRemember(ctx, &in, existing)
	if err != nil {
		s.metrics.RememberResult("error", string(tier))
		return nil, err
	}

	now := s.now()
	id := in.ID
	if id == "" {
		id = s.newID()
	}
	m := &memory.Memory{
		ID:                 id,
		Namespace:          in.Namespace,
		Tier:               tier,
		Level:              in.Level,
		Content:            in.Content,
		Summary:            in.Summary,
		Tags:               in.Tags,
		Metadata:           in.Metadata,
		Importance:         resolveImportance(in, existing, tier),
		AssessedImportance: resolveAssessedImportance(in, existing),
		CreatedAt:          now,
		UpdatedAt:          now,
		LastAccessedAt:     now,
		Embedding:          vec,
		EmbedState:         degradedRepairState(vec),
		Authorship:         resolveAuthorship(in, existing),
		Citations:          in.Citations,
	}
	// An update by ID preserves the original creation time, so a tag- or
	// metadata-only edit doesn't make an old memory appear freshly created and
	// win every "prefer the most recent" recency conflict in recall/answer.
	// Upsert never writes the verdict on update, so carry the stored one into
	// the returned struct: it must report what the row holds.
	if existing != nil {
		m.CreatedAt = existing.CreatedAt
		m.Validation, m.ValidatedAt, m.ValidatedHash = existing.Validation, existing.ValidatedAt, existing.ValidatedHash
	}
	if exp := resolveExpiry(now, tier, in.TTL); exp != nil {
		m.ExpiresAt = exp
		markCustomTTL(m, in.TTL)
	}
	resolveValidity(m, existing, in, now)
	// Durable facts start uncorroborated and earn trust as they recur; an
	// explicit value wins, and an update keeps the existing confidence.
	if tier.Term() == memory.LongTerm {
		switch {
		case in.Confidence != nil:
			c := clampConfidence(*in.Confidence)
			m.Confidence = &c
		case existing != nil:
			m.Confidence = existing.Confidence
		default:
			c := memory.ConfidenceSeedFresh
			m.Confidence = &c
		}
	}

	// Opt-in consolidation: on fresh writes to durable tiers, let the LLM dedup
	// or contradiction-resolve against existing memories.
	durable := tier == memory.TierSemantic || tier == memory.TierProcedural
	consolidate := s.shouldConsolidate(in, m, durable)

	// Slot-scoped supersession for a handoff: every live prompt this one
	// replaces in the same slot, tombstoned after the Upsert below. Empty for
	// every other write, and for the first handoff in a slot.
	supersedeIDs := s.priorHandoffIDs(ctx, m, in)
	// Write-time dedup (non-LLM corpus hygiene): run the split dedup check
	// when neither the consolidation pipeline nor an explicit ID is in play.
	if shouldSplitDedup(in, m, consolidate) {
		handled, result, sid := s.runSplitDedup(ctx, m, in)
		if handled {
			keepOwnNotices(in.Notices, result, m.ID)
			return result, nil
		}
		supersedeIDs = asIDList(sid)
	}

	// Sync mode resolves the write against existing memories before storing, so
	// the caller sees the consolidated result. Skipped for a vectorless write
	// (embed degraded, see embedForRemember): the search it needs has no query
	// vector to run with, so the write falls through to a normal insert instead.
	if consolidate && s.consolidateMode == ConsolidateSync && len(m.Embedding) > 0 {
		if result, handled, err := s.consolidateSync(ctx, m, explicitImportance(in, existing)); err != nil {
			s.metrics.RememberResult("error", string(tier))
			return nil, err
		} else if handled {
			keepOwnNotices(in.Notices, result, m.ID)
			s.metrics.RememberResult("ok", string(tier))
			return result, nil
		}
	}

	// Async consolidation on a store with a job table: the job commits with
	// the row, so it survives a restart.
	s.attachConsolidateJob(ctx, m, consolidate)

	// The write is decided; a client hanging up now must not undo it. Every
	// driver's Upsert is a transaction, and both database/sql and pgx roll an
	// in-flight transaction back on context cancellation — so without this, a
	// disconnect landing between here and the commit loses an accepted memory
	// and reports a 500 for it. Everything after this point is already
	// detached or best-effort, so this is the last place that could happen.
	wctx, wcancel := store.DurableCtx(s.withRevisionCause(ctx, store.RevisionWrite, ""))
	err = s.store.Upsert(wctx, m)
	wcancel()
	if err != nil {
		s.metrics.RememberResult("error", string(tier))
		return nil, fmt.Errorf("remember: store: %w", err)
	}

	// Record what the write decided: its final tier always, plus the outcome
	// flags available here — the predecessor this write auto-supersedes (set
	// below), and any near-duplicate merge hint the dedup gate surfaced. Built
	// by a free function so its branches don't count against Remember's
	// cyclomatic budget (already at the limit).
	s.logWriteEvent(ctx, m, existing, writeOutcomeDetail(m.Tier, firstID(supersedeIDs), in.MergeHint))

	// A degraded write is durable but vectorless, and its repair state committed
	// with it above. Wake the repair worker so it runs in milliseconds rather
	// than on the next poll tick. A no-op on a healthy write.
	s.kickRepairIfDegraded(m)

	// Auto-supersede: now that the replacement is durably stored, tombstone the
	// near-duplicate in the background. Deferred to here so a failed Upsert above
	// can never drop the old fact without a stored replacement. No-op when there
	// is nothing to supersede.
	s.autoSupersedeAll(m.Namespace, supersedeIDs, m.ID, in.AutoSuperseded)

	// Async mode stores immediately and consolidates in the background.
	if consolidate && s.consolidateMode == ConsolidateAsync {
		s.enqueueConsolidate(m.Namespace, m.ID)
	}
	// Write-time fact building: distil (LLM) or extract (heuristic) durable
	// facts from the fresh capture in the background, so durable knowledge is
	// created at write rather than waiting on the access-gated batch promoter.
	s.buildFactsOnWrite(ctx, m, tier, existing == nil && !in.SkipDistill)
	// Corroboration routing: a fresh short-term write that restates an existing
	// durable fact is a re-observation of that fact — grow its confidence and
	// reinforce it in the background. The write itself is stored unchanged.
	s.corroborateNearestAsync(ctx, m, in.ID == "")
	// Contradiction routing: the mirror of corroboration. A fresh durable write
	// that contradicts an existing durable fact (changed value or flipped
	// polarity) invalidates the stale fact in the background — it is not merely
	// a re-observation, it supersedes.
	s.contradictNearestAsync(ctx, m, in.ID == "")
	s.metrics.RememberResult("ok", string(tier))
	return m, nil
}

// markReinforced records that a write folded into an existing memory rather than
// creating one. A free function, not an inline nil-check, so the branch does not
// count against Remember's cyclomatic budget — it is already at the limit, and a
// honesty flag is not worth an exemption.
// reportEffectiveTier records the tier a write resolved to (explicit,
// auto-classified, or default) into the caller's EffectiveTier out-param, so
// the tier is observable even on writes the value gate later drops. nil
// disables reporting — see RememberInput.EffectiveTier.
func reportEffectiveTier(out *memory.Tier, tier memory.Tier) {
	if out != nil {
		*out = tier
	}
}

func markReinforced(flag *bool) {
	if flag != nil {
		*flag = true
	}
}

// runSplitDedup runs the write-time dedup gate. Returns handled=true and the
// existing memory when action=coalesce drops the write into it. Returns
// handled=false when the write should proceed; supersedeID then names a
// near-duplicate the caller must tombstone *after* storing the new memory
// (action=supersede), and any merge-hint (action=hint) is stashed on
// in.MergeHint for the caller to surface.
func (s *Service) runSplitDedup(
	ctx context.Context, m *memory.Memory, in RememberInput,
) (handled bool, result *memory.Memory, supersedeID string) {
	if s.writeDedupScore <= 0 || s.writeDedupAction == WriteDedupOff || s.writeDedupAction == "" {
		return false, nil, ""
	}
	// A vectorless write (embed degraded, see embedForRemember) has nothing for
	// dedupCheck's vector search to run against; skip the gate and let the write
	// proceed as a normal insert rather than searching on an empty vector.
	if len(m.Embedding) == 0 {
		return false, nil, ""
	}
	// The hint action is scoped to durable tiers (semantic/procedural): that's
	// where the threshold was calibrated and where the hint is actually consumed
	// (model-driven writes). Episodic/working writes — notably the per-turn
	// capture flood — skip the lookup entirely, never paying a vector search for
	// a hint nobody reads. Coalesce/supersede apply to all tiers.
	if s.writeDedupAction == WriteDedupHint && m.Tier.Term() != memory.LongTerm {
		return false, nil, ""
	}
	hit, hint, supersedeID := s.dedupCheck(ctx, m)
	if hit != nil {
		// action=coalesce folded the write into an existing memory: nothing new was
		// stored, and `hit` is a memory the caller never wrote. Say so, or an agent
		// reading `stored: true` believes it created a fact it did not, and holds an
		// id belonging to a memory it might then overwrite.
		markReinforced(in.Reinforced)
		return true, hit, ""
	}
	if in.MergeHint != nil && hint != nil {
		*in.MergeHint = *hint
	}
	return false, nil, supersedeID
}

// dedupCandidates is the number of nearest neighbours checked for write-time
// dedup. k>1 lets the action pick the best-fit from a small pool rather than
// relying on a single nearest neighbour.
const dedupCandidates = 5

// dedupLLMCloseness is the max score gap between the top two candidates that
// triggers the opt-in LLM merge path: when ≥2 candidates are above the dedup
// threshold AND within this gap, the LLM consolidator is consulted.
const dedupLLMCloseness = 0.05

// dedupCheck looks up the nearest same-tier memories and, when one scores at or
// above writeDedupScore, applies writeDedupAction. It returns:
//   - hit: the existing memory the write was coalesced into (action "coalesce");
//     the caller stores nothing new.
//   - hint: a MergeHint (action "hint") — the caller proceeds with the write and
//     surfaces the hint so the LLM (or the human) can merge via memory_update.
//   - supersedeID: the id of the near-duplicate to tombstone (action
//     "supersede", or a coalesce the incoming phrasing wins on informativeness).
//     Deferred to the caller so it only runs once the replacement is durably
//     stored — a failed insert must never drop the old memory.
//
// At most one is non-zero; all empty when nothing scores above the threshold.
func (s *Service) dedupCheck(ctx context.Context, m *memory.Memory) (hit *memory.Memory, hint *MergeHint, supersedeID string) {
	// ExcludeMetadata drops handoffs from the candidate set. shouldSplitDedup
	// already keeps a handoff from being the write that triggers this gate, but
	// without this a normal procedural write could pick a handoff as its
	// near-duplicate and, under WriteDedupSupersede/Coalesce, tombstone it or
	// fold unrelated content into it.
	cands, err := s.store.VectorSearch(ctx, m.Namespace, m.Embedding,
		store.Filter{Tiers: []memory.Tier{m.Tier},
			ExcludeMetadata: handoffExclusion(), Now: s.now()}, dedupCandidates)
	if err != nil {
		slog.WarnContext(ctx, "remember: dedup search failed, storing without dedup",
			"namespace", m.Namespace, "err", err)
		return nil, nil, ""
	}
	// Filter to candidates at or above the dedup threshold (sorted by score
	// descending from the store).
	var above []store.Scored
	for _, c := range cands {
		if c.Score >= s.writeDedupScore {
			above = append(above, c)
		}
	}
	if len(above) == 0 {
		return nil, nil, ""
	}
	existing := above[0].Memory
	if dedupOutranked(m, existing, s.writeDedupAction) {
		// A less trusted write never tombstones, overwrites or reinforces a more
		// trusted row: it is stored as its own row, as when nothing matched.
		return nil, nil, ""
	}

	// C2: opt-in LLM merge when ≥2 close candidates indicate genuine ambiguity.
	if s.splitDedupLLMMerge && s.consolidator != nil && len(above) >= 2 &&
		above[0].Score-above[1].Score < dedupLLMCloseness {
		if llmHit, llmSid := s.dedupLLMMerge(ctx, m, above); llmHit != nil || llmSid != "" {
			return llmHit, nil, llmSid
		}
		// LLM error or no decision: fall through to deterministic dedup.
	}

	switch s.writeDedupAction {
	case WriteDedupSupersede:
		return nil, nil, existing.ID
	case WriteDedupHint:
		preview := existing.Content
		if len(preview) > 200 {
			preview = preview[:200] + "…"
		}
		return nil, &MergeHint{
			SimilarID:      existing.ID,
			SimilarContent: preview,
			Score:          above[0].Score,
			Tier:           existing.Tier,
		}, ""
	case WriteDedupCoalesce:
		// Informativeness tiebreak (adapted from honcho's token-set
		// duplicate-superiority heuristic): when the incoming phrasing is
		// strictly richer than the stored one, replace instead of dropping —
		// store the new copy and tombstone the old (reversible via supersede),
		// carrying earned confidence forward so the swap doesn't reset trust.
		if wordSetScore(m.Content) > wordSetScore(existing.Content) {
			if existing.Confidence != nil && (m.Confidence == nil || *existing.Confidence > *m.Confidence) {
				c := *existing.Confidence
				m.Confidence = &c
			}
			// Same for the LLM's importance assessment: the replacement restates
			// the same fact, so an assessment already earned for it survives the
			// swap rather than falling back to the tier seed. assessable guards the
			// carry-over because a nil assessment on m is ambiguous — it also means
			// resolveAssessedImportance deliberately cleared it for an explicit
			// caller importance or a quarantined write, and inheriting the old row's
			// rating there would override the very signal that cleared it.
			if existing.AssessedImportance != nil && m.AssessedImportance == nil && assessable(m) {
				a := *existing.AssessedImportance
				m.AssessedImportance = &a
			}
			return nil, nil, existing.ID
		}
		s.reinforceCorroborateAsync(ctx, existing)
		return existing, nil, ""
	}
	return nil, nil, ""
}

// dedupLLMMerge consults the LLM consolidator with the top dedup candidates to
// resolve genuine ambiguity (≥2 close neighbours). On LLM error or no decision,
// returns all-zero so the caller falls through to deterministic dedup.
func (s *Service) dedupLLMMerge(
	ctx context.Context, m *memory.Memory, above []store.Scored,
) (hit *memory.Memory, supersedeID string) {
	cands := make([]llm.Candidate, 0, len(above))
	for _, c := range above {
		cands = append(cands, llm.Candidate{ID: c.Memory.ID, Content: c.Memory.Content})
	}
	dec, err := s.consolidator.Consolidate(ctx, llm.Input{
		New:        m.Content,
		Tier:       string(m.Tier),
		Candidates: cands,
	})
	if err == nil {
		dec, err = vetDecision(dec, m.Content, cands)
	}
	if err != nil {
		slog.WarnContext(ctx, "remember: split-dedup LLM merge failed, falling back to deterministic",
			"namespace", m.Namespace, "err", err)
		return nil, ""
	}
	switch dec.Action {
	case llm.ActionNew:
		return nil, ""
	case llm.ActionSupersede:
		if dec.Target == "" {
			return nil, ""
		}
		// The model may name any close candidate, not just the nearest one the
		// caller already checked against the write's rank.
		for _, c := range above {
			if c.Memory.ID == dec.Target && dedupOutranked(m, c.Memory, s.writeDedupAction) {
				return nil, ""
			}
		}
		return nil, dec.Target
	case llm.ActionUpdate:
		// Merge content into target: rewrite the target's content with the
		// merged text and re-embed. Falls through to store on error.
		if dec.Target == "" {
			return nil, ""
		}
		content := dec.Content
		if content == "" {
			content = m.Content
		}
		target, err := s.store.Get(ctx, m.Namespace, dec.Target)
		if err != nil || ranksBelow(m, target) {
			return nil, ""
		}
		vec, err := s.embedBounded(ctx, s.indexText(content))
		if err != nil {
			return nil, ""
		}
		prior := target.Content
		target.Content = content
		target.Embedding = vec
		if dec.Summary != "" {
			target.Summary = dec.Summary
		}
		if err := s.store.Upsert(s.withRevisionCause(ctx, store.RevisionConsolidate, "merged "+m.ID), target); err != nil {
			return nil, ""
		}
		s.logConsolidatedUpdate(ctx, target, prior)
		s.metrics.ConsolidateResult("split-merge-update")
		return target, ""
	}
	return nil, ""
}

// wordSetScore measures how informative a phrasing is: total words plus a 10×
// premium on distinct words, so added detail wins the coalesce tiebreak but
// repetition alone doesn't.
func wordSetScore(s string) int {
	words := strings.Fields(strings.ToLower(s))
	uniq := make(map[string]struct{}, len(words))
	for _, w := range words {
		uniq[w] = struct{}{}
	}
	return len(words) + 10*len(uniq)
}

// clampConfidence bounds a confidence value to [0.1, 0.7], the LLM-provided seed
// range. Below 0.1 is too uncertain to use as a seed; above 0.7 is too high for
// a fact that has never been corroborated.
func clampConfidence(c float64) float64 {
	switch {
	case c < 0.1:
		return 0.1
	case c > 0.7:
		return 0.7
	default:
		return c
	}
}

// clampAssessedImportance bounds an LLM-assessed importance to [0.1, 0.9]. The
// 0.9 cap prevents saturation — an over-eager model rating everything 1.0 would
// make the pool-reserve threshold meaningless — while still clearing the 0.75
// demote bar; the 0.1 floor keeps it out of the 0-sentinel dead zone that marks
// a quarantined write. The ceiling sits higher than clampConfidence's 0.7
// because importance, unlike confidence, is not earned later by corroboration.
func clampAssessedImportance(v float64) float64 {
	switch {
	case v < 0.1:
		return 0.1
	case v > 0.9:
		return 0.9
	default:
		return v
	}
}

// autoSupersede tombstones oldID (replaced by newID) in the background, after
// the replacement has been durably stored; done (when non-nil) records that it
// fired. A no-op when oldID is empty. Fire-and-forget so the write path doesn't
// pay the latency; a sweep GCs the tombstoned row.
func (s *Service) autoSupersede(ns, oldID, newID string, done *bool) {
	if oldID == "" {
		return
	}
	if done != nil {
		*done = true
	}
	s.bg.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.store.SetSuperseded(ctx, ns, oldID, newID); err != nil {
			slog.WarnContext(ctx, "remember: auto-supersede failed",
				"namespace", ns, "old", oldID, "err", err)
		}
	})
}

// autoSupersedeAll tombstones every predecessor of a write, in the background,
// once the replacement is durably stored. Normally zero or one; more only when
// a handoff slot carries strays left by a concurrent write (see
// priorHandoffIDs). A no-op on an empty list.
func (s *Service) autoSupersedeAll(ns string, oldIDs []string, newID string, done *bool) {
	for _, id := range oldIDs {
		s.autoSupersede(ns, id, newID, done)
	}
}

// asIDList wraps a possibly-empty id as a list, nil when empty, so the write
// path carries one shape whether its predecessor came from dedup or a slot.
func asIDList(id string) []string {
	if id == "" {
		return nil
	}
	return []string{id}
}

// firstID returns the first id, or "" — the one the write event records when a
// write superseded several.
func firstID(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

// fingerprintHit returns a live same-tier memory whose normalized content
// matches in.Content exactly, reinforced and corroborated, when fingerprint
// dedup applies. ok is false (fall through to a normal write) for an update by
// ID, when dedup is off, when nothing matches, or when the lookup fails. It
// never rewrites the existing memory.
func (s *Service) fingerprintHit(ctx context.Context, in RememberInput, tier memory.Tier) (*memory.Memory, bool) {
	if in.ID != "" || !s.fingerprintDedup {
		return nil, false
	}
	existing, err := s.store.GetByFingerprint(ctx, in.Namespace, tier, memory.Fingerprint(in.Content), s.now())
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			slog.WarnContext(ctx, "remember: fingerprint lookup failed, storing without dedup",
				"namespace", in.Namespace, "err", err)
		}
		return nil, false
	}
	s.reinforceCorroborateAsync(ctx, existing) // an exact repeat raises the fact's confidence
	return existing, true
}

// loadExisting reads the row a write by id will update: nil for a create (no
// id) or an id not stored yet. It also rejects a write that would move valid_to
// on a row marked invalid (see rejectValidToOnInvalid).
func (s *Service) loadExisting(ctx context.Context, in RememberInput) (*memory.Memory, error) {
	if in.ID == "" {
		return nil, nil
	}
	ex, err := s.store.Get(ctx, in.Namespace, in.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("remember: load existing: %w", err)
	}
	if err := rejectValidToOnInvalid(in, ex); err != nil {
		return nil, err
	}
	return ex, nil
}

// resolveValidity sets m's validity window: an explicit ValidFrom/ValidTo wins
// (for backdating a historical fact), else an update keeps the existing row's
// bounds, else ValidFrom starts now and ValidTo is open ("still true").
func resolveValidity(m, existing *memory.Memory, in RememberInput, now time.Time) {
	m.ValidFrom = &now
	if existing != nil {
		m.ValidFrom = existing.ValidFrom
		m.ValidTo = existing.ValidTo
	}
	if in.ValidFrom != nil {
		vf := in.ValidFrom.UTC()
		m.ValidFrom = &vf
	}
	if in.ValidTo != nil {
		vt := in.ValidTo.UTC()
		m.ValidTo = &vt
	}
}

// corroborate raises a durable memory's confidence one logistic step, because
// it was just re-observed. It works from the lazily-decayed current confidence
// and persists the result (which resets the decay baseline). No-op for
// short-term memories or ones without tracked confidence. Best-effort: a failure
// is logged, never surfaced to the caller.
// stampClassifiedTier marks a heuristically-classified durable write with
// metadata["tier_classified"]="marker" so a bad call is auditable (and
// demotable) later, and records the classification metric. A no-op for
// explicit tiers and the episodic fallback.
func (s *Service) stampClassifiedTier(in RememberInput, tier memory.Tier) RememberInput {
	if in.Tier != "" || tier.Term() != memory.LongTerm {
		return in
	}
	s.metrics.TierClassified(string(tier))
	if in.Metadata == nil {
		in.Metadata = map[string]any{}
	}
	in.Metadata["tier_classified"] = "marker"
	return in
}

// mayChooseAuthor reports whether a named key may supply its own
// metadata.author rather than have it taken from the key. It is the single
// place that decides this.
func mayChooseAuthor(admin bool) bool { return admin }

// stampAuthor records who wrote a memory when a NAMED API key authenticated
// the request, mirroring stampClassifiedTier's "mutate in.Metadata in place"
// convention. A no-op when in.Author is "" (the env admin key, stdio or an
// unauthenticated/auth-disabled request — see RememberInput.Author's doc).
// A named admin key keeps a metadata["author"] it supplied itself, so an
// importer replaying original authors still works; a named non-admin key's name
// always replaces any client value, so an author can be trusted as the key's.
func stampAuthor(in RememberInput) RememberInput {
	if in.Author == "" {
		return in
	}
	// An edit already had its patch filtered by Service.Update, so whatever
	// author is present is the stored one (or an admin's): keep it.
	if in.viaUpdate || mayChooseAuthor(in.AuthorAdmin) {
		if _, ok := in.Metadata["author"]; ok {
			return in
		}
	}
	if in.Metadata == nil {
		in.Metadata = map[string]any{}
	}
	in.Metadata["author"] = in.Author
	return in
}

// MetaCaptureHome records, on a short-term capture, the home namespace of the
// key that wrote it, for WithPersonalFactsToHome. The server sets it from the
// request and discards any value a caller sends: promotion writes into the
// namespace it names.
const MetaCaptureHome = "capture_home"

// stampCaptureHome drops any caller-sent MetaCaptureHome and, with
// WithPersonalFactsToHome on, records the caller's home on a short-term write
// made from another namespace. in.Home is a namespace the caller may write to:
// the key's bound home, or a home header the API layer has already checked.
func (s *Service) stampCaptureHome(in RememberInput, tier memory.Tier) RememberInput {
	if _, ok := in.Metadata[MetaCaptureHome]; ok {
		in.Metadata = maps.Clone(in.Metadata)
		delete(in.Metadata, MetaCaptureHome)
	}
	if !s.personalToHome || tier.Term() != memory.ShortTerm || in.Home == "" || in.Home == in.Namespace {
		return in
	}
	in.Metadata = maps.Clone(in.Metadata)
	if in.Metadata == nil {
		in.Metadata = map[string]any{}
	}
	in.Metadata[MetaCaptureHome] = in.Home
	return in
}

// corroborateCooldown rate-limits confidence growth per fact: however many
// times a session restates a fact, it counts as one observation per window.
// Restatement echo must not manufacture confidence — only re-observation
// spread over time may (see arXiv:2606.29279 on redundant sourcing).
const corroborateCooldown = 24 * time.Hour

// corroborateNearestAsync routes a fresh short-term write to the durable fact
// it restates, when one scores at or above corroborateMinScore: the fact is
// reinforced and its confidence grown, off the request path. The nearest-fact
// lookup and the cooldown guard (UpdatedAt is bumped by SetConfidence, so it
// doubles as the last-corroborated stamp) both run in the background goroutine.
func (s *Service) corroborateNearestAsync(ctx context.Context, m *memory.Memory, fresh bool) {
	if !fresh || m.Tier.Term() != memory.ShortTerm ||
		s.corroborateMinScore <= 0 || len(m.Embedding) == 0 {
		return
	}
	s.detach(ctx, similarityJobTimeout, func(cctx context.Context) {
		// ExcludeHandoffs: a handoff is procedural, so it would otherwise sit
		// in this candidate set and a passing remark near it would grow its
		// confidence. A session prompt is not a fact to be corroborated.
		cands, err := s.store.VectorSearch(cctx, m.Namespace, m.Embedding,
			store.Filter{Tiers: []memory.Tier{memory.TierSemantic, memory.TierProcedural},
				ExcludeMetadata: handoffExclusion(), Now: s.now()}, 1)
		if err != nil {
			slog.WarnContext(cctx, "corroborate: durable lookup failed",
				"namespace", m.Namespace, "err", err)
			s.metrics.CorroborateResult("error")
			return
		}
		if len(cands) == 0 || cands[0].Score < s.corroborateMinScore {
			s.metrics.CorroborateResult("miss")
			return
		}
		fact := cands[0].Memory
		if s.now().Sub(fact.UpdatedAt) < corroborateCooldown {
			s.metrics.CorroborateResult("cooldown")
			return
		}
		s.reinforce(cctx, []store.Scored{{Memory: fact}})
		s.corroborate(cctx, fact)
		s.metrics.CorroborateResult("corroborated")
	})
}

func (s *Service) corroborate(ctx context.Context, m *memory.Memory) {
	if m.Tier.Term() != memory.LongTerm || m.Confidence == nil {
		return
	}
	now := s.now()
	grown := memory.GrowConfidence(m.EffectiveConfidence(now))
	if err := s.store.SetConfidence(ctx, m.Namespace, m.ID, grown, now); err != nil &&
		!errors.Is(err, store.ErrNotFound) {
		slog.WarnContext(ctx, "corroborate: set confidence failed",
			"namespace", m.Namespace, "id", m.ID, "err", err)
	}
}

// contradictCooldown protects a freshly created fact from immediate
// invalidation, keyed on CreatedAt. It must NOT key on UpdatedAt: corroboration
// bumps UpdatedAt, so a stale fact restated at least daily would be permanently
// shielded from the genuine update that supersedes it — and the blocked update,
// once stored, shadows the stale fact for every retry (bench/interaction_test.go).
// Oscillation needs no window here: an invalidated fact is valid_to-filtered
// out of both the corroborate and contradict lookups, so it can neither regrow
// nor be re-invalidated.
const contradictCooldown = 24 * time.Hour

// contradictNearestAsync is the mirror of corroborateNearestAsync: a fresh
// durable write is routed to the durable fact it contradicts, when one scores
// at or above contradictMinScore AND the lexical detector confirms a value or
// polarity change (not a restatement). That stale fact is invalidated —
// valid_to stamped, confidence shrunk usage-aware so the fresh write outranks
// it — off the request path. The write itself is stored unchanged.
func (s *Service) contradictNearestAsync(ctx context.Context, m *memory.Memory, fresh bool) {
	if !fresh || m.Tier.Term() != memory.LongTerm ||
		s.contradictMinScore <= 0 || len(m.Embedding) == 0 || isHandoff(m.Tags) {
		return
	}
	s.detach(ctx, similarityJobTimeout, func(cctx context.Context) {
		// k=3: this runs after Upsert, so the top hit may be the write itself —
		// and an earlier same-value update (a blocked or duplicate one) may sit
		// between the write and the stale fact it should invalidate. Scanning
		// past candidates the detector reads as restatements reaches it.
		cands, err := s.store.VectorSearch(cctx, m.Namespace, m.Embedding,
			store.Filter{Tiers: []memory.Tier{memory.TierSemantic, memory.TierProcedural},
				ExcludeMetadata: handoffExclusion(), Now: s.now()}, 3)
		if err != nil {
			slog.WarnContext(cctx, "contradict: durable lookup failed",
				"namespace", m.Namespace, "err", err)
			s.metrics.ContradictResult("error")
			return
		}
		const miss = "miss"
		result := miss
		for i := range cands {
			if cands[i].Memory.ID == m.ID || cands[i].Score < s.contradictMinScore {
				continue
			}
			fact := cands[i].Memory
			// Never retroactively penalise a legacy row that predates confidence
			// tracking — it is trusted, not stale (mirrors corroborate).
			if fact.Confidence == nil {
				continue
			}
			if s.now().Sub(fact.CreatedAt) < contradictCooldown {
				if result == miss {
					result = "cooldown"
				}
				continue
			}
			if contradict.Classify(m.Content, fact.Content, contradict.Default).Class != contradict.Update {
				if result == miss {
					result = "no_signal"
				}
				continue
			}
			s.invalidate(cctx, fact, m.ID)
			s.metrics.ContradictResult("contradicted")
			return
		}
		s.metrics.ContradictResult(result)
	})
}

// invalidate marks a durable fact as contradicted by newID: its confidence is
// set usage-aware so the fresh contradicting write outranks it under the
// composite (DurableScore = salience × confidence × usage, and the composite is
// relevance-dominated so a bounded shrink alone does not suffice), and its
// valid_to is stamped so it leaves live recall while AsOf can still surface it.
func (s *Service) invalidate(ctx context.Context, m *memory.Memory, newID string) {
	if m.Tier.Term() != memory.LongTerm || m.Confidence == nil {
		return
	}
	now := s.now()
	target := invalidatedConfidence(m, now)
	if err := s.store.MarkContradicted(ctx, m.Namespace, m.ID, newID, target, now); err != nil &&
		!errors.Is(err, store.ErrNotFound) {
		slog.WarnContext(ctx, "contradict: mark failed",
			"namespace", m.Namespace, "id", m.ID, "contradicted_by", newID, "err", err)
		return
	}
	slog.InfoContext(ctx, "contradict: invalidated stale fact",
		"namespace", m.Namespace, "id", m.ID, "contradicted_by", newID)
}

// invalidatedConfidence is the confidence a fact keeps once it is closed as no
// longer true, by contradiction or by an invalid verdict: no higher than it
// already was, and usage-aware low enough that a fresh write outranks it.
func invalidatedConfidence(m *memory.Memory, now time.Time) float64 {
	usage := 1 + math.Log1p(float64(m.AccessCount))
	return math.Min(m.EffectiveConfidence(now), 0.9*memory.ConfidenceSeedFresh/usage)
}

// buildFactsOnWrite routes a fresh short-term capture to write-time fact
// building: LLM distillation (batched per session when configured and the
// capture carries a session_id, else per-capture) or the heuristic extractor
// when no LLM is set.
func (s *Service) buildFactsOnWrite(ctx context.Context, m *memory.Memory, tier memory.Tier, isCreate bool) {
	// The background work stamps the source's metadata while Remember's caller
	// may still be reading m (a handler encoding the response), so it gets its
	// own copy: a struct copy with its own metadata map, the one thing it
	// writes in place.
	cp := *m
	cp.Metadata = maps.Clone(m.Metadata)
	m = &cp
	switch {
	case s.shouldDistillShortTermOnWrite(tier, isCreate):
		if !s.enqueueDistillBatch(m) {
			s.distillShortTermAsync(ctx, m)
		}
	case s.shouldExtractShortTermOnWrite(tier, isCreate):
		s.extractShortTermAsync(ctx, m)
	}
}

// shouldDistillShortTermOnWrite reports whether a fresh short-term capture
// should be distilled into durable facts at write time. isCreate must be false
// for an update (an existing row re-written by ID, e.g. a re-fired session
// digest), so a capture is distilled once on creation and never again when
// it's overwritten.
func (s *Service) shouldDistillShortTermOnWrite(tier memory.Tier, isCreate bool) bool {
	return s.distillOnWrite && s.distiller != nil && tier.Term() == memory.ShortTerm && isCreate
}

// shouldExtractShortTermOnWrite mirrors shouldDistillShortTermOnWrite for the
// heuristic path: it requires no distiller, so distill-on-write supersedes it
// when an LLM is set.
func (s *Service) shouldExtractShortTermOnWrite(tier memory.Tier, isCreate bool) bool {
	return s.extractOnWrite && s.distiller == nil && tier.Term() == memory.ShortTerm && isCreate
}

// distillShortTermAsync distils a freshly-written short-term memory into durable
// facts in the background, detached from the request so the capture isn't
// blocked on the LLM. It reuses the promote path (stamp → distill → write
// deduped facts) for one memory, bounded by distillSem so a write burst can't
// fan out unbounded LLM calls. Best-effort: a failure is logged, the source
// stays. Observes semaphore-wait time via OpDuration so queue saturation is
// visible before it silently loses facts to TTL expiry.
func (s *Service) distillShortTermAsync(ctx context.Context, m *memory.Memory) {
	bg := context.WithoutCancel(ctx)
	s.bg.Go(func() {
		semStart := time.Now()
		s.distillSem <- struct{}{}
		semWait := time.Since(semStart)
		defer func() { <-s.distillSem }()
		s.metrics.OpDuration("distill_sem_wait", semWait)
		dctx, cancel := context.WithTimeout(bg, s.distillTimeout)
		defer cancel()
		if _, err := s.promote(dctx, m.Namespace, []*memory.Memory{m}, s.now()); err != nil {
			slog.WarnContext(dctx, "distill-on-write", "namespace", m.Namespace, "id", m.ID, "err", err)
		}
	})
}

// extractShortTermAsync stores the heuristic extractor's typed facts from a
// freshly-written short-term memory. The marker scan runs inline; only the
// embed+store of each fact is detached. The raw source is kept; a per-fact
// failure is logged without blocking the rest.
func (s *Service) extractShortTermAsync(ctx context.Context, m *memory.Memory) {
	results := extract.TypedMode(m.Content, s.extractStrict)
	if len(results) == 0 {
		return
	}
	bg := context.WithoutCancel(ctx)
	s.bg.Go(func() {
		s.distillSem <- struct{}{}
		defer func() { <-s.distillSem }()
		dctx, cancel := context.WithTimeout(bg, s.distillTimeout)
		defer cancel()
		for _, r := range results {
			// source_id links the derived fact back to the episodic it was mined
			// from, so "why does this memory exist" stays answerable.
			meta := map[string]any{"memory_type": string(r.Kind), "source": "extract", "source_id": m.ID}
			// Extracted facts inherit the parent's session_id: a turn capture's
			// content includes the agent's own response, and without the stamp the
			// integrations' exclude_metadata session guard can never keep a
			// session's own words from echoing back as durable facts.
			if sid, ok := m.Metadata["session_id"].(string); ok && sid != "" {
				meta["session_id"] = sid
			}
			in := RememberInput{
				Namespace:  m.Namespace,
				Content:    r.Content,
				Tier:       r.Kind.Tier(),
				Level:      memory.LevelExplicit,
				Tags:       []string{string(r.Kind)},
				Metadata:   meta,
				Authorship: m.EffectiveAuthorship(),
				automatic:  true,
			}
			if _, err := s.Remember(dctx, in); err != nil {
				slog.WarnContext(dctx, "extract-on-write: store fact",
					"namespace", m.Namespace, "id", m.ID, "kind", string(r.Kind), "err", err)
			}
		}
	})
}

// resolveImportance decides a write's importance: an explicit value wins, a
// quarantined write keeps its zeroed importance, an update preserves the
// existing value, and otherwise a fresh write is seeded by tier so memories
// aren't all stored at 0 (a dead ranking signal).
func resolveImportance(in RememberInput, existing *memory.Memory, tier memory.Tier) float64 {
	switch {
	case in.Importance != 0:
		return in.Importance
	case in.Metadata["quarantined"] == true:
		return 0
	case existing != nil:
		return existing.Importance
	default:
		return seedImportance(tier)
	}
}

// explicitImportance reports whether this write carries an importance the caller
// actually chose, as opposed to the one Update re-sends from the stored row on
// every edit. That distinction is why RememberInput.ClearAssessedImportance
// exists: value equality alone cannot tell the two apart.
//
// It is the trigger for clearing the LLM's assessment, so the consolidation
// pipeline consults it too — an assessment stamped after the fact would put both
// on the row, and EffectiveImportance reads the assessment first.
func explicitImportance(in RememberInput, existing *memory.Memory) bool {
	return in.ClearAssessedImportance ||
		(in.Importance != 0 && (existing == nil || in.Importance != existing.Importance))
}

// resolveAssessedImportance picks the LLM assessment to store alongside the
// importance resolved above. The assessment is advisory and never overwrites
// Importance: a caller who chose one clears the assessment outright, and a
// quarantined write keeps its zeroed importance — an assessment there would
// re-float the garbled content EffectiveImportance is meant to sink.
func resolveAssessedImportance(in RememberInput, existing *memory.Memory) *float64 {
	switch {
	case explicitImportance(in, existing):
		return nil
	case in.Metadata["quarantined"] == true:
		return nil
	case in.AssessedImportance != nil:
		a := clampAssessedImportance(*in.AssessedImportance)
		return &a
	case existing != nil:
		return existing.AssessedImportance
	default:
		return nil
	}
}

// seedImportance is the tier-based importance floor for a fresh write that
// carried none. It lives in internal/memory so the assessment path can seed and
// compare against the same values.
func seedImportance(tier memory.Tier) float64 { return memory.SeedImportance(tier) }

// markCustomTTL records a caller-supplied positive TTL on m (as metadata) so
// reinforcement can slide its expiry by the intended lifetime rather than the
// tier default. A nil or non-positive ttl records nothing.
func markCustomTTL(m *memory.Memory, ttl *time.Duration) {
	if ttl == nil || *ttl <= 0 {
		return
	}
	if m.Metadata == nil {
		m.Metadata = map[string]any{}
	}
	m.Metadata[ttlSecondsMetaKey] = int64(ttl.Seconds())
}

// Forget deletes a memory by ID.
func (s *Service) Forget(ctx context.Context, namespace, id string) error {
	start := time.Now()
	defer func() { s.metrics.OpDuration("forget", time.Since(start)) }()
	// Snapshot before deleting: after the row is gone there is nothing left to
	// describe it, and an activity feed that can only say "some memory was
	// forgotten" is not worth much. Best-effort — a failed read here must not
	// block the delete.
	var doomed *memory.Memory
	if _, ok := s.eventLog(); ok || s.handoffSameKeyOnly {
		doomed, _ = s.store.Get(ctx, namespace, id)
	}
	if doomed != nil && !s.handoffVisible(ctx, doomed) {
		s.metrics.ForgetResult("not_found")
		return store.ErrNotFound
	}
	// Accepted deletes are durable too: a disconnect must not leave the caller
	// believing a forget failed when it was about to succeed.
	dctx, dcancel := store.DurableCtx(ctx)
	err := s.store.Delete(dctx, namespace, id)
	dcancel()
	switch {
	case err == nil:
		s.metrics.ForgetResult("ok")
		s.logMemoryEvent(ctx, store.EventForget, namespace, doomed, nil)
	case errors.Is(err, store.ErrNotFound):
		s.metrics.ForgetResult("not_found")
	default:
		s.metrics.ForgetResult("error")
	}
	return err
}

// Supersede tombstones (namespace, id), recording that it was replaced by
// supersededBy. The row is hidden from default recall but kept for the
// audit/time-travel chain; the sweeper hard-deletes it after TombstoneTTL.
// NotFound surfaces to the caller so a missing target is not silently
// swallowed. Idempotent: re-superseding overwrites superseded_by.
func (s *Service) Supersede(ctx context.Context, namespace, id, supersededBy string) error {
	if strings.TrimSpace(id) == "" {
		return invalidInputf("supersede: id is required")
	}
	if strings.TrimSpace(supersededBy) == "" {
		return invalidInputf("supersede: supersededBy is required")
	}
	// Snapshot the memory as it was before the tombstone, so the feed can say
	// what was replaced rather than just that something was.
	var replaced *memory.Memory
	if _, ok := s.eventLog(); ok || s.handoffSameKeyOnly {
		replaced, _ = s.store.Get(ctx, namespace, id)
	}
	if replaced != nil && !s.handoffVisible(ctx, replaced) {
		s.metrics.SupersedeResult("not_found")
		return store.ErrNotFound
	}
	sctx, scancel := store.DurableCtx(ctx)
	err := s.store.SetSuperseded(sctx, namespace, id, supersededBy)
	scancel()
	switch {
	case err == nil:
		s.metrics.SupersedeResult("ok")
		s.logMemoryEvent(ctx, store.EventSupersede, namespace, replaced,
			map[string]any{"superseded_by": supersededBy})
	case errors.Is(err, store.ErrNotFound):
		s.metrics.SupersedeResult("not_found")
	default:
		s.metrics.SupersedeResult("error")
	}
	return err
}

// ForgetByTag deletes every memory in a namespace carrying tag, including
// superseded and expired ones, and returns the count deleted. With the import
// provenance tag (import:<source>:<date>), this undoes a bulk import in one call.
func (s *Service) ForgetByTag(ctx context.Context, namespace, tag string) (int64, error) {
	start := time.Now()
	defer func() { s.metrics.OpDuration("forget_by_tag", time.Since(start)) }()
	if strings.TrimSpace(tag) == "" {
		return 0, invalidInputf("forget by tag: tag is required")
	}
	var allow func(*memory.Memory) bool
	if s.handoffSameKeyOnly {
		allow = func(m *memory.Memory) bool { return s.handoffVisible(ctx, m) }
	}
	deleted, err := maintenance.ForgetByTagWhere(ctx, s.store, namespace, tag, allow)
	if err != nil {
		s.metrics.ForgetResult("error")
		return deleted, err
	}
	s.metrics.ForgetResult("ok")
	return deleted, nil
}

// resolveExpiry computes the absolute expiry from an optional TTL override and
// the tier default. A negative override disables expiry.
func resolveExpiry(now time.Time, tier memory.Tier, ttl *time.Duration) *time.Time {
	d := tier.DefaultTTL()
	if ttl != nil {
		if *ttl < 0 {
			return nil
		}
		d = *ttl
	}
	if d <= 0 {
		return nil
	}
	t := now.Add(d)
	return &t
}

// reinforceCorroborateAsync records a write-time dedup hit against the memory
// it folded into: the same reinforce plus confidence growth reinforceResults
// already does for recall, but off the write path.
//
// These two ran inline on the fingerprint-hit and dedup-coalesce branches while
// every sibling call site backgrounded them, putting two extra store writes on
// the hot path of a write that had already decided its outcome. Honors
// syncReinforce so the tests that observe the result inline keep working.
func (s *Service) reinforceCorroborateAsync(ctx context.Context, m *memory.Memory) {
	if s.syncReinforce {
		s.reinforce(ctx, []store.Scored{{Memory: m}})
		s.corroborate(ctx, m)
		return
	}
	s.detach(ctx, reinforceTimeout, func(c context.Context) {
		s.reinforce(c, []store.Scored{{Memory: m}})
		s.corroborate(c, m)
	})
}
