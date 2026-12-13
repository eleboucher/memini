package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/rerank"
	"github.com/eleboucher/memini/internal/search"
	"github.com/eleboucher/memini/internal/store"
)

// RecallInput describes a hybrid recall query.
type RecallInput struct {
	Namespace string
	Query     string
	// NoReinforce returns and logs results without changing access counts,
	// access timestamps, confidence, or expiry. Use for automatic injection.
	NoReinforce bool
	// Source is the "why" behind this recall — which integration or code path
	// asked for it (documented vocabulary: "pretool", "session_start", "mcp",
	// "ui", "api", "answer", "doctor"). It is recorded verbatim in the recall
	// event's detail (including the zero-hit sentinel), never validated, so an
	// unknown value from a fail-soft client is logged rather than rejected.
	// "" means the caller supplied none (the event omits it).
	Source string
	Tiers  []memory.Tier
	// Levels restricts recall to memories whose derivation level matches one of the
	// listed values; empty means no level constraint.
	Levels []memory.Level
	// Tags narrows recall to memories carrying every listed tag (AND).
	Tags []string
	// Metadata narrows recall to memories whose top-level metadata contains each
	// listed key=value string pair (AND).
	Metadata map[string]string
	// ExcludeMetadata drops memories whose top-level metadata contains every
	// listed key=value pair (AND), applied after Metadata. Lets a caller exclude
	// its own session's just-captured turns from auto-recall.
	ExcludeMetadata map[string]string
	// ExcludeIDs drops memories with the listed ids, before ranking and Limit,
	// so an excluded hit never consumes a result slot. Lets a long-lived client
	// keep memories it has already injected out of recall and still receive the
	// next-best fresh hits. Capped at maxRecallExcludeIDs entries.
	ExcludeIDs []string
	// IncludeFreshTurns, when true, disables the server-side temporal echo
	// guard for this call: just-captured episodic turns (metadata.format="turn"
	// younger than the server's turnEchoWindow) are NOT dropped. Default
	// (false) means the guard fires — a just-captured turn is still live
	// context and must not be recalled back as long-term memory. Opt out only
	// when a caller genuinely needs fresh turns (e.g. a "what did I just say"
	// debug query).
	IncludeFreshTurns bool
	// IncludeHandoffs, when true, lets session handoffs into recall results for
	// this call. Default (false) excludes them: a handoff is a 100-300 line
	// prompt that shares lexical and embedding surface with almost every query
	// about the project, so left in the corpus it would crowd real facts out of
	// the top-k on unrelated questions. A handoff is reached deliberately — via
	// the briefing pointer and memory_get — not by recall. Set this only to
	// search across stored handoffs themselves.
	IncludeHandoffs bool
	// QueryRewrite, when true and an LLM answerer is configured, rewrites the
	// query into 2-3 diverse variants before recall and fuses the results via
	// RRF. Cheapest read-path LLM lever; opt-in per call. No-op when no answerer
	// is configured (falls through to single-query recall).
	QueryRewrite bool
	Limit        int
	// IncludeExpired / IncludeSuperseded relax the default live-only filter.
	IncludeExpired    bool
	IncludeSuperseded bool
	// AsOf, when non-zero, runs time-travel recall: it returns the facts whose
	// validity window contained AsOf (including ones since superseded), instead
	// of only currently-live memories.
	AsOf time.Time
	// Subtree expands recall to Namespace and every namespace nested under it
	// ("project" also reads "project/agent-a", "project/agent-b", ...), for the
	// multi-agent "read shared + private" pattern. Default (false) is exact scope,
	// so cross-agent recall never happens unless asked for.
	Subtree bool
	// Namespaces, when non-empty, REPLACES the default read set (Namespace +
	// ancestors + home + links, optionally + subtree) with exactly these
	// namespaces — no cascade merge, no subtree of Namespace unless an entry
	// spells it with "/*". Wins over Scope regardless of its value. An entry
	// ending in "/*" also includes every namespace nested under it. Max 16
	// entries; each is searched with the request's own tier filter (Tiers).
	Namespaces []string
	// Home is the caller's personal namespace (from the X-Memini-Home
	// header), merged read-only into the default read set — durable tiers
	// only, like an ancestor. Empty means no home leg.
	Home string
	// Scope selects the read-set shape: "" or "full" (default: Namespace +
	// ancestors + home + links), "project" (Namespace only, no cascade), or
	// "everywhere" (full + subtree). An unrecognized value is an invalid-input
	// error. Namespaces, when set, replaces the cascade outright regardless of
	// Scope (explicit beats scope). Subtree (legacy) still works standalone;
	// Scope "everywhere" is equivalent to Subtree: true.
	Scope string
	// MinScore, when > 0, overrides the server's default recallMinScore for
	// this call. Lets a caller request a stricter relevance floor per
	// integration (e.g. the pre-tool-use hook only injects highly-relevant
	// hits). 0 (the zero value) falls back to the server-wide gate. Only
	// meaningful with score fusion; RRF scores are not comparable to [0,1].
	MinScore float64
	// MinRankScore, when > 0, floors the FINAL ranked (composite) score — the
	// scale the response Score field and the activity feed show — applied after
	// re-ranking, so it changes only which hits reach the response, never the
	// candidate pool the reranker judged or its ordering. It is a distinct floor
	// from the two above: MinScore gates the raw fused (vector+keyword) score
	// pre-rank, the reranker's own MEMINI_RERANK_MIN_SCORE gates the absolute
	// cross-encoder score (never on the wire), and this gates the composite that
	// finalizeRecall re-attaches. Hits it drops are still logged to the activity
	// feed marked as filtered; results added by include_linked expansion are
	// exempt (the floor runs before expansion). Valid range is [0,1); 0 (the
	// zero value) disables it.
	MinRankScore float64
	// MinSemanticScore, when > 0, overrides the server's default
	// recallMinSemanticScore (the absolute vector-relevance gate) for this call.
	// 0 falls back to the server-wide gate.
	MinSemanticScore float64
	// SemanticReserve, when > 0, overrides the server's default
	// recallSemanticReserve (durable-tier slot reservation) for this call. 0
	// falls back to the server-wide value.
	SemanticReserve int
	// Degraded (output-only) is set to the degradation reason:
	// "embed_error"/"embed_timeout" when this recall fell back to keyword-only
	// search because the query embed failed or timed out, or
	// "rerank_error"/"rerank_timeout" when a relevance-gated reranker failed and
	// the result was withheld (that one wins when both happen: it is why the
	// result is empty). The caller passes the address of a local string; it is
	// left untouched (empty) on a healthy recall. nil disables reporting. Same
	// out-param pattern as MergeHint/AutoSuperseded on RememberInput.
	Degraded *string
	// DroppedNamespaces (output-only) receives the read-set namespaces whose
	// search failed and were skipped, so a caller can tell "nothing matched"
	// from "part of the corpus was unreachable". Empty on a healthy recall;
	// the primary namespace never appears here because losing it is fatal
	// rather than degrading. nil disables reporting. Same out-param pattern as
	// Degraded.
	DroppedNamespaces *[]string
	// ReadSet (output-only) is set to the resolved read-set — every namespace
	// this recall searched, with the origin recorded when that leg was
	// appended during resolution (primary/ancestor/home/link/call) and any
	// per-namespace tier restriction. The caller passes the address of a
	// local slice; it is left untouched (nil) when ReadSet is nil. Same
	// out-param pattern as Degraded — lets MCP/REST render read-set
	// provenance (e.g. "from: acme") without a second resolveReadSet call.
	ReadSet *[]ReadSetEntry
	// IncludeLinked, when true, expands recall to include memories linked to
	// any result via LinkedMemoryIDs (1-hop expansion). Linked memories that
	// are superseded are skipped. Default (false) is no expansion.
	IncludeLinked bool
	// MaxTokens, when > 0, is a server-enforced token budget over the final
	// ranked results: they fill in rank order until the estimated cost
	// (render.ApproxTokens over the shipped content + render.ItemOverheadTokens
	// per item) would exceed it, and the tail is dropped whole — except the
	// first result, which always ships (a non-empty recall never becomes
	// empty by budget). 0 is unbounded. See applyRecallBudget.
	MaxTokens int
	// EstimateConcise makes MaxTokens estimate over the CONCISE projection of
	// each result (summary-or-boundary-cut, render.SearchMax) instead of the
	// full content — set by callers whose response will ship the concise form
	// (REST response_format=concise), so the budget prices what actually goes
	// on the wire. It does NOT change what content ships; the response
	// projection stays the transport layer's job. Meaningless without
	// MaxTokens.
	EstimateConcise bool
	// Omitted (output-only) receives the number of results MaxTokens dropped
	// (0 without a budget or when everything fit). Same out-param pattern as
	// Degraded/ReadSet; nil disables reporting. The count also lands in the
	// recall activity event's detail as budget_omitted.
	Omitted *int
	// noEventLog suppresses this recall's activity event. Set on the per-variant
	// recalls of a query rewrite, which log once for the fused result instead.
	noEventLog bool
}

