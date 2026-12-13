package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/eleboucher/memini/internal/chunk"
	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/extract"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/rerank"
	"github.com/eleboucher/memini/internal/search"
	"github.com/eleboucher/memini/internal/store"
)

// ttlSecondsMetaKey records a memory's caller-configured TTL (in seconds) so
// reinforcement can slide its expiry by the intended lifetime rather than the
// tier default. Only set when the caller supplied a custom positive TTL.
const ttlSecondsMetaKey = "ttl_seconds"

// Session-marker id prefixes written by the Claude Code session-end / stop
// hooks (plugin/scripts/session-end.mjs, stop.mjs). See WithReinforceSkipMarkers.
const (
	sessionEndIDPrefix = "session-end:"
	stopIDPrefix       = "stop:"
)

// distillOnWriteTimeout is the default bound on one write-time distillation
// (LLM call + fact writes), overridable via WithDistillTimeout; distillSemCap
// bounds concurrent write-time distillations.
const (
	distillOnWriteTimeout = 60 * time.Second
	distillSemCap         = 4
)

// Recall tuning.
const (
	reinforceTimeout = 10 * time.Second
	// similarityJobTimeout bounds one detached write-time similarity job
	// (corroboration or contradiction routing): a vector search plus at most a
	// couple of small writes.
	similarityJobTimeout = 30 * time.Second

	// recallPoolFactor / recallPoolFloor size the per-leg candidate pool for
	// hybrid recall: each leg over-fetches max(k*factor, floor) so a memory
	// ranked just outside the top k in both legs can still win after RRF fusion.
	recallPoolFactor = 5
	recallPoolFloor  = 50

	// maxRecallLimit caps a recall's result count, since poolK over-fetches
	// k*recallPoolFactor per leg per namespace — an unbounded limit is a cheap
	// way to amplify load.
	maxRecallLimit = 100

	// maxRecallExcludeIDs caps ExcludeIDs (mirrors the spec's maxItems): each id
	// becomes a SQL parameter on every search leg, so an unbounded list is a
	// cheap way to bloat every query in the fan-out.
	maxRecallExcludeIDs = 512

	// recallSearchConcurrency caps how many search legs run at once across all
	// namespaces. A subtree recall fans out two legs per namespace; this bound
	// keeps a deep subtree from exhausting the store's connection pool.
	recallSearchConcurrency = 16

	// readSetMaxEntries caps a read-set after subtree/pattern expansion (raw
	// per-call namespace lists are capped separately, at readSetMaxExplicit,
	// before expansion). A read-set over the cap is clamped, keeping the
	// primary namespace first.
	readSetMaxEntries = 64

	// readSetMaxExplicit caps the raw per-call namespaces list before
	// subtree/pattern expansion; see resolveExplicitReadSet.
	readSetMaxExplicit = 16
)

// RecallPoolSize is the per-leg candidate pool Recall over-fetches for a
// final result count of k, with the default pool sizing. Exported so external
// pipelines (bench) that re-create recall stage-by-stage match production
// instead of hardcoding the constants.
func RecallPoolSize(k int) int { return max(k*recallPoolFactor, recallPoolFloor) }

// Metrics receives service-level events for observability. Methods must be safe
// for concurrent use; a nil Metrics is replaced by a no-op.
type Metrics interface {
	// ConsolidateResult records one consolidation outcome: one of
	// "gated", "new", "update", "supersede", "noop", "error",
	// "skipped_truncated", "dropped".
	ConsolidateResult(result string)
	// ConsolidateQueueDepth reports the current async queue depth.
	ConsolidateQueueDepth(depth int)
	// ConsolidateGate records one similarity-gate verdict: passed means the
	// nearest candidate cleared the gate and the LLM is about to be asked.
	ConsolidateGate(passed bool)
	// RememberResult records the outcome of a Remember call: result is
	// "ok"|"error" and tier is the memory's tier.
	RememberResult(result, tier string)
	// RecallResult records the outcome of a Recall call. result is
	// "ok"|"error"; tierFilter is one of "all"|"working"|"episodic"|
	// "semantic"|"procedural"|"mixed"; hitsBucket is a pre-bucketed
	// count of returned memories: "0"|"1"|"2-5"|"6-20"|"21+".
	RecallResult(result, tierFilter, hitsBucket string)
	// ForgetResult records the outcome of a Forget call: "ok"|"not_found"|"error".
	ForgetResult(result string)
	// SupersedeResult records the outcome of a Supersede call:
	// "ok"|"not_found"|"error". Supersede tombstones a memory (sets
	// superseded_by) rather than deleting it; the maintenance sweeper
	// hard-deletes tombstoned rows after TombstoneTTL.
	SupersedeResult(result string)
	// PromoteResult records one Promote batch: result is "ok"|"error";
	// facts is the number of semantic facts written.
	PromoteResult(result string, facts int)
	// FsckResult records one fsck pass: "ok"|"error". Counters for the
	// work done (purged, evicted, duplicate groups) are exposed separately
	// via the store's maintenance metrics.
	FsckResult(result string)
	// OpDuration observes end-to-end latency for a public operation
	// (e.g. "recall", "answer").
	OpDuration(op string, d time.Duration)
	// AnswerResult records one Answer call: "ok" or "error".
	AnswerResult(result string)
	// RerankResult records one recall rerank attempt: backend is the reranker's
	// label ("llm"|"cross_encoder"); result is "ok" or "fallback".
	RerankResult(backend, result string)
	// RecallDegraded records one degraded recall. reason is "embed_timeout" or
	// "embed_error" (the query embed failed, recall fell back to keyword-only),
	// "rerank_timeout" or "rerank_error" (a relevance-gated reranker failed, so
	// the result was withheld), "namespace_unavailable" or "vector_leg_failed".
	RecallDegraded(reason string)
	// RecallFloored records the candidates one recall's composite floor
	// (min_rank_score) dropped from the response. Called once per recall that
	// floored anything, with the drop count; tierFilter matches RecallResult's
	// label.
	RecallFloored(tierFilter string, n int)
	// RememberDegraded records one write that stored without a vector (embedding
	// omitted, keyword-searchable only, marked pending_embed) because the content
	// embed failed or timed out. reason is "embed_timeout" or "embed_error".
	RememberDegraded(reason string)
	// WriteSanitized records one ingestion content-hygiene action: "cleaned"
	// (unambiguous corruption stripped from content) or "quarantined"
	// (script-salad downranked when corruption quarantine is enabled).
	WriteSanitized(action string)
	// ReinforceResult records one best-effort recall reinforcement write:
	// "ok" or "error".
	ReinforceResult(result string)
	// DedupTombstoned records the total memories tombstoned by one one-shot
	// Service.Dedup call. Called once per call.
	DedupTombstoned(n int)
	// CorroborateResult records one corroboration-routing attempt on a fresh
	// short-term write: "corroborated" (durable fact reinforced), "cooldown"
	// (match found but inside the per-fact window), "miss" (no durable
	// neighbour at or above the threshold), or "error".
	CorroborateResult(result string)
	// ContradictResult records one contradiction-routing attempt on a fresh
	// durable write: "contradicted" (stale fact invalidated), "no_signal" (a
	// near neighbour, but the detector saw no value/polarity change), "cooldown"
	// (match inside the per-fact window), "miss" (no durable neighbour at or
	// above the threshold, or an untracked-confidence row), or "error".
	ContradictResult(result string)
	// TierClassified records an omitted-tier write the marker classifier
	// routed to a durable tier; tier is "semantic" or "procedural".
	TierClassified(tier string)
	// InjectedResult records one bucket of a client injection-telemetry
	// report (RecordInjected): surface is the reporting hook surface
	// ("briefing"|"prompt"|"pretool"); result is "injected" or a suppression
	// reason ("suppressed_seen"|"suppressed_cooldown"|"suppressed_budget"|
	// "suppressed_unchanged"|"suppressed_score"); n is how many memories fell
	// in that bucket. Zero buckets are not reported.
	InjectedResult(surface, result string, n int)
	// InjectedTokens adds a report's client-side estimate of the tokens its
	// injections consumed, by surface.
	InjectedTokens(surface string, tokens int)
	// EmbedBackfillPending reports the number of memories still marked
	// pending_embed after one backfill tick (0 once the queue is drained).
	EmbedBackfillPending(n int)
	// ChunkBackfillPending reports the number of long memories still without
	// chunk vectors after one chunk-backfill tick (0 once the queue is
	// drained). Only meaningful with MEMINI_CHUNK_EMBED on.
	ChunkBackfillPending(n int)
	// RepairResult records one deferred-repair outcome. stage is the repair
	// state the row was claimed in ("pending" or "enrich"); result is "ok",
	// "moot" (the row no longer needed the work), "retry" (failed, will run
	// again under backoff), "parked" (failed at the attempt ceiling), or a
	// stage-specific detail ("embedded", "coalesced", "superseded").
	RepairResult(stage, result string)
	// RepairDuration observes one deferred repair's end-to-end execution time.
	RepairDuration(stage string, d time.Duration)
	// RepairDepth reports how many memories are currently in one repair state.
	RepairDepth(state string, n int)
	// RepairOldestAge reports the age in seconds of the oldest memory in one
	// repair state — the signal that the backlog is filling faster than it
	// drains.
	RepairOldestAge(state string, seconds float64)
}

type nopMetrics struct{}

func (nopMetrics) ConsolidateResult(string)             {}
func (nopMetrics) ConsolidateQueueDepth(int)            {}
func (nopMetrics) ConsolidateGate(bool)                 {}
func (nopMetrics) RememberResult(string, string)        {}
func (nopMetrics) RecallResult(string, string, string)  {}
func (nopMetrics) ForgetResult(string)                  {}
func (nopMetrics) SupersedeResult(string)               {}
func (nopMetrics) PromoteResult(string, int)            {}
func (nopMetrics) FsckResult(string)                    {}
func (nopMetrics) OpDuration(string, time.Duration)     {}
func (nopMetrics) AnswerResult(string)                  {}
func (nopMetrics) RerankResult(string, string)          {}
func (nopMetrics) RecallDegraded(string)                {}
func (nopMetrics) RecallFloored(string, int)            {}
func (nopMetrics) RememberDegraded(string)              {}
func (nopMetrics) WriteSanitized(string)                {}
func (nopMetrics) ReinforceResult(string)               {}
func (nopMetrics) DedupTombstoned(int)                  {}
func (nopMetrics) CorroborateResult(string)             {}
func (nopMetrics) ContradictResult(string)              {}
func (nopMetrics) TierClassified(string)                {}
func (nopMetrics) InjectedResult(string, string, int)   {}
func (nopMetrics) InjectedTokens(string, int)           {}
func (nopMetrics) EmbedBackfillPending(int)             {}
func (nopMetrics) ChunkBackfillPending(int)             {}
func (nopMetrics) RepairResult(string, string)          {}
func (nopMetrics) RepairDuration(string, time.Duration) {}
func (nopMetrics) RepairDepth(string, int)              {}
func (nopMetrics) RepairOldestAge(string, float64)      {}

// NopMetrics is exported for tests, mirroring store.NopMetrics: it lets a test
// outside this package embed a working sink and override only the one method it
// cares about, rather than restating the whole interface.
func NopMetrics() Metrics { return nopMetrics{} }

// ErrInvalidInput marks errors caused by the caller's request (missing fields,
// unknown tiers) as opposed to backend failures. API layers map it to 400;
// anything else is a server-side error.
var ErrInvalidInput = errors.New("invalid input")

// invalidInputf builds a caller-input validation error wrapping ErrInvalidInput.
func invalidInputf(format string, args ...any) error {
	return fmt.Errorf(format+": %w", append(args, ErrInvalidInput)...)
}

// ErrUnsupported marks an operation the configured storage driver cannot serve
// because it lacks the optional capability the operation needs (e.g. reading
// the activity log from a driver with no event log). API layers map it to 501.
var ErrUnsupported = errors.New("unsupported by this storage backend")