// durableTiers restricts a requested tier set to the durable tiers (semantic,
// procedural) that the global namespace may contribute. An empty request (all
// tiers) becomes durable-only; an episodic-only request yields none.
func durableTiers(requested []memory.Tier) []memory.Tier {
	if len(requested) == 0 {
		return []memory.Tier{memory.TierSemantic, memory.TierProcedural}
	}
	var out []memory.Tier
	for _, t := range requested {
		if t == memory.TierSemantic || t == memory.TierProcedural {
			out = append(out, t)
		}
	}
	return out
}

// embedRecallQuery embeds a recall query. With an embed budget set the call is
// bounded by it and guarded by recallEmbedBreaker: while the embedder is being
// skipped this returns errBreakerOpen at once, which the caller degrades to
// keyword-only search like any other embed failure. Without a budget an embed
// error is fatal to the recall, so the call is neither bounded nor skipped.
func (s *Service) embedRecallQuery(ctx context.Context, query string) ([]float32, error) {
	if s.recallEmbedTimeout <= 0 {
		return embed.EmbedQueryOne(ctx, s.embedder, s.queryPrefix+query)
	}
	if !s.recallEmbedBreaker.allow(s.now()) {
		return nil, errBreakerOpen
	}
	ectx, cancel := context.WithTimeout(embed.WithFallback(ctx), s.recallEmbedTimeout)
	defer cancel()
	v, err := embed.EmbedQueryOne(ectx, s.embedder, s.queryPrefix+query)
	switch {
	case err == nil:
		s.recallEmbedBreaker.success()
	case ctx.Err() != nil:
		// The caller went away or ran out of time; not the embedder's doing.
		s.recallEmbedBreaker.abandon()
	case isRateLimited(err):
		// Neither a failure nor a success. The breaker exists to stop a dead
		// embedder charging every recall its full timeout; a rate-limit answer
		// comes back at once, so skipping the call saves nothing, and an open
		// breaker would keep recalls keyword-only after the limit lifted.
		s.recallEmbedBreaker.abandon()
	default:
		s.recallEmbedBreaker.failure(s.now())
	}
	return v, err
}

// reportRecallDegraded records and surfaces a query-embed failure that
// downgraded a recall to keyword-only search. It is a no-op when embedErr is
// nil (the healthy path). degraded, when non-nil, receives the reason
// ("embed_error"/"embed_timeout") — the RecallInput.Degraded out-param.
func (s *Service) reportRecallDegraded(ctx context.Context, embedErr error, degraded *string) {
	if embedErr == nil {
		return
	}
	reason := "embed_error"
	if errors.Is(embedErr, context.DeadlineExceeded) {
		reason = "embed_timeout"
	}
	slog.WarnContext(ctx, "recall: query embed failed, falling back to keyword-only search", "reason", reason, "err", embedErr)
	s.metrics.RecallDegraded(reason)
	if degraded != nil {
		*degraded = reason
	}
}

// reportRecallFloored records candidates the composite floor (min_rank_score)
// dropped from one recall's response, to memini_recall_floored_total. A no-op
// when the floor bit nothing — absent, not zero, matching the event detail. A
// helper so the branch stays out of Recall's cyclomatic budget (at the limit).
func (s *Service) reportRecallFloored(tierFilter string, floored []store.Scored) {
	if len(floored) == 0 {
		return
	}
	s.metrics.RecallFloored(tierFilter, len(floored))
}

// validMinRankScore reports whether a per-call composite floor is in the valid
// half-open [0,1) range. 0 is valid (the disabled state); 1.0 would gate out
// even a perfect match, so it and anything above are rejected.
func validMinRankScore(v float64) bool {
	return v >= 0 && v < 1
}

// clampRecallLimit resolves a caller's limit to [1, maxRecallLimit], with the
// default of 10 for the zero value.
func clampRecallLimit(limit int) int {
	if limit <= 0 {
		return 10
	}
	if limit > maxRecallLimit {
		return maxRecallLimit
	}
	return limit
}

// Recall runs hybrid (vector + keyword) retrieval fused with RRF.
func (s *Service) Recall(ctx context.Context, in RecallInput) ([]store.Scored, error) {
	start := time.Now()
	tf := tierFilterLabel(in.Tiers)
	defer func() {
		s.metrics.OpDuration("recall", time.Since(start))
	}()
	if in.Namespace == "" {
		s.metrics.RecallResult("error", tf, "0")
		return nil, invalidInputf("recall: namespace is required")
	}
	if in.Query == "" {
		s.metrics.RecallResult("error", tf, "0")
		return nil, invalidInputf("recall: query is required")
	}
	scopeBare, scopeSubtree, err := parseScope(in.Scope)
	if err != nil {
		s.metrics.RecallResult("error", tf, "0")
		return nil, err
	}
	k := clampRecallLimit(in.Limit)
	if len(in.ExcludeIDs) > maxRecallExcludeIDs {
		s.metrics.RecallResult("error", tf, "0")
		return nil, invalidInputf("recall: %d exclude_ids exceeds the %d entry cap",
			len(in.ExcludeIDs), maxRecallExcludeIDs)
	}
	// The composite floor lives on the [0,1] final-score scale; 1.0 would gate
	// out even a perfect match, so the range is half-open. 0 disables it.
	if !validMinRankScore(in.MinRankScore) {
		s.metrics.RecallResult("error", tf, "0")
		return nil, invalidInputf("recall: min_rank_score %v is outside [0,1)", in.MinRankScore)
	}
	filter := store.Filter{
		Tiers:             in.Tiers,
		Levels:            in.Levels,
		Tags:              in.Tags,
		Metadata:          in.Metadata,
		ExcludeMetadata:   recallExcludeMetadata(in),
		ExcludeIDs:        in.ExcludeIDs,
		IncludeExpired:    in.IncludeExpired,
		IncludeSuperseded: in.IncludeSuperseded,
		Now:               s.now(),
		AsOf:              in.AsOf,
	}

	if results, ok := s.tryQueryRewrite(ctx, in); ok {
		return results, nil
	}

	// Embed the query and resolve the read-set concurrently: two independent
	// blocking calls (embedding, and — for subtree/explicit-namespace recalls —
	// a store.ListNamespaces scan), so overlapping them keeps only the slower on
	// the critical path.
	var vec []float32
	var embedErr error
	var entries []scopeEntry
	embedStart := time.Now()
	g1, g1ctx := errgroup.WithContext(ctx)
	g1.Go(func() error {
		v, err := s.embedRecallQuery(g1ctx, in.Query)
		if err != nil {
			// With an embed budget set, recall is best-effort: capture the error
			// and degrade to keyword-only rather than aborting the group.
			if s.recallEmbedTimeout > 0 {
				embedErr = err
				return nil
			}
			return fmt.Errorf("recall: embed: %w", err)
		}
		vec = v
		return nil
	})
	g1.Go(func() error {
		es, err := s.resolveReadSet(g1ctx, readScope{
			primary:  in.Namespace,
			home:     in.Home,
			explicit: in.Namespaces,
			subtree:  in.Subtree || scopeSubtree,
			bare:     scopeBare,
			reqTiers: in.Tiers,
		})
		if err != nil {
			return fmt.Errorf("recall: resolve read-set: %w", err)
		}
		entries = es
		return nil
	})
	if err := g1.Wait(); err != nil {
		s.metrics.RecallResult("error", tf, "0")
		return nil, err
	}
	s.metrics.OpDuration("recall_embed", time.Since(embedStart))
	s.reportRecallDegraded(ctx, embedErr, in.Degraded)
	if in.ReadSet != nil {
		*in.ReadSet = toReadSetEntries(entries)
	}

	// Over-fetch a deep candidate pool from each strategy: a memory ranked just
	// outside the top k in both legs is invisible at pool depth k, yet RRF would
	// rank it above single-leg hits. Fusion, re-rank, and dedup then cut the
	// pool back down to k.
	poolK := max(k*s.poolFactor, s.poolFloor)

	// Run both legs of every namespace concurrently into pre-sized,
	// index-addressed slots so there is no shared append to guard. SetLimit caps
	// in-flight store calls so a deep subtree can't exhaust the connection pool.
	searchStart := time.Now()
	vres := make([][]store.Scored, len(entries))
	kres := make([][]store.Scored, len(entries))
	//
	// Deliberately a plain errgroup.Group over ctx rather than
	// errgroup.WithContext: a derived context would let the FIRST leg to fail
	// cancel every sibling, so one unreachable ancestor or link namespace took
	// down a recall the primary namespace had already answered. Each leg now
	// records its own error and the group never short-circuits.
	verr := make([]error, len(entries))
	kerr := make([]error, len(entries))
	var g2 errgroup.Group
	g2.SetLimit(recallSearchConcurrency)
	for i, e := range entries {
		ns := e.ns
		f := filter
		if e.tiers != nil {
			f.Tiers = e.tiers // per-entry override (e.g. global namespace: durable tiers only)
		}
		if vec != nil {
			g2.Go(func() error {
				vres[i], verr[i] = withRawScore(s.vectorLeg(ctx, ns, vec, f, poolK))
				return nil
			})
		}
		g2.Go(func() error {
			kres[i], kerr[i] = s.store.KeywordSearch(ctx, ns, in.Query, f, poolK)
			return nil
		})
	}
	_ = g2.Wait() // every leg returns nil; failures are collected above
	if err := s.reportRecallLegs(ctx, entries, verr, kerr, in.DroppedNamespaces); err != nil {
		s.metrics.RecallResult("error", tf, "0")
		return nil, err
	}
	s.metrics.OpDuration("recall_search", time.Since(searchStart))

	// Absolute semantic-relevance gate: drop known vector candidates whose raw
	// score is below the floor before fusing. Keyword hits with no vector score
	// (vectorless or outside the bounded vector pool) remain eligible.
	if vec != nil {
		gateSemantic(vres, kres, s.resolveSemanticFloor(in))
	}

	ranked := s.fuseAndRank(in, vres, kres)
	// Reserve slots for durable tiers so episodic chatter can't crowd out
	// consolidated facts/rules; the pool is already relevance-filtered upstream.
	ranked = reserveDurableTiers(ranked, k, s.resolveSemanticReserve(in), s.reservePromoteRatio, s.reserveTopAnchor, s.reserveGate)
	ranked = s.applyTurnEchoGuard(in, ranked)
	var finalized []store.Scored
	if in.Source == "prompt" && !s.rerankPrompt {
		finalized = search.Dedup(ranked, k)
	} else {
		finalized = s.finalizeRecall(ctx, in.Query, ranked, k, in.Degraded)
	}
	// Composite floor: split the finalized (post-rerank) list into served +
	// floored on the final [0,1] score. Placed BEFORE maybeExpandLinked on
	// purpose — linked hits carry a synthetic 0.5×min-direct score a
	// post-expansion floor would nullify, so include_linked stays exempt. Floored
	// hits flow to event logging only; everything downstream (expansion,
	// reinforcement, the "served N" metric) sees the kept set alone. finalized is
	// kept intact as the pre-floor rank space the activity log ranks against.
	kept, floored := applyMinRankScore(finalized, in.MinRankScore)
	// Floored candidates must be visible, not silent: the count rides the
	// activity event (logRecallEvent stamps floored=N on the operation detail)
	// and the memini_recall_floored_total counter.
	s.reportRecallFloored(tf, floored)
	results := s.maybeExpandLinked(ctx, in, kept, k)
	// The token budget trims last, AFTER the floor and expansion, so it sees the
	// list the caller would otherwise receive. It trims BEFORE reinforcement and
	// logging: a result the budget dropped never reached the caller, so it must
	// neither count as used nor appear as served — the event instead records the
	// drop count (budget_omitted), keeping the omission visible. The Omitted
	// out-param is written inside applyRecallBudget.
	results, budgetOmitted := s.applyRecallBudget(in, s.visibleScored(ctx, results))
	if !in.NoReinforce {
		s.reinforceResults(ctx, results)
	}
	// Reinforcement rolls usage up into per-memory counters; the activity log
	// keeps the detail those counters throw away — which query served this
	// memory, at what rank, with what score. Floored hits are logged too (marked),
	// but never reinforced.
	s.logRecallEvent(ctx, in, finalized, results, floored, budgetOmitted)
	s.metrics.RecallResult("ok", tf, hitsBucket(len(results)))
	return results, nil
}