// Service wires storage and embeddings together. It is safe for concurrent use.
type Service struct {
	store    store.Store
	embedder embed.Embedder
	// consolidator is optional; when set, durable writes are deduplicated and
	// contradiction-resolved against existing memories.
	consolidator llm.Consolidator

	consolidateMode     ConsolidateMode
	consolidateMinScore float64
	// consolidateQueue carries background jobs in async mode; nil otherwise.
	consolidateQueue chan consolidateJob

	// answerer is optional; when set, Answer recalls memories and asks it to
	// generate a grounded answer from them.
	answerer llm.Completer

	// reranker, when set, reorders the top k composite-ranked recall candidates
	// (with an LLM or a cross-encoder model) before truncating to the limit.
	// rerankName labels the backend for metrics. Adds one reranker call per
	// Recall, so it is opt-in (see WithReranker). Failures fall back to the
	// composite order unless a configured relevance gate requires fail-closed
	// behavior (see WithRerankEmptyVerdict).
	reranker   rerank.Reranker
	rerankName string
	// rerankTimeout bounds the reranker call; past it, recall falls back to
	// composite order unless a configured relevance gate requires an empty result.
	rerankTimeout time.Duration
	// rerankEmptyVerdict makes an empty rerank result final (the score-gate's
	// "nothing relevant" verdict) instead of falling back to composite order.
	// See WithRerankEmptyVerdict.
	rerankEmptyVerdict bool
	// rerankBreaker skips a reranker that keeps failing; see breaker.
	rerankBreaker breaker
	// rerankPrompt controls whether automatic prompt recalls use the configured
	// reranker. It defaults true so existing prompt recall behavior is unchanged.
	rerankPrompt bool
	// rerankPool is how many composite-ranked candidates reach the reranker
	// before the result is truncated to the caller's limit. 0 reranks only the
	// limit itself, which reorders the result set but cannot rescue a candidate
	// from below it. See WithRerankPool.
	rerankPool int
	// importancePoolReserve reserves up to N rerank-pool slots for candidates
	// whose effective importance clears importancePoolMin, so a high-importance
	// memory the composite score buried below the pool cut still reaches the
	// reranker. Structurally inert without a reranker AND a rerankPool deeper
	// than the caller's limit. 0 disables it. See WithImportancePoolReserve.
	importancePoolReserve int
	// importancePoolMin is the effective-importance threshold a candidate must
	// meet to claim a reserved pool slot. See WithImportancePoolMin.
	importancePoolMin float64
	// recallEmbedTimeout bounds the query embed on the recall path; past it, or on
	// any embed error, recall degrades to keyword-only search instead of failing.
	// 0 keeps the query embed unbounded and an embed error fatal.
	recallEmbedTimeout time.Duration
	// recallEmbedBreaker skips a query embedder that keeps failing, so recalls
	// during an outage degrade at once instead of each waiting out
	// recallEmbedTimeout. Only the recall path uses it; see breaker.
	recallEmbedBreaker breaker
	// recallRewriteTimeout bounds the LLM query-expansion call on query_rewrite
	// recalls; past it, expansion yields just the original query and recall
	// falls through to normal single-query recall. 0 keeps the rewrite call
	// unbounded (rides along the LLM client's own HTTP timeout).
	recallRewriteTimeout time.Duration
	// writeEmbedTimeout bounds the content embed on the remember path; past it, or
	// on any embed error, the write degrades to a vectorless (keyword-searchable
	// only) row marked pending_embed instead of failing. 0 keeps the content embed
	// unbounded and an embed error fatal (fail-fast, the pre-fallback default).
	writeEmbedTimeout time.Duration
	// distillTimeout bounds one write-time distillation (LLM call + fact
	// writes); defaults to distillOnWriteTimeout.
	distillTimeout time.Duration
	// recallMinScore is an absolute relevance floor on the fused score; candidates
	// below it are dropped before composite re-ranking. 0 disables filtering.
	recallMinScore float64
	// recallMinSemanticScore is an absolute floor on the raw vector score
	// (1/(1+L2)): a known vector candidate below it is excluded before fusion and
	// the keyword leg cannot reintroduce that candidate. Vectorless and unknown
	// vector-pool candidates remain keyword-searchable. 0 disables it. The server
	// configuration default is 0.46;
	// a directly constructed Service keeps the zero-value gate disabled. The
	// usable value is embedder-specific.
	recallMinSemanticScore float64
	// recallSemanticReserve reserves up to N recall slots for durable tiers
	// (semantic/procedural) that are relevance-competitive with what they
	// displace, the rest by relevance. 0 disables it.
	recallSemanticReserve int
	// reservePromoteRatio is the relevance bar for a reserved slot: a durable
	// is promoted only when its composite score is at least this fraction of
	// the entry it evicts. Defaults to defaultReservePromoteRatio.
	reservePromoteRatio float64
	// reserveTopAnchor is the absolute leg of the reserve gate: a durable is
	// promoted only when its composite score is also at least this fraction of
	// the window's top hit. Defaults to defaultReserveTopAnchor; 0 disables it.
	reserveTopAnchor float64
	// reserveGate overrides the reserve's relevance bar in bench builds only
	// (reserve_gate_bench.go); production builds always use the ratio gate.
	reserveGate reserveGate
	// episodicMinChars drops an episodic write whose substantive content (role
	// scaffolding stripped) is below this many characters — the "keep going" /
	// "ok" chatter that otherwise dominates episodic memory. 0 disables it.
	episodicMinChars int

	// distillOnWrite distils each fresh episodic capture into durable facts at
	// write time, bounded by distillSem. Needs a distiller.
	distillOnWrite bool
	// distillBatch, when non-nil, batches distill-on-write per (namespace,
	// session_id) instead of one LLM call per capture (WithDistillBatch).
	distillBatch *distillBatcher
	distillSem   chan struct{}
	// extractOnWrite runs each fresh episodic capture through the no-LLM heuristic
	// extractor (internal/extract). Only fires when no distiller is set.
	extractOnWrite bool
	// extractStrict selects extract.TypedStrict for every heuristic extraction.
	extractStrict bool
	// distiller is optional; when set, RunPromoter distills frequently-accessed
	// episodic memories into durable semantic facts.
	distiller        llm.Distiller
	promoteMinAccess int
	// classifyMaxChars bounds a write that picked no tier (runes); above it the
	// content falls back to the working tier. See config.ClassifyMaxChars.
	classifyMaxChars int
	// handoffSameKeyOnly restricts handoff reads to their author. See
	// WithHandoffSameKeyOnly.
	handoffSameKeyOnly bool
	// promoteWholeMaxChars bounds LLM-less whole-content promotion (runes); a
	// longer marker-less source is never promoted. See config.PromoteWholeMaxChars.
	promoteWholeMaxChars int

	// chunkEmbed turns chunked embedding on: the backfill loop builds chunks for
	// long memories, and recall unions their vectors with the document ones.
	// Off leaves every path byte-identical to before the feature existed.
	chunkEmbed bool
	// chunkStore is the store's optional ChunkStore capability, nil when the
	// driver does not implement it.
	chunkStore store.ChunkStore
	// chunkCfg bounds the split. See internal/chunk.
	chunkCfg chunk.Config
	// chunkScoreWeight scales the chunk leg when merging it with the document
	// leg; see mergeVectorLegs for why it exists.
	chunkScoreWeight float64

	metrics Metrics
	// syncReinforce makes recall reinforcement synchronous (deterministic tests).
	syncReinforce bool
	// eventLogOn records reads and writes to the activity log (see events.go).
	eventLogOn bool
	// syncEventLog makes activity-log writes synchronous (deterministic tests).
	syncEventLog bool

	// shortTermCap bounds short-term memories per namespace during fsck (0 = off).
	shortTermCap int
	// turnEchoWindow is the server-wide default temporal exclusion window for
	// freshly-captured episodic turns. It fires by default on every recall; a
	// caller opts out via IncludeFreshTurns. Zero disables it server-wide.
	turnEchoWindow time.Duration
	// queryPrefix is prepended to recall queries before embedding, enabling the
	// asymmetric instruction mode of instruction-tuned embedders. Documents are
	// always embedded bare.
	queryPrefix string
	// scoreFusionAlpha selects the hybrid fusion strategy: >= 0 (the default) uses
	// convex-combination score fusion with this vector-vs-keyword weight; < 0
	// falls back to rank fusion (RRF).
	scoreFusionAlpha float64
	// anchoredRanking selects the anchored ranking mode (see fuseAndRankAnchored);
	// it only applies with score fusion. anchoredMinScore is that mode's
	// fused-score floor, used in place of recallMinScore.
	anchoredRanking  bool
	anchoredMinScore float64
	// budgetPacking makes the recall token budget substitute a shorter form or
	// skip an item that does not fit, instead of stopping there. See
	// packRecallBudget.
	budgetPacking bool
	// poolFactor / poolFloor size the per-leg recall candidate pool as
	// max(k*poolFactor, poolFloor); zero values use the package defaults.
	poolFactor, poolFloor int
	// writeDedupScore is the similarity at/above which a write's nearest
	// same-tier memory triggers writeDedupAction. 0 disables write-time dedup.
	writeDedupScore float64
	// corroborateMinScore (> 0) routes short-term writes that restate a durable
	// fact into confidence growth on that fact. 0 disables.
	corroborateMinScore float64
	// contradictMinScore (> 0) routes fresh durable writes that contradict an
	// existing durable fact into invalidating that fact (valid_to stamp +
	// confidence shrink), when the lexical detector confirms a value/polarity
	// change. 0 disables. See WithContradictionDownrank.
	contradictMinScore float64
	// writeDedupAction is what happens at/above writeDedupScore: hint, coalesce,
	// supersede, or off. See WriteDedupAction.
	writeDedupAction WriteDedupAction
	// splitDedupLLMMerge (opt-in, default off) routes ambiguous split-dedup
	// candidates (≥2 close neighbours) through the LLM consolidator for a
	// merge/supersede verdict before the deterministic action fires.
	splitDedupLLMMerge bool
	// cascade (default on) enables the ancestor/home/link read cascade in
	// resolveDefaultReadSet. False restores pre-cascade isolation — the default
	// read set is primary (+ subtree, when asked) only. See WithCascade /
	// MEMINI_CASCADE.
	cascade bool
	// fingerprintDedup (default on) reinforces an exact restatement instead of
	// storing a duplicate; see WithFingerprintDedup.
	fingerprintDedup bool
	// reinforceSkipMarkers drops session markers from recall reinforcement;
	// see WithReinforceSkipMarkers.
	reinforceSkipMarkers bool
	// redactSecrets (default on) scrubs live credentials from a memory's
	// Content/Summary/Metadata at ingestion, so a database compromise exposes
	// memory content but no usable tokens/keys. See WithSecretRedaction.
	redactSecrets bool
	// quarantineGarbled (default off) downranks writes whose content looks like
	// script-salad — garbled multilingual model output. Flagged, not rejected:
	// importance is zeroed and metadata.quarantined set so the memory sinks in
	// recall but stays inspectable. See WithCorruptionQuarantine.
	quarantineGarbled bool
	// temporalBoost (> 0) enables query-conditioned temporal targeting in the
	// re-ranker; temporalAnchor resolves a query's relative-time reference (the
	// regex extractor by default, or an LLM extractor when configured).
	temporalBoost  float64
	temporalAnchor search.AnchorExtractor
	// now and newID are injectable for deterministic tests.
	now   func() time.Time
	newID func() string

	// repairKick wakes RunRepairWorker the instant a write degrades, so a
	// repair starts in milliseconds rather than on the next poll tick. Capacity
	// 1 and edge-triggered; see kickRepair for why dropping a send is correct.
	repairKick chan struct{}
	// backgroundEmbedTimeout bounds the embed inside a background repair,
	// deliberately independent of writeEmbedTimeout: the write budget exists to
	// bound a caller's latency, and a repair has no caller. 0 selects
	// repairEmbedTimeout. See WithBackgroundEmbedTimeout.
	backgroundEmbedTimeout time.Duration

	// bg tracks detached best-effort goroutines (async recall reinforcement) so
	// WaitBackground can join them before the store is closed.
	bg sync.WaitGroup

	// eventQMu/eventQTail chain asynchronous activity-log appends into a
	// strict FIFO: under the mutex each append captures the previous append's
	// done channel as its predecessor and installs its own as the new tail,
	// so the goroutines execute in submission order no matter how the
	// scheduler interleaves them. RecordInjected's snapshot hydration depends
	// on this ordering — its read must observe the serve rows the preceding
	// recall/briefing submitted milliseconds earlier (see logEventsPrepared).
	eventQMu   sync.Mutex
	eventQTail chan struct{}
}

// WaitBackground blocks until detached background goroutines (async recall
// reinforcement) finish. Call during shutdown, after the workers have been
// stopped and before closing the store.
func (s *Service) WaitBackground() { s.bg.Wait() }

// Store returns the underlying store so the REST layer can call
// maintenance-level operations (reassign, split, move) without a separate
// service facade. Exported sparingly; callers should not mutate internal state.
func (s *Service) Store() store.Store { return s.store }

// Option customizes a Service.
type Option func(*Service)

// WithClock overrides the time source (tests).
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithIDGenerator overrides ID generation (tests).
func WithIDGenerator(gen func() string) Option { return func(s *Service) { s.newID = gen } }

// WithConsolidator enables the opt-in LLM consolidation pipeline.
func WithConsolidator(c llm.Consolidator) Option { return func(s *Service) { s.consolidator = c } }

// WithConsolidateMode selects async (default), sync, or off.
func WithConsolidateMode(m ConsolidateMode) Option {
	return func(s *Service) { s.consolidateMode = m }
}

// WithConsolidateMinScore sets the similarity gate: the LLM is only consulted
// when the nearest candidate scores at least minScore. 0 disables the gate.
func WithConsolidateMinScore(minScore float64) Option {
	return func(s *Service) { s.consolidateMinScore = minScore }
}

// WithDistiller enables episodic→semantic promotion via RunPromoter.
func WithDistiller(d llm.Distiller) Option { return func(s *Service) { s.distiller = d } }

// WithAnswerer enables Answer: recall memories, then generate a grounded answer
// from them with this chat client.
func WithAnswerer(c llm.Completer) Option { return func(s *Service) { s.answerer = c } }

// HasAnswerer reports whether an LLM completer is configured for answering.
// Callers (e.g. the MCP server) use this to decide whether to expose
// answer-dependent surfaces at all, rather than exposing them and erroring on
// every call in a headless deployment.
func (s *Service) HasAnswerer() bool { return s.answerer != nil }

// defaultRerankTimeout bounds a single reranker call; past it, recall falls
// back to composite order unless a configured relevance gate fails closed.
const defaultRerankTimeout = 10 * time.Second

// rerankResponseMargin is held back from a caller's deadline when bounding the
// rerank, so an ungated fallback still has time to reach the caller before its
// own deadline fires.
const rerankResponseMargin = 250 * time.Millisecond

// WithReranker enables reranking of recall candidates: after composite ranking,
// the top k candidates are reordered by the reranker (an LLM or cross-encoder
// model), then truncated to the limit. name labels the backend in metrics. It
// adds one reranker call per Recall, so it is opt-in; a failed rerank falls back
// to the composite order.
func WithReranker(r rerank.Reranker, name string) Option {
	return func(s *Service) {
		s.reranker = r
		s.rerankName = name
	}
}

// WithRerankPool sets how many composite-ranked candidates are handed to the
// reranker before the result is truncated to the caller's limit. n <= 0 (the
// default) reranks exactly the limit, which reorders the result set but can
// never surface a memory the vector and keyword legs ranked below it.
//
// A cross-encoder scores query and document together, so it is a far better
// judge of relevance than the fused retrieval score — but only over candidates
// it is shown. Recall already retrieves RecallPoolSize candidates per leg, so a
// deeper pool costs reranker time, not another search. That cost is linear: one
// model forward pass per candidate.
func WithRerankPool(n int) Option {
	return func(s *Service) {
		if n > 0 {
			s.rerankPool = n
		}
	}
}

// WithImportancePoolReserve reserves up to n slots of the reranker's candidate
// pool for high-importance memories (effective importance >= the
// WithImportancePoolMin threshold) that the composite score left below the pool
// cut. n < 0 is ignored; 0 disables the reserve. The default is 2.
//
// This only ever changes pool MEMBERSHIP — the reranker re-scores every
// candidate it is shown, so pool order is irrelevant to it, and the top-k
// composite prefix every non-rerank path returns is untouched. It is therefore
// structurally inert unless a reranker is configured AND WithRerankPool is
// deeper than the caller's limit: without both there is no membership to change.
func WithImportancePoolReserve(n int) Option {
	return func(s *Service) {
		if n >= 0 {
			s.importancePoolReserve = n
		}
	}
}