// fuseAndRank turns the per-namespace vector and keyword legs (index-aligned,
// already through the semantic gate) into one composite-ranked list.
func (s *Service) fuseAndRank(in RecallInput, vres, kres [][]store.Scored) []store.Scored {
	if s.anchoredRanking && s.scoreFusionAlpha >= 0 {
		return s.fuseAndRankAnchored(in, vres, kres)
	}
	perNS := make([][]store.Scored, len(vres))
	for i := range vres {
		perNS[i] = s.fuseLegs(vres[i], kres[i])
	}

	// Merge the per-namespace lists so each namespace's hits rank by their own
	// position rather than their offset in a concatenated slice. Honor the
	// configured fusion mode: score fusion (alpha >= 0) keeps scores in [0,1]
	// so the min-score gate below is meaningful; RRF preserves rank-only
	// fusion and is paired with a skipped gate.
	var fused []store.Scored
	if len(perNS) == 1 {
		fused = perNS[0]
	} else if s.scoreFusionAlpha >= 0 {
		fused = search.FuseScores(perNS, nil, 0)
	} else {
		fused = search.Fuse(perNS, 0, search.DefaultRRFK)
	}
	// Absolute relevance gate: drop candidates whose fused score is below the
	// threshold, preventing the "poison" problem where irrelevant memories are
	// min-max normalised into competitive values. Applied before composite
	// re-ranking and before the reranker, so low-scoring candidates never
	// consume the reranker's budget or pollute the result. Only meaningful for
	// score fusion (RRF scores are not comparable to the [0,1] threshold).
	// A per-call MinScore (set by the integration) overrides the server-wide
	// default, so a hook can request a stricter floor without changing the
	// global gate.
	fused = applyRecallScoreFloor(fused, s.scoreFusionAlpha, s.recallMinScore, in.MinScore)
	if s.temporalBoost > 0 && s.temporalAnchor != nil {
		return search.RerankTemporal(fused, in.Query, s.now(),
			search.DefaultRerankWeights, s.temporalAnchor, s.temporalBoost)
	}
	return search.Rerank(fused, s.now())
}

// fuseAndRankAnchored is fuseAndRank for the anchored ranking mode: every
// namespace's hits go into one vector list and one keyword list, fused once on
// an absolute scale (search.FuseAnchored), so a namespace with a single
// marginal hit cannot have it stretched to the top score. The scale's zero is
// the server-wide semantic floor, not a per-call override, so a score means the
// same thing on every call. The fused floor is the mode's own
// (anchoredMinScore): the legacy floor is calibrated against min-max scores.
func (s *Service) fuseAndRankAnchored(in RecallInput, vres, kres [][]store.Scored) []store.Scored {
	fused := search.FuseAnchored(slices.Concat(vres...), slices.Concat(kres...),
		in.Query, s.scoreFusionAlpha, s.recallMinSemanticScore)
	fused = applyRecallScoreFloor(fused, s.scoreFusionAlpha, s.anchoredMinScore, in.MinScore)
	if s.temporalBoost > 0 && s.temporalAnchor != nil {
		return search.RerankTemporalAnchored(fused, in.Query, s.now(), s.temporalAnchor, s.temporalBoost)
	}
	return search.RerankAnchored(fused, s.now())
}

// applyRecallScoreFloor applies the fused-score floor only for score fusion.
// RRF scores are not comparable to the [0,1] threshold.
func applyRecallScoreFloor(fused []store.Scored, alpha, defaultFloor, overrideFloor float64) []store.Scored {
	if !(alpha >= 0) {
		return fused
	}
	floor := defaultFloor
	if overrideFloor > 0 {
		floor = overrideFloor
	}
	if !(floor > 0) {
		return fused
	}
	filtered := make([]store.Scored, 0, len(fused))
	for _, r := range fused {
		if r.Score >= floor {
			filtered = append(filtered, r)
		}
	}
	return filtered
}