// WithImportancePoolMin sets the effective-importance threshold a candidate must
// meet to claim a slot reserved by WithImportancePoolReserve. Values outside
// [0,1] are ignored. The default is 0.75 — high enough that only memories the
// LLM (or the user) marked as genuinely important qualify, so the reserve does
// not fire on the tier-seeded baseline importance every memory carries.
func WithImportancePoolMin(f float64) Option {
	return func(s *Service) {
		if f >= 0 && f <= 1 {
			s.importancePoolMin = f
		}
	}
}

// WithPromptRerank controls reranking for recalls whose Source is "prompt".
// False keeps the same retrieval, filtering, deduplication, namespace, and
// token-budget pipeline but returns composite order without calling the reranker.
// Other recall sources always retain the configured reranking behavior.
func WithPromptRerank(on bool) Option {
	return func(s *Service) { s.rerankPrompt = on }
}

// WithRerankEmptyVerdict makes an EMPTY rerank result final instead of falling
// back to composite order. Set it when the reranker gates candidates on a
// relevance-score threshold (rerank.Config.MinScore): a fully-gated pool means
// "nothing relevant exists", and falling back would undo the gate exactly on
// the queries it exists for. Without a gate, empty output is a backend
// pathology (an LLM answering "none", a /rerank server omitting everything)
// and the fallback stays the right call — so this is opt-in, wired only when
// a gate is configured. Rerank failures (error, timeout) also return empty:
// availability cannot silently disable an operator's relevance requirement.
func WithRerankEmptyVerdict() Option {
	return func(s *Service) {
		s.rerankEmptyVerdict = true
	}
}

// WithRerankTimeout bounds a single reranker call; at the deadline recall
// degrades to composite order unless a configured relevance gate fails closed.
// d <= 0 keeps the default.
func WithRerankTimeout(d time.Duration) Option {
	return func(s *Service) {
		if d > 0 {
			s.rerankTimeout = d
		}
	}
}

// WithRecallEmbedTimeout bounds the query embed on the recall path. Past the
// deadline, or on any embed error, recall degrades to keyword-only search
// rather than failing or stalling on a slow embeddings backend. d <= 0 keeps
// the query embed unbounded and an embed error fatal (the default).
func WithRecallEmbedTimeout(d time.Duration) Option {
	return func(s *Service) {
		if d > 0 {
			s.recallEmbedTimeout = d
		}
	}
}

// WithRecallRewriteTimeout bounds the LLM query-expansion call on
// query_rewrite recalls. Past the deadline, expansion yields just the
// original query and recall falls through to normal single-query recall,
// rather than blocking on the LLM client's much longer HTTP timeout. d <= 0
// keeps the rewrite call unbounded (the default).
func WithRecallRewriteTimeout(d time.Duration) Option {
	return func(s *Service) {
		if d > 0 {
			s.recallRewriteTimeout = d
		}
	}
}

// WithWriteEmbedTimeout bounds the content embed on the remember path. Past the
// deadline, or on any embed error, the write degrades to a vectorless
// (keyword-searchable only) row marked pending_embed rather than failing or
// stalling on a slow embeddings backend. d <= 0 keeps the content embed
// unbounded and an embed error fatal (the default).
func WithWriteEmbedTimeout(d time.Duration) Option {
	return func(s *Service) {
		if d > 0 {
			s.writeEmbedTimeout = d
		}
	}
}

// WithBackgroundEmbedTimeout bounds the embed inside a background repair,
// independently of WithWriteEmbedTimeout.
//
// Keeping the two apart is not cosmetic. The write budget is a latency budget
// for a caller who is waiting; a background repair has no caller. Holding a
// repair to the write budget means a merely-slow embedder — a network stall,
// exactly the degraded scenario repairs exist to recover from — makes every
// repair fail forever while the write path keeps degrading. d <= 0 selects
// repairEmbedTimeout.
func WithBackgroundEmbedTimeout(d time.Duration) Option {
	return func(s *Service) {
		if d > 0 {
			s.backgroundEmbedTimeout = d
		}
	}
}

// WithDistillTimeout bounds one write-time distillation (the LLM call plus
// fact writes). Distillation runs in the background, so a longer deadline
// never blocks the write path; raise it when the chat model runs on a slow
// or shared backend where a distill call can queue behind long-running
// requests. d <= 0 keeps the default.
func WithDistillTimeout(d time.Duration) Option {
	return func(s *Service) {
		if d > 0 {
			s.distillTimeout = d
		}
	}
}

// WithPromoteMinAccess sets the minimum access_count for an episodic memory to
// be eligible for promotion.
func WithPromoteMinAccess(n int) Option { return func(s *Service) { s.promoteMinAccess = n } }

// WithClassifyMaxChars bounds a write that picked no tier, in runes. 0 declines
// every classification, so untier'd writes take the working default.
func WithClassifyMaxChars(n int) Option { return func(s *Service) { s.classifyMaxChars = n } }

// WithPromoteWholeMaxChars bounds LLM-less whole-content promotion, in runes.
// 0 leaves only marker extraction.
func WithPromoteWholeMaxChars(n int) Option {
	return func(s *Service) { s.promoteWholeMaxChars = n }
}

// WithChunkEmbed turns chunked embedding on under cfg. It is a no-op unless the
// store implements store.ChunkStore — a driver without the capability simply
// keeps the previous behaviour rather than erroring, matching how every other
// optional capability degrades.
func WithChunkEmbed(cfg chunk.Config) Option {
	return func(s *Service) {
		cs, ok := s.store.(store.ChunkStore)
		if !ok {
			slog.Warn("chunked embedding requested but the store does not support it; continuing without it")
			return
		}
		s.chunkEmbed = true
		s.chunkStore = cs
		s.chunkCfg = cfg
	}
}

// WithChunkScoreWeight scales chunk scores against document scores when the two
// legs are merged. See mergeVectorLegs.
func WithChunkScoreWeight(w float64) Option {
	return func(s *Service) { s.chunkScoreWeight = w }
}

// WithMetrics installs an observability sink for consolidation events.
func WithMetrics(m Metrics) Option { return func(s *Service) { s.metrics = m } }

// WithSyncReinforce makes recall reinforcement run synchronously (tests).
func WithSyncReinforce() Option { return func(s *Service) { s.syncReinforce = true } }

// WithEventLog records reads and writes to the activity log (see events.go).
// A no-op against a driver that does not implement store.EventLogStore.
func WithEventLog(on bool) Option { return func(s *Service) { s.eventLogOn = on } }

// WithSyncEventLog makes activity-log writes run synchronously (tests).
func WithSyncEventLog() Option { return func(s *Service) { s.syncEventLog = true } }

// WithShortTermCap bounds short-term memories per namespace, enforced by fsck.
func WithShortTermCap(cap int) Option { return func(s *Service) { s.shortTermCap = cap } }

// WithTurnEchoWindow sets the server-wide default temporal exclusion window
// for freshly-captured episodic turns. It fires by default on every recall; a
// caller opts out via IncludeFreshTurns. Zero disables it server-wide.
func WithTurnEchoWindow(d time.Duration) Option { return func(s *Service) { s.turnEchoWindow = d } }

// WithQueryPrefix prepends an instruction to recall queries before embedding
// (e.g. the retrieval instruct expected by Qwen3-Embedding or bge models).
// Documents keep bare embeddings; the keyword leg keeps the raw query.
func WithQueryPrefix(p string) Option { return func(s *Service) { s.queryPrefix = p } }

// WithScoreFusion sets the hybrid fusion weight: the vector leg by alpha and
// the keyword leg by 1-alpha (score fusion). alpha < 0 selects rank fusion
// (RRF). The package default is score fusion at DefaultFusionAlpha.
func WithScoreFusion(alpha float64) Option { return func(s *Service) { s.scoreFusionAlpha = alpha } }

// WithAnchoredRanking turns on the anchored ranking mode: recall fuses all
// namespaces' hits once on an absolute score scale instead of min-max
// normalising each list, and the composite uses that absolute score as
// relevance. minScore is the mode's fused-score floor (0 disables it), used in
// place of WithRecallMinScore's. Ignored with RRF (a negative WithScoreFusion).
func WithAnchoredRanking(minScore float64) Option {
	return func(s *Service) { s.anchoredRanking, s.anchoredMinScore = true, minScore }
}

// WithBudgetPacking makes the recall token budget (RecallInput.MaxTokens) keep
// filling past an item that does not fit: the item ships in a shorter form
// when one fits, else it is skipped and later items are still considered.
// Off, the budget stops at the first item that overflows.
func WithBudgetPacking(on bool) Option { return func(s *Service) { s.budgetPacking = on } }

// WithRecallMinScore sets an absolute relevance floor on the fused score:
// candidates below the threshold are dropped before composite re-ranking and
// before the reranker. 0 (the default) disables filtering. For score fusion
// (alpha >= 0) the fused score is in [0,1]; for RRF it is a small rank-based
// value (~0.016 for the top position). Baked to 0.1 by the server; the
// benchmark harness overrides it via this Option.
func WithRecallMinScore(minScore float64) Option {
	return func(s *Service) { s.recallMinScore = minScore }
}

// WithRecallMinSemanticScore sets an absolute relevance floor on the raw vector
// (semantic) score: a known vector candidate below the floor is excluded, so
// the keyword leg cannot reintroduce that candidate on a shared token. Vectorless
// and unknown vector-pool candidates remain keyword-searchable. 0 (the default)
// disables it. The usable value is embedder-dependent; the server wires its
// configured default via this Option, and the benchmark harness can override it.
func WithRecallMinSemanticScore(minSemanticScore float64) Option {
	return func(s *Service) { s.recallMinSemanticScore = minSemanticScore }
}

// WithRecallSemanticReserve reserves up to n of the recall slots for durable
// tiers (semantic/procedural); a durable takes a slot only when it is
// relevance-competitive with the entry it displaces (reservePromoteRatio).
// 0 (the default) disables it. Baked to 2 by the server; the benchmark
// harness overrides it via this Option.
func WithRecallSemanticReserve(n int) Option {
	return func(s *Service) { s.recallSemanticReserve = n }
}

// WithReservePromoteRatio overrides the evictee-relative leg of the reserve's
// relevance gate: a durable takes a reserved slot only when its composite
// score is at least ratio× the entry it evicts. Tuning/bench knob
// (bench/reserve_sweep_test.go); the production default is
// defaultReservePromoteRatio.
func WithReservePromoteRatio(ratio float64) Option {
	return func(s *Service) { s.reservePromoteRatio = ratio }
}

// WithReserveTopAnchor overrides the absolute leg of the reserve's relevance
// gate: a durable takes a reserved slot only when its composite score is at
// least anchor× the window's top hit. Tuning/bench knob
// (bench/reserve_sweep_test.go); the production default is
// defaultReserveTopAnchor, and 0 disables the leg.
func WithReserveTopAnchor(anchor float64) Option {
	return func(s *Service) { s.reserveTopAnchor = anchor }
}

// WithEpisodicMinChars drops episodic writes whose substantive content is below
// n characters. 0 (the default) disables it. See MEMINI_EPISODIC_MIN_CHARS.
func WithEpisodicMinChars(n int) Option {
	return func(s *Service) { s.episodicMinChars = n }
}

// WithDistillOnWrite distils each fresh episodic capture into durable facts at
// write time. No-op without a distiller.
func WithDistillOnWrite(on bool) Option {
	return func(s *Service) { s.distillOnWrite = on }
}

// WithExtractOnWrite runs each fresh episodic capture through the no-LLM
// heuristic extractor. Only fires when no distiller is configured.
func WithExtractOnWrite(on bool) Option {
	return func(s *Service) { s.extractOnWrite = on }
}

// WithExtractStrict makes the heuristic extractor (write-time and promotion)
// use its strict rules. See extract.TypedStrict.
func WithExtractStrict(on bool) Option {
	return func(s *Service) { s.extractStrict = on }
}

// WithTemporalTargeting enables temporal targeting in the re-ranker: when a
// query names a relative time, candidates dated near the referenced point are
// boosted by up to `boost` on the composite score. ex resolves the reference
// (use search.RegexAnchorExtractor{} for the no-LLM default). boost <= 0 or a
// nil extractor disables it.
func WithTemporalTargeting(boost float64, ex search.AnchorExtractor) Option {
	return func(s *Service) { s.temporalBoost = boost; s.temporalAnchor = ex }
}

// WithRecallPool overrides the per-leg candidate pool sizing
// (max(k*factor, floor)) for hybrid recall. Non-positive values keep the
// defaults. Used by the benchmark harness to sweep pool depth.
func WithRecallPool(factor, floor int) Option {
	return func(s *Service) {
		if factor > 0 {
			s.poolFactor = factor
		}
		if floor > 0 {
			s.poolFloor = floor
		}
	}
}

// WriteDedupAction selects what write-time dedup does when a fresh write scores
// at or above the dedup threshold against its nearest same-tier memory.
type WriteDedupAction string

const (
	// WriteDedupOff disables write-time fuzzy dedup. The exact-restatement
	// fingerprint pass (WithFingerprintDedup) is independent and still runs.
	WriteDedupOff WriteDedupAction = "off"
	// WriteDedupHint stores the write and returns a MergeHint for the caller to
	// merge. Non-destructive; scoped to durable tiers (semantic/procedural).
	WriteDedupHint WriteDedupAction = "hint"
	// WriteDedupCoalesce reinforces the existing memory and drops the write
	// (headless corpus hygiene). Applies to all tiers.
	WriteDedupCoalesce WriteDedupAction = "coalesce"
	// WriteDedupSupersede stores the write and tombstones the old memory.
	WriteDedupSupersede WriteDedupAction = "supersede"
)

// WithWriteDedup configures write-time dedup: when a fresh write's nearest
// same-tier memory scores at or above score, the given action fires (see
// WriteDedupAction). A score of 0 or action "off" disables it. This replaces the
// former three-gate band system — there is no ordering to misconfigure.
func WithWriteDedup(score float64, action WriteDedupAction) Option {
	return func(s *Service) {
		s.writeDedupScore = score
		s.writeDedupAction = action
	}
}