// keywordSearchReadSet runs keyword-only search across the read-set for
// primary (primary at its full tier filter, ancestor/home/link legs
// durable-only) and fuses the per-namespace lists the way Recall does. It
// backs the agentic answer loop's keyword_search tool so that tool honors the
// ancestor/home/link cascade like its semantic siblings (search_memory,
// recall_as_of), rather than seeing the primary namespace alone. scope selects
// the read-set shape (same vocabulary as RecallInput.Scope). Keyword-only —
// no query embedding — so it stays the exact-term fallback its callers expect.
func (s *Service) keywordSearchReadSet(ctx context.Context, primary, home, scope, query string, k int) ([]store.Scored, error) {
	bare, subtree, err := parseScope(scope)
	if err != nil {
		return nil, err
	}
	entries, err := s.resolveReadSet(ctx, readScope{
		primary: primary, home: home, subtree: subtree, bare: bare,
	})
	if err != nil {
		return nil, err
	}

	now := s.now()
	perNS := make([][]store.Scored, len(entries))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(recallSearchConcurrency)
	for i, e := range entries {
		f := store.Filter{Now: now}
		if e.tiers != nil {
			f.Tiers = e.tiers // durable-only override for cascade legs
		}
		g.Go(func() error {
			kw, err := s.store.KeywordSearch(gctx, e.ns, query, f, k)
			if err != nil {
				return fmt.Errorf("keyword search: %w", err)
			}
			perNS[i] = kw
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}

	var fused []store.Scored
	switch {
	case len(perNS) == 1:
		fused = perNS[0]
	case s.scoreFusionAlpha >= 0:
		fused = search.FuseScores(perNS, nil, 0)
	default:
		fused = search.Fuse(perNS, 0, search.DefaultRRFK)
	}
	if len(fused) > k {
		fused = fused[:k]
	}
	return fused, nil
}

// fuseLegs fuses the vector and keyword legs of one namespace into a single
// best-first list (RRF by default, or convex score fusion).
func (s *Service) fuseLegs(v, kw []store.Scored) []store.Scored {
	if s.scoreFusionAlpha >= 0 {
		return search.FuseScores([][]store.Scored{v, kw},
			[]float64{s.scoreFusionAlpha, 1 - s.scoreFusionAlpha}, 0)
	}
	return search.Fuse([][]store.Scored{v, kw}, 0, search.DefaultRRFK)
}

// resolveSemanticFloor returns the per-call MinSemanticScore override when set,
// else the server-wide recallMinSemanticScore.
func (s *Service) resolveSemanticFloor(in RecallInput) float64 {
	if in.MinSemanticScore > 0 {
		return in.MinSemanticScore
	}
	return s.recallMinSemanticScore
}

// resolveSemanticReserve returns the per-call SemanticReserve override when set,
// else the server-wide recallSemanticReserve.
func (s *Service) resolveSemanticReserve(in RecallInput) int {
	if in.SemanticReserve > 0 {
		return in.SemanticReserve
	}
	return s.recallSemanticReserve
}

// resolveTurnEchoWindow returns the effective temporal echo window: the
// server-wide default, unless the caller opted out via IncludeFreshTurns
// (returns 0 = disabled).
func (s *Service) resolveTurnEchoWindow(in RecallInput) time.Duration {
	if in.IncludeFreshTurns {
		return 0
	}
	return s.turnEchoWindow
}

// tryQueryRewrite handles the query-expansion path: when QueryRewrite is set
// and an answerer is configured, it rewrites the query into 2-3 variants and
// recalls each concurrently (bounded by recallSearchConcurrency), then fuses
// via RRF. Returns (results, true) when the path fires; (nil, false) to fall
// through to single-query recall.
//
// Results are collected into a pre-sized, index-addressed slice (one slot per
// variant) so fusion always sees the variants in expansion order regardless
// of which goroutine finishes first -- same fused order as the old sequential
// loop, just running concurrently.
//
// The variants are candidate generators, not recalls the caller made: each runs
// without reinforcement and without an activity event, and the fused set is
// clamped, budgeted, reinforced and logged once here, the way a single-query
// recall treats its own result. A variant that fails is left out of the fusion;
// only when every variant fails does the path fall through.
//
// The out-params (Degraded, ReadSet, DroppedNamespaces) are pointers; `sub := in`
// only copies the pointer, so handing every variant goroutine the same pointer
// would be a data race. Each variant instead gets its own local slot; once every
// variant has joined, the coordinating goroutine (this one, after g.Wait())
// writes the caller's out-params exactly once.
//
// MinRankScore rides through unchanged via `sub := in`, so each variant's own
// recall applies the composite floor to its result list; the RRF fusion below
// must NOT be re-floored — its scores are rank-reciprocal, a different scale the
// [0,1] floor is not comparable to.
func (s *Service) tryQueryRewrite(ctx context.Context, in RecallInput) ([]store.Scored, bool) {
	if !in.QueryRewrite || s.answerer == nil {
		return nil, false
	}
	queries := s.expandQueries(ctx, in.Query)
	if len(queries) <= 1 {
		return nil, false
	}
	results := make([][]store.Scored, len(queries))
	errs := make([]error, len(queries))
	degradedReasons := make([]string, len(queries))
	readSets := make([][]ReadSetEntry, len(queries))
	dropped := make([][]string, len(queries))
	// A plain group, not errgroup.WithContext: a derived context would let the
	// first variant to fail cancel the ones still running.
	var g errgroup.Group
	g.SetLimit(recallSearchConcurrency)
	for i, q := range queries {
		g.Go(func() error {
			sub := in
			sub.Query = q
			sub.QueryRewrite = false // prevent recursion into tryQueryRewrite
			sub.NoReinforce = true
			sub.noEventLog = true
			sub.Degraded = &degradedReasons[i]
			sub.ReadSet = &readSets[i]
			sub.DroppedNamespaces = &dropped[i]
			// The token budget belongs to the FUSED result the caller receives,
			// not to any one variant: a per-variant trim would starve fusion of
			// candidates another variant ranked lower but the fused order ranks
			// higher. It is applied once, below.
			sub.MaxTokens = 0
			sub.Omitted = nil
			results[i], errs[i] = s.Recall(ctx, sub)
			return nil
		})
	}
	_ = g.Wait() // every variant returns nil; failures are collected above
	first := -1
	for i, err := range errs {
		if err != nil {
			slog.WarnContext(ctx, "recall: query rewrite variant failed, fusing the rest", "err", err)
			continue
		}
		if first < 0 {
			first = i
		}
	}
	if first < 0 || ctx.Err() != nil {
		return nil, false
	}
	// Every variant resolves an identical read-set (same namespace/home/scope,
	// only Query differs), so the first that succeeded speaks for all.
	if in.ReadSet != nil {
		*in.ReadSet = readSets[first]
	}
	if in.DroppedNamespaces != nil {
		*in.DroppedNamespaces = dropped[first]
	}
	if in.Degraded != nil {
		for _, reason := range degradedReasons {
			if reason != "" {
				*in.Degraded = reason
				break
			}
		}
	}
	fused := search.Fuse(results, clampRecallLimit(in.Limit), search.DefaultRRFK)
	served, budgetOmitted := s.applyRecallBudget(in, s.visibleScored(ctx, fused))
	if !in.NoReinforce {
		s.reinforceResults(ctx, served)
	}
	s.logRecallEvent(ctx, in, fused, served, nil, budgetOmitted)
	return served, true
}

// applyTurnEchoGuard drops just-captured episodic turns (metadata.format="turn"
// younger than the server's window) unless the caller opted out. A just-captured
// turn is live context, not long-term memory — echoing it back makes the agent
// parrot itself.
func (s *Service) applyTurnEchoGuard(in RecallInput, ranked []store.Scored) []store.Scored {
	window := s.resolveTurnEchoWindow(in)
	if window <= 0 {
		return ranked
	}
	cutoff := s.now().Add(-window)
	filtered := ranked[:0]
	for _, r := range ranked {
		if r.Memory.Tier.Term() == memory.ShortTerm &&
			r.Memory.CreatedAt.After(cutoff) &&
			isTurnCapture(r.Memory.Metadata) {
			continue
		}
		filtered = append(filtered, r)
	}
	return filtered
}

// isTurnCapture reports whether metadata marks this memory as a captured turn
// (format="turn"), the content the echo guard targets.
func isTurnCapture(meta map[string]any) bool {
	v, ok := meta["format"].(string)
	return ok && v == "turn"
}

// filterFreshTurns drops just-captured episodic turns (metadata.format="turn"
// younger than the server's echo window) from a memory slice. Shared by Recall
// (via applyTurnEchoGuard on Scored) and Briefing (on raw memories), so the
// briefing's "recent" section doesn't echo a turn still in the caller's live
// transcript.
func (s *Service) filterFreshTurns(mems []*memory.Memory, now time.Time) []*memory.Memory {
	if s.turnEchoWindow <= 0 {
		return mems
	}
	cutoff := now.Add(-s.turnEchoWindow)
	filtered := mems[:0]
	for _, m := range mems {
		if m.Tier.Term() == memory.ShortTerm &&
			m.CreatedAt.After(cutoff) &&
			isTurnCapture(m.Metadata) {
			continue
		}
		filtered = append(filtered, m)
	}
	return filtered
}

// defaultReservePromoteRatio is the evictee-relative leg of the reserve's
// promotion gate: a durable takes a reserved slot only when its composite
// score is at least this fraction of the entry it would evict. 0.5 under the
// relevance-modulated composite imposes the same effective relevance bar the
// benched 0.6 imposed under the old additive composite, which gave durables a
// flat +0.2 floor. This leg is load-bearing on strong flat windows, where the
// evictee scores close to the top hit and the bar exceeds the anchor's: with
// it removed, the spray regression (bench/reserve_test.go) leaks an off-topic
// durable at 0.38x the window top. An adaptive window-percentile gate was
// rejected: a crowded-out durable scores below the window floor by
// construction.
const defaultReservePromoteRatio = 0.5

// defaultReserveTopAnchor is the absolute leg of the promotion gate: a durable
// must also score at least this fraction of the window's top hit. The
// evictee-relative leg degenerates on low-signal windows (one strong hit over
// a noise tail), where the evictee is itself noise and nearly any durable
// clears a bar derived from it. Benched (bench/quality_test.go): relevant
// buried facts score 0.47-0.74 of the window top, off-topic durables on weak
// windows at most ~0.22; 0.4 splits the bands with margin.
const defaultReserveTopAnchor = 0.4

// reserveDurableTiers recomposes a relevance-ordered pool so up to `reserve` of
// the top `limit` slots hold durable tiers (semantic/procedural): durables just
// outside the window are promoted in, evicting the lowest-relevance episodic
// entries, until the reserve is met. Promotion is relevance-gated so a query
// with no relevance-competitive durable keeps its pure-relevance window: a
// candidate must score at least ratio× the entry it evicts and topAnchor× the
// window's top hit, unless gate (bench builds only) replaces that bar.
//
// Promoted durables surface directly below the top hit rather than at the
// window bottom; the top hit is never displaced. Everything else keeps
// relevance order. reserve <= 0 or a pool no deeper than `limit` returns the
// input unchanged.
func reserveDurableTiers(ranked []store.Scored, limit, reserve int, ratio, topAnchor float64, gate reserveGate) []store.Scored {
	if reserve <= 0 || limit <= 0 || len(ranked) <= limit {
		return ranked
	}
	if reserve > limit {
		reserve = limit
	}
	durable := func(t memory.Tier) bool { return t == memory.TierSemantic || t == memory.TierProcedural }

	selected := make(map[int]struct{}, limit)
	durableCount := 0
	for i := range limit {
		selected[i] = struct{}{}
		if durable(ranked[i].Memory.Tier) {
			durableCount++
		}
	}
	if durableCount >= reserve {
		return ranked
	}

	for i := limit; i < len(ranked) && durableCount < reserve; i++ {
		if !durable(ranked[i].Memory.Tier) {
			continue
		}
		evict := -1
		for j := limit - 1; j >= 0; j-- {
			if _, ok := selected[j]; ok && !durable(ranked[j].Memory.Tier) {
				evict = j
				break
			}
		}
		if evict < 0 {
			break // window is all durable; nothing to give up
		}
		bar := gate.bar(ranked, limit, max(ratio*ranked[evict].Score, topAnchor*ranked[0].Score))
		if ranked[i].Score < bar {
			// Not relevance-competitive with what it would displace. Later
			// candidates score lower still and (in ratio mode) the bar never
			// falls — the anchor leg is fixed and each eviction only raises
			// the evictee leg — so none of them can clear it either.
			break
		}
		delete(selected, evict)
		selected[i] = struct{}{}
		durableCount++
	}

	window := make([]store.Scored, 0, limit)
	promoted := make([]store.Scored, 0, reserve)
	rest := make([]store.Scored, 0, len(ranked))
	for i := range ranked {
		_, ok := selected[i]
		switch {
		case ok && i < limit:
			window = append(window, ranked[i])
		case ok:
			promoted = append(promoted, ranked[i])
		default:
			rest = append(rest, ranked[i])
		}
	}
	head := min(1, len(window))
	out := make([]store.Scored, 0, len(ranked))
	out = append(out, window[:head]...)
	out = append(out, promoted...)
	out = append(out, window[head:]...)
	return append(out, rest...)
}

// defaultImportancePoolReserve is how many rerank-pool slots are held for
// high-importance candidates by default. 2 mirrors the durable-tier reserve: a
// couple of slots is enough to rescue the buried fact a query is really about
// without meaningfully thinning the reranker's topical candidate set.
const defaultImportancePoolReserve = 2

// defaultImportancePoolMin is the effective-importance bar for a reserved pool
// slot. Tier seeding hands ordinary memories importance in the 0.1-0.6 range, so
// 0.75 admits only what an LLM assessment (or an explicit user value) marked as
// genuinely important — the reserve stays dormant on a baseline corpus.
const defaultImportancePoolMin = 0.75

// reserveImportantPool recomposes the reranker's candidate pool so up to
// `reserve` of its slots hold high-importance candidates — effective importance
// >= minImp — that the composite score buried below the pool cut. Candidates are
// promoted from beyond `poolSize` by swapping with the lowest-scoring entry of
// the band [k, poolSize) that does not itself clear minImp.
//
// The [0, k) prefix is never touched, by construction, and that is the whole
// safety argument. A reranker re-scores every candidate it is shown and ignores
// the order they arrive in, so this changes pool MEMBERSHIP only: it can rescue
// a candidate the fused score left below the cut, and it cannot reorder what the
// reranker returns. Every path that bypasses the reranker's verdict — no
// reranker at all, rerank error, timeout, no matched IDs — still returns the
// composite top-k byte-identical to what it returns with the reserve disabled.
//
// Promotion is relevance-gated exactly like reserveDurableTiers: a candidate
// must score at least ratio× the entry it evicts and topAnchor× the pool's top
// hit, so an important-but-off-topic memory cannot crowd a genuinely relevant
// candidate out of the reranker's view. The list is score-ordered, so the first
// candidate to fail the gate ends the walk — later ones score lower still.
//
// deduped must already be deduplicated (finalizeRecall dedups uncapped before
// calling): promoting a duplicate of a band entry would otherwise smuggle a
// repeat into the pool that Dedup had already removed.
func reserveImportantPool(deduped []store.Scored, k, poolSize, reserve int, minImp, ratio, topAnchor float64) []store.Scored {
	if reserve <= 0 || k < 0 || poolSize <= k || len(deduped) <= poolSize {
		return deduped
	}
	important := func(r store.Scored) bool { return r.Memory.EffectiveImportance() >= minImp }

	count := 0
	for _, r := range deduped[:poolSize] {
		if important(r) {
			count++
		}
	}
	if count >= reserve {
		return deduped
	}

	// Copy before mutating: callers hand us a list they may still hold (the
	// fallback paths re-derive theirs from `ranked`, but a swap in place would
	// make this helper quietly destructive).
	out := slices.Clone(deduped)
	for i := poolSize; i < len(out) && count < reserve; i++ {
		if !important(out[i]) {
			continue
		}
		// Lowest-scoring evictable band entry. Already-important entries are
		// skipped (they are what the reserve exists to keep) and [0, k) is off
		// limits, so the scan floor is k.
		evict := -1
		for j := poolSize - 1; j >= k; j-- {
			if !important(out[j]) {
				evict = j
				break
			}
		}
		if evict < 0 {
			break // band is all important already; nothing left to give up
		}
		if out[i].Score < max(ratio*out[evict].Score, topAnchor*out[0].Score) {
			// Not relevance-competitive with what it would displace. Later
			// candidates score lower still and the bar never falls — the anchor
			// leg is fixed and each eviction only raises the evictee leg — so
			// none of them can clear it either.
			break
		}
		out[i], out[evict] = out[evict], out[i]
		count++
	}
	return out
}

// gateSemantic drops known vector candidates scoring below floor. Keyword hits
// are restricted only when their ID was present in the vector leg: vectorless
// memories and candidates outside the bounded vector pool have no raw semantic
// score to gate on and must remain keyword-searchable. floor <= 0 is a no-op.
// vres and kres are per-namespace, index-aligned, and filtered in place.
func gateSemantic(vres, kres [][]store.Scored, floor float64) {
	if floor <= 0 {
		return
	}
	for i := range vres {
		known := make(map[string]float64, len(vres[i]))
		kept := vres[i][:0]
		for _, r := range vres[i] {
			known[r.Memory.ID] = r.Score
			if r.Score >= floor {
				kept = append(kept, r)
			}
		}
		vres[i] = kept
		keptKW := kres[i][:0]
		for _, r := range kres[i] {
			if score, ok := known[r.Memory.ID]; !ok || score >= floor {
				keptKW = append(keptKW, r)
			}
		}
		kres[i] = keptKW
	}
}

// applyMinRankScore partitions a finalized (re-ranked) result list on the final
// composite score: hits at or above floor are kept, the rest are floored. Both
// slices preserve the input order. A floor of 0 (or below) is a no-op that keeps
// everything — the disabled state. The score compared is the composite that
// finalizeRecall re-attached, the same value the response and activity feed show.
//
// Callers must run this BEFORE any include_linked expansion: expandLinked assigns
// linked hits a synthetic score (0.5 × the min direct score) that a floor applied
// afterward would wrongly drop, silently defeating include_linked. Keeping the
// floor upstream of expansion is what makes linked hits exempt.
func applyMinRankScore(results []store.Scored, floor float64) (kept, floored []store.Scored) {
	if floor <= 0 {
		return results, nil
	}
	for _, r := range results {
		if r.Score >= floor {
			kept = append(kept, r)
		} else {
			floored = append(floored, r)
		}
	}
	return kept, floored
}

// maybeExpandLinked conditionally expands results to include linked memories.
func (s *Service) maybeExpandLinked(ctx context.Context, in RecallInput, results []store.Scored, k int) []store.Scored {
	if !in.IncludeLinked || len(results) == 0 {
		return results
	}
	return s.expandLinked(ctx, results, k)
}

// expandLinked expands results by including memories linked via LinkedMemoryIDs
// (1-hop expansion). Linked memories that are superseded or already in results
// are skipped. Linked results get a score penalty (multiplied by 0.5) so they
// rank below direct hits. The result is re-sorted and truncated to k.
func (s *Service) expandLinked(ctx context.Context, results []store.Scored, k int) []store.Scored {
	// Collect unique linked IDs not already in results, paired with the
	// namespace of the result that linked to them: LinkedMemoryIDs is written
	// alongside its owning memory, so a link always resolves within that
	// memory's own namespace — which, with a multi-namespace read-set, may
	// differ from the request's primary namespace.
	type fetch struct{ id, ns string }
	seen := make(map[string]bool, len(results))
	for _, r := range results {
		seen[r.Memory.ID] = true
	}
	var toFetch []fetch
	for _, r := range results {
		for _, lid := range r.Memory.LinkedMemoryIDs {
			if !seen[lid] {
				seen[lid] = true
				toFetch = append(toFetch, fetch{id: lid, ns: r.Memory.Namespace})
			}
		}
	}
	if len(toFetch) == 0 {
		return results
	}

	// Fetch each linked memory. Skip superseded ones.
	var linked []store.Scored
	// Assign linked memories a score penalty: 0.5 × the minimum score among
	// direct results. This ensures linked hits rank below all direct hits.
	minScore := results[len(results)-1].Score
	for _, f := range toFetch {
		m, err := s.store.Get(ctx, f.ns, f.id)
		if errors.Is(err, store.ErrNotFound) {
			continue // stale link: memory was deleted
		}
		if err != nil {
			slog.WarnContext(ctx, "recall: linked fetch failed", "id", f.id, "namespace", f.ns, "err", err)
			continue
		}
		if m.SupersededBy != nil {
			continue // stale link: target was superseded
		}
		linked = append(linked, store.Scored{
			Memory: m,
			Score:  minScore * 0.5, // penalty factor
		})
	}
	if len(linked) == 0 {
		return results
	}

	// Merge, sort by score descending, truncate to k.
	merged := make([]store.Scored, 0, len(results)+len(linked))
	merged = append(merged, results...)
	merged = append(merged, linked...)
	slices.SortFunc(merged, func(a, b store.Scored) int {
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		return 0
	})
	if k > 0 && len(merged) > k {
		merged = merged[:k]
	}
	return merged
}

// finalizeRecall dedups the composite-ranked candidates to the result set. With
// no reranker it simply caps at k; with one it reranks the top rerankPool
// candidates (at least k) by the reranker's verdict and returns up to k, after
// reserveImportantPool has swapped any high-importance stragglers into that pool.
// A rerank failure falls back to the composite order unless a configured
// relevance gate requires an empty result, in which case degraded (the
// RecallInput.Degraded out-param) receives the reason so the empty result does
// not read as "nothing matched". The reserve only ever touches candidates at or
// past position k, so the ungated fallback is byte-identical either way.
func (s *Service) finalizeRecall(ctx context.Context, query string, ranked []store.Scored, k int, degraded *string) []store.Scored {
	if s.reranker == nil {
		return search.Dedup(ranked, k)
	}
	// Rerank deeper than the caller asked for so the reranker can promote a
	// memory the fused retrieval score left just below the cut. Capping the pool
	// at k would let it reorder the result set but never change its membership,
	// which is where most of a cross-encoder's value lives. The candidates are
	// already retrieved; the extra depth costs reranker time, not another search.
	poolSize := max(s.rerankPool, k)
	// Dedup UNCAPPED before reserving, then cut. Reserving on raw `ranked` would
	// break the prefix invariant: the fallback below re-derives its result with
	// Dedup(ranked, k), which draws replacements for top-k duplicates from beyond
	// position k — exactly the region the reserve swaps entries out of. Deduping
	// first keeps the two views of the top k in lockstep. `ranked` is already
	// bounded by the recall pool, so the uncapped dedup is cheap.
	deduped := search.Dedup(ranked, 0)
	deduped = reserveImportantPool(deduped, k, poolSize,
		s.importancePoolReserve, s.importancePoolMin, s.reservePromoteRatio, s.reserveTopAnchor)
	pool := deduped
	if poolSize > 0 && len(pool) > poolSize {
		pool = pool[:poolSize]
	}
	cands := make([]rerank.Candidate, len(pool))
	for i, r := range pool {
		// Judge the passage that matched, when chunked recall found one. The
		// rerankers cut a candidate to their own budget (300 bytes for the LLM
		// backend, 2048 runes for the cross-encoder), so handing over a long
		// memory means judging a prefix that need not contain the passage that
		// retrieved it — and because the pool is deeper than k, rerank changes
		// membership: it would DROP the memory chunked recall just surfaced. The
		// whole memory stays the candidate whenever no chunk matched.
		content := r.Memory.Content
		if r.MatchedChunk != "" {
			content = r.MatchedChunk
		}
		cands[i] = rerank.Candidate{ID: r.Memory.ID, Content: content}
	}
	// Bound the rerank by the configured timeout and, when the caller imposed a
	// deadline, by the time left before it minus a response margin — whichever is
	// tighter. If no time remains, skip the rerank and use the configured
	// fallback so the caller gets a result before its deadline rather than after.
	budget := s.rerankTimeout
	if dl, ok := ctx.Deadline(); ok {
		rem := time.Until(dl) - rerankResponseMargin
		if rem <= 0 {
			return s.rerankUnavailable(ctx, "no time left to rerank", context.DeadlineExceeded, ranked, k, degraded)
		}
		if budget <= 0 || rem < budget {
			budget = rem
		}
	}
	if !s.rerankBreaker.allow(s.now()) {
		return s.rerankUnavailable(ctx, "reranker skipped", errBreakerOpen, ranked, k, degraded)
	}
	rctx := ctx
	if budget > 0 {
		var cancel context.CancelFunc
		rctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	start := time.Now()
	order, err := s.reranker.Rerank(rctx, query, cands)
	s.metrics.OpDuration("rerank", time.Since(start))
	if err != nil {
		// A call cut short by the caller (gone, or a deadline tighter than the
		// rerank timeout) says nothing about the reranker's health.
		if ctx.Err() != nil || (errors.Is(err, context.DeadlineExceeded) && budget != s.rerankTimeout) {
			s.rerankBreaker.abandon()
		} else {
			s.rerankBreaker.failure(s.now())
		}
		return s.rerankUnavailable(ctx, "rerank failed", err, ranked, k, degraded)
	}
	s.rerankBreaker.success()
	byID := make(map[string]store.Scored, len(pool))
	for _, r := range pool {
		byID[r.Memory.ID] = r
	}
	out := make([]store.Scored, 0, len(order))
	for _, id := range order {
		if r, ok := byID[id]; ok {
			out = append(out, r)
			delete(byID, id)
		}
	}
	if len(out) == 0 {
		if s.rerankEmptyVerdict {
			// A score-gated reranker dropping the whole pool is a verdict —
			// "nothing relevant exists" — not a failure to paper over with the
			// ungated composite order. Recorded as "empty" (vs "ok"/"fallback")
			// so operators can watch the gate's collapse rate.
			slog.DebugContext(ctx, "recall: rerank gated out every candidate, returning empty", "backend", s.rerankName)
			s.metrics.RerankResult(s.rerankName, "empty")
			return out
		}
		slog.WarnContext(ctx, "recall: rerank matched no candidates, using composite order", "backend", s.rerankName)
		s.metrics.RerankResult(s.rerankName, "fallback")
		return search.Dedup(ranked, k)
	}
	if k > 0 && len(out) > k {
		out = out[:k]
	}
	s.metrics.RerankResult(s.rerankName, "ok")
	return out
}

// rerankUnavailable is finalizeRecall's result when the reranker could not
// judge the pool (it failed, timed out, is being skipped, or there was no time
// to call it). Ungated, recall keeps the composite order. With a relevance gate
// configured the result is empty — the gate exists to keep ungated candidates
// out — and the recall is marked degraded ("rerank_error"/"rerank_timeout").
func (s *Service) rerankUnavailable(
	ctx context.Context, cause string, err error, ranked []store.Scored, k int, degraded *string,
) []store.Scored {
	s.metrics.RerankResult(s.rerankName, "fallback")
	if !s.rerankEmptyVerdict {
		slog.WarnContext(ctx, "recall: "+cause+", using composite order", "backend", s.rerankName, "err", err)
		return search.Dedup(ranked, k)
	}
	reason := "rerank_error"
	if errors.Is(err, context.DeadlineExceeded) {
		reason = "rerank_timeout"
	}
	slog.WarnContext(ctx, "recall: "+cause+", returning empty because relevance gate is configured",
		"backend", s.rerankName, "reason", reason, "err", err)
	s.metrics.RecallDegraded(reason)
	if degraded != nil {
		*degraded = reason
	}
	return nil
}

// reinforceResults records that recalled memories were used. By default it runs
// in the background so recall latency excludes the reinforcement writes; tests
// can force synchronous behaviour with WithSyncReinforce.
func (s *Service) reinforceResults(ctx context.Context, results []store.Scored) {
	// Filter here, not in reinforce(): the write-dedup callers (dedupExisting,
	// fingerprintHit) invoke reinforce() directly with a memory they want
	// corroborated. Markers stay in recall output; only their reinforce is skipped.
	if s.reinforceSkipMarkers {
		kept := results[:0:0]
		for _, r := range results {
			if !isSessionMarker(r.Memory) {
				kept = append(kept, r)
			}
		}
		results = kept
	}
	if len(results) == 0 {
		return
	}
	if s.syncReinforce {
		s.reinforce(ctx, results)
		return
	}
	// Detach from the request lifetime but keep its values; bound the work.
	s.detach(ctx, reinforceTimeout, func(rctx context.Context) {
		s.reinforce(rctx, results)
	})
}

// isSessionMarker reports whether m is a session-end / stop hook digest.
func isSessionMarker(m *memory.Memory) bool {
	return strings.HasPrefix(m.ID, sessionEndIDPrefix) ||
		strings.HasPrefix(m.ID, stopIDPrefix)
}

// reinforce records that recalled memories were just used: it bumps their
// access stats and slides the expiry forward by each memory's own lifetime, so
// frequently recalled memories don't decay. Best-effort — a failure never fails
// the recall.
func (s *Service) reinforce(ctx context.Context, results []store.Scored) {
	now := s.now()
	// Group by (namespace, ttl): Reinforce is namespace-scoped and writes one new
	// expiry per call, so memories sliding by the same lifetime batch together.
	type key struct {
		ns  string
		ttl time.Duration
	}
	byKey := map[key][]string{}
	for _, r := range results {
		k := key{r.Memory.Namespace, reinforceTTL(r.Memory)}
		byKey[k] = append(byKey[k], r.Memory.ID)
	}
	for k, ids := range byKey {
		var newExpiry *time.Time
		if k.ttl > 0 { // expiring memories slide their expiry forward on use
			t := now.Add(k.ttl)
			newExpiry = &t
		}
		if err := s.store.Reinforce(ctx, k.ns, ids, now, newExpiry); err != nil {
			// Persistent failures here mean TTLs stop sliding and promotion
			// never fires, so make them observable even though the recall
			// itself must not fail.
			slog.WarnContext(ctx, "recall: reinforce failed",
				"namespace", k.ns, "ttl", k.ttl, "count", len(ids), "err", err)
			s.metrics.ReinforceResult("error")
			continue
		}
		s.metrics.ReinforceResult("ok")
	}
}

// reinforceTTL is the lifetime to slide a recalled memory's expiry by: the
// caller's configured TTL when one was recorded at write time (see
// ttlSecondsMetaKey), else the tier default. Returning 0 means "do not slide"
// (durable memories with no recorded TTL).
func reinforceTTL(m *memory.Memory) time.Duration {
	if m.Metadata != nil {
		if secs, ok := metaSeconds(m.Metadata[ttlSecondsMetaKey]); ok && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	return m.Tier.DefaultTTL()
}

// metaSeconds reads a seconds count from a metadata value, tolerating the
// float64 that JSON round-tripping produces as well as integer types.
func metaSeconds(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	default:
		return 0, false
	}
}

// tierFilterLabel returns a low-cardinality label summarising the tier
// filter a recall was issued with. Mixed means more than one distinct
// non-empty value; all means none.
func tierFilterLabel(tiers []memory.Tier) string {
	switch len(tiers) {
	case 0:
		return "all"
	case 1:
		return string(tiers[0])
	default:
		return "mixed"
	}
}

// hitsBucket returns a coarse bucket of n for use as a Prometheus label.
func hitsBucket(n int) string {
	switch {
	case n <= 0:
		return "0"
	case n == 1:
		return "1"
	case n <= 5:
		return "2-5"
	case n <= 20:
		return "6-20"
	default:
		return "21+"
	}
}

// reportRecallLegs resolves the per-leg outcomes of the search fan-out into
// either a fatal error or a degraded-but-usable result.
//
// The rule is that the PRIMARY namespace failing is fatal while a secondary leg
// failing is a degrade. A recall that returns nothing from the namespace you
// asked about is not a degraded recall, it is a failed one, and returning empty
// would produce exactly the confident negative the MCP tool description warns
// agents about. A missing ancestor or link, by contrast, costs breadth the
// caller can be told about.
//
// The primary is identified by its origin rather than by position: primaryFirst
// leaves entries untouched when the primary is absent entirely (an explicit
// read set can name namespaces that exclude it), so entries[0] is not reliably
// the primary. With no primary leg at all, nothing is fatal and an empty result
// is legitimate.
//
// A cancelled request context is fatal too, never "partial": the caller went
// away, so reporting incomplete results as if they were the answer would be a
// lie about coverage.
func (s *Service) reportRecallLegs(
	ctx context.Context, entries []scopeEntry, verr, kerr []error, dropped *[]string,
) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var names []string
	for i, e := range entries {
		switch {
		case kerr[i] != nil && e.origin == OriginPrimary:
			// The keyword leg is the one leg every recall has, so losing it
			// means the namespace the caller asked about contributed nothing.
			return fmt.Errorf("recall: keyword search: %w", kerr[i])
		case kerr[i] != nil:
			// A secondary namespace is gone entirely; keep the rest and name it.
			slog.WarnContext(ctx, "recall: namespace unavailable, answering without it",
				"namespace", e.ns, "origin", e.origin, "err", kerr[i])
			s.metrics.RecallDegraded("namespace_unavailable")
			names = append(names, e.ns)
		case verr[i] != nil:
			// Vector leg only: this namespace falls back to keyword results,
			// the same degradation a failed query embed already produces.
			slog.WarnContext(ctx, "recall: vector leg failed, using this namespace's keyword results only",
				"namespace", e.ns, "origin", e.origin, "err", verr[i])
			s.metrics.RecallDegraded("vector_leg_failed")
		}
	}
	if dropped != nil {
		*dropped = names
	}
	return nil
}