// WithSplitDedupLLMMerge enables the opt-in LLM merge path in the split-dedup
// pipeline: when ≥2 candidates score above writeDedupScore and are within 0.05
// of each other, the LLM consolidator is consulted for a merge/supersede
// verdict before the deterministic action fires. Default off — requires a
// consolidator (WithConsolidator) to have any effect.
func WithSplitDedupLLMMerge(b bool) Option {
	return func(s *Service) { s.splitDedupLLMMerge = b }
}

// WithCorroboration enables corroboration routing: a fresh short-term write
// whose nearest durable neighbour scores at or above minScore reinforces that
// fact and grows its confidence (rate-limited by corroborateCooldown) instead
// of only piling up as chatter. The write is still stored. minScore <= 0
// disables.
func WithCorroboration(minScore float64) Option {
	return func(s *Service) { s.corroborateMinScore = minScore }
}

// WithContradictionDownrank enables contradiction routing: a fresh durable
// write whose nearest durable neighbour scores at or above minScore, and which
// the lexical detector (internal/contradict) confirms is a value/polarity
// change rather than a restatement, invalidates that stale neighbour —
// stamping its valid_to (so it leaves live recall but stays reachable via AsOf)
// and shrinking its confidence, off the request path and rate-limited by
// contradictCooldown. The new write is stored unchanged. minScore <= 0 disables.
func WithContradictionDownrank(minScore float64) Option {
	return func(s *Service) { s.contradictMinScore = minScore }
}

// MergeHint surfaces a near-duplicate the caller may want to merge into.
type MergeHint struct {
	// SimilarID is the id of the near-duplicate memory. Empty when unknown.
	SimilarID string
	// SimilarContent is a preview of the near-duplicate memory's content.
	SimilarContent string
	// Score is the fused similarity (0..1) between the new write and the
	// near-duplicate.
	Score float64
	// Tier is the tier of the near-duplicate.
	Tier memory.Tier
}

// WithFingerprintDedup toggles exact-restatement dedup: when on (the default), a
// fresh write whose normalized content exactly matches a live same-tier memory
// reinforces that memory instead of storing a duplicate, without embedding it.
// It is independent of WithWriteDedup (the fuzzy vector gate) and the LLM
// consolidation pipeline.
func WithFingerprintDedup(on bool) Option {
	return func(s *Service) { s.fingerprintDedup = on }
}

// WithCascade toggles the ancestor/home/link read cascade (default on). When
// off, the default read set is the request namespace (and its subtree, when
// asked) only — pre-cascade isolation — and a Scope of "full"/"everywhere" no
// longer adds the ancestor, home, or link legs. An explicit per-call
// Namespaces list is unaffected (it already replaces the cascade outright).
// See MEMINI_CASCADE.
func WithCascade(on bool) Option {
	return func(s *Service) { s.cascade = on }
}

// WithReinforceSkipMarkers drops session-end / stop marker memories from recall
// reinforcement. The pre-tool-use hook searches once per edited file, so markers
// would otherwise inflate their access_count and TTL out of proportion. They
// stay searchable; only the reinforce write is skipped.
func WithReinforceSkipMarkers(on bool) Option {
	return func(s *Service) { s.reinforceSkipMarkers = on }
}

// WithSecretRedaction toggles server-side scrubbing of live credentials from a
// memory's Content/Summary/Metadata at ingestion (on by default). It bounds a
// database compromise to information disclosure — leaked memory holds no usable
// tokens, keys, or passwords. Disable only if redaction mangles legitimate
// content; storing raw secrets re-opens the lateral-movement risk.
func WithSecretRedaction(on bool) Option {
	return func(s *Service) { s.redactSecrets = on }
}

// WithCorruptionQuarantine toggles downranking of writes whose content looks
// like script-salad — garbled multilingual output from an upstream model or
// harness glitch (off by default). When on, a flagged write is still stored but
// has its importance zeroed and metadata.quarantined set, so it sinks in recall
// instead of surfacing verbatim. It is a heuristic and can misjudge rare
// legitimate mixed-script text, so it only downranks (never rejects); leave it
// off unless garbled digests are a problem for a deployment.
func WithCorruptionQuarantine(on bool) Option {
	return func(s *Service) { s.quarantineGarbled = on }
}

// New builds a Service from a store and embedder.
func New(st store.Store, e embed.Embedder, opts ...Option) *Service {
	s := &Service{
		store:                 st,
		embedder:              e,
		consolidateMode:       ConsolidateAsync,
		consolidateMinScore:   0.3,
		promoteMinAccess:      3,
		classifyMaxChars:      extract.ClassifyMaxChars,
		promoteWholeMaxChars:  DefaultPromoteWholeMaxChars,
		chunkCfg:              chunk.DefaultConfig(),
		chunkScoreWeight:      1,
		rerankTimeout:         defaultRerankTimeout,
		rerankPrompt:          true,
		distillTimeout:        distillOnWriteTimeout,
		scoreFusionAlpha:      search.DefaultFusionAlpha, // convex score fusion by default; negative selects RRF
		reservePromoteRatio:   defaultReservePromoteRatio,
		reserveTopAnchor:      defaultReserveTopAnchor,
		importancePoolReserve: defaultImportancePoolReserve,
		importancePoolMin:     defaultImportancePoolMin,
		poolFactor:            recallPoolFactor,
		poolFloor:             recallPoolFloor,
		cascade:               true,
		fingerprintDedup:      true,
		reinforceSkipMarkers:  true,
		redactSecrets:         true,
		metrics:               nopMetrics{},
		now:                   func() time.Time { return time.Now().UTC() },
		newID:                 func() string { return uuid.NewString() },
	}
	for _, o := range opts {
		o(s)
	}
	if s.metrics == nil {
		s.metrics = nopMetrics{}
	}
	// The async queue exists only when consolidation can actually run.
	if s.consolidator != nil && s.consolidateMode == ConsolidateAsync {
		s.consolidateQueue = make(chan consolidateJob, defaultConsolidateQueueCap)
	}
	// Bounds concurrent write-time enrichment (LLM distillation or the no-LLM
	// heuristic extraction; the two are mutually exclusive at runtime).
	if s.distillOnWrite || s.extractOnWrite {
		s.distillSem = make(chan struct{}, distillSemCap)
	}
	// Only when the store can actually hold repair state; without it the write
	// path has nothing to kick and RunRepairWorker no-ops.
	if _, ok := s.repairStore(); ok {
		s.repairKick = make(chan struct{}, 1)
	}
	return s
}

// idPrefixMinLen is the minimum number of leading hex chars for an id prefix
// Get will resolve. Shorter (or non-hex) misses keep their plain not-found
// error: below 8 chars collisions get likely and the intent ambiguous, so the
// caller is told the id doesn't exist rather than guessed at.
const idPrefixMinLen = 8

// idPrefixEligible reports whether id is shaped like a resolvable memory-id
// prefix: at least idPrefixMinLen leading hex chars, then only hex chars and
// hyphens (the UUID alphabet). Custom ids with other characters (e.g.
// imported "openclaw:main:<uuid>") are never prefix-resolved — they can only
// be addressed verbatim.
func idPrefixEligible(id string) bool {
	if len(id) < idPrefixMinLen {
		return false
	}
	for i, r := range id {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		case r == '-' && i >= idPrefixMinLen:
			// Hyphens only past the leading hex run, per the UUID shape.
		default:
			return false
		}
	}
	return true
}

// AmbiguousIDError is returned by Get when an id prefix matches more than one
// memory in the namespace. It lists the colliding full ids so the caller can
// retry with a longer prefix (or the full id), and matches store.ErrConflict
// under errors.Is so the REST layer maps it to 409.
type AmbiguousIDError struct {
	Prefix string
	IDs    []string
}

func (e *AmbiguousIDError) Error() string {
	return fmt.Sprintf("ambiguous memory id prefix %q: matches %s; retry with a longer prefix or the full id",
		e.Prefix, strings.Join(e.IDs, ", "))
}

// Is makes the conflict classifiable without a dedicated sentinel:
// errors.Is(err, store.ErrConflict) holds, which statusFor in the REST layer
// already maps to http.StatusConflict.
func (e *AmbiguousIDError) Is(target error) bool { return target == store.ErrConflict }

// Get returns a single memory by ID. The id may also be a unique prefix of at
// least idPrefixMinLen hex chars (exact match always wins; see
// getByIDPrefix): recall surfaces render short ids, so the model can address
// a memory without echoing the full UUID.
//
// A get is logged to the activity feed but deliberately does not reinforce:
// reinforcement is a relevance signal (it slides TTLs and gates promotion), and
// addressing a memory by ID — which is what the UI drawer does — says nothing
// about whether it answered a question.
func (s *Service) Get(ctx context.Context, namespace, id string) (*memory.Memory, error) {
	m, err := s.store.Get(ctx, namespace, id)
	if errors.Is(err, store.ErrNotFound) {
		m, err = s.getByIDPrefix(ctx, namespace, id, err)
	}
	if err != nil {
		return nil, err
	}
	if !s.handoffVisible(ctx, m) {
		return nil, store.ErrNotFound
	}
	s.logMemoryEvent(ctx, store.EventGet, namespace, m, nil)
	return m, nil
}

// getVerbatim is Get without prefix resolution — the read half of mutations
// (Update composes it with Remember), which must only ever address a memory
// by its exact full id so a short handle can never write to a memory the
// caller didn't name.
func (s *Service) getVerbatim(ctx context.Context, namespace, id string) (*memory.Memory, error) {
	m, err := s.store.Get(ctx, namespace, id)
	if err != nil {
		return nil, err
	}
	if !s.handoffVisible(ctx, m) {
		return nil, store.ErrNotFound
	}
	s.logMemoryEvent(ctx, store.EventGet, namespace, m, nil)
	return m, nil
}

// getByIDPrefix resolves id as a memory-id prefix after an exact miss:
// exactly one match in the namespace returns that memory, zero returns the
// original not-found error, and two or more return an *AmbiguousIDError
// listing the collisions. The store scan is bounded at 2 rows — enough to
// tell unique from ambiguous. Only Get resolves prefixes; mutations
// (update/forget/supersede) stay verbatim-full-id-only so a short handle can
// never write to a memory the caller didn't name exactly.
func (s *Service) getByIDPrefix(ctx context.Context, namespace, id string, notFound error) (*memory.Memory, error) {
	if !idPrefixEligible(id) {
		return nil, notFound
	}
	ids, err := s.store.IDsByPrefix(ctx, namespace, id, 2)
	if err != nil {
		return nil, err
	}
	switch len(ids) {
	case 0:
		return nil, notFound
	case 1:
		return s.store.Get(ctx, namespace, ids[0])
	default:
		return nil, &AmbiguousIDError{Prefix: id, IDs: ids}
	}
}

// History returns the full supersession lineage of a memory: the memory itself,
// every memory it superseded (walking PredecessorIDs backwards) and every one
// that superseded it (following SupersededBy forwards), including tombstoned
// rows, ordered oldest-first by CreatedAt. Returns ErrNotFound when id is
// absent. Walks breadth-first so a merge (several memories superseded by one)
// is followed in every direction without revisiting a node.
func (s *Service) History(ctx context.Context, namespace, id string) ([]*memory.Memory, error) {
	root, err := s.store.Get(ctx, namespace, id)
	if err != nil {
		return nil, err
	}
	if !s.handoffVisible(ctx, root) {
		return nil, store.ErrNotFound
	}
	seen := map[string]*memory.Memory{root.ID: root}
	queue := []*memory.Memory{root}
	visit := func(mid string) error {
		if mid == "" {
			return nil
		}
		if _, ok := seen[mid]; ok {
			return nil
		}
		m, err := s.store.Get(ctx, namespace, mid)
		if errors.Is(err, store.ErrNotFound) {
			return nil // a dangling link is not fatal to the rest of the chain
		}
		if err != nil {
			return err
		}
		seen[m.ID] = m
		queue = append(queue, m)
		return nil
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.SupersededBy != nil {
			if err := visit(*cur.SupersededBy); err != nil {
				return nil, err
			}
		}
		preds, err := s.store.PredecessorIDs(ctx, namespace, cur.ID)
		if err != nil {
			return nil, err
		}
		for _, pid := range preds {
			if err := visit(pid); err != nil {
				return nil, err
			}
		}
	}
	out := make([]*memory.Memory, 0, len(seen))
	for _, m := range seen {
		if s.handoffVisible(ctx, m) {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

// Fsck runs a consistency sweep: purge expired, enforce the short-term cap, and
// audit live memories for duplicate clusters.
func (s *Service) Fsck(ctx context.Context) (maintenance.Report, error) {
	start := time.Now()
	defer func() { s.metrics.OpDuration("fsck", time.Since(start)) }()
	rep, err := maintenance.Fsck(ctx, s.store, s.shortTermCap, s.now())
	if err != nil {
		s.metrics.FsckResult("error")
		return rep, err
	}
	s.metrics.FsckResult("ok")
	return rep, nil
}

// detach runs fn on a context that keeps ctx's values (actor, trace, logger)
// but not its cancellation, bounded by d, tracked by s.bg so WaitBackground
// joins it before the store closes.
//
// This is the house idiom for best-effort work that must outlive a request,
// hand-written at seven sites before it was extracted. Note that
// context.WithoutCancel drops the parent's deadline along with its cancel, so
// re-imposing a bound is not optional — without d, a detached job inherits no
// deadline at all.
func (s *Service) detach(ctx context.Context, d time.Duration, fn func(context.Context)) {
	bg := context.WithoutCancel(ctx)
	s.bg.Go(func() {
		c, cancel := context.WithTimeout(bg, d)
		defer cancel()
		fn(c)
	})
}

// embedBounded embeds text under the write-embed budget when one is set.
//
// It exists because the consolidation and dedup-merge paths called
// embed.EmbedOne directly and unbounded, so a hung embedder there rode the
// LLM client's much longer HTTP timeout and blocked the request until the
// 60s middleware fired — even though the very same package bounds the write
// path's embed a hundred lines away. A budget of 0 keeps the call unbounded,
// matching the write path's fail-fast default.
func (s *Service) embedBounded(ctx context.Context, text string) ([]float32, error) {
	if s.writeEmbedTimeout <= 0 {
		return embed.EmbedOne(ctx, s.embedder, text)
	}
	ectx, cancel := context.WithTimeout(embed.WithFallback(ctx), s.writeEmbedTimeout)
	defer cancel()
	return embed.EmbedOne(ectx, s.embedder, text)
}
