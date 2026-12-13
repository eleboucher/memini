package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/eleboucher/memini/internal/chunk"
	"github.com/eleboucher/memini/internal/contradict"
	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/extract"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/redact"
	"github.com/eleboucher/memini/internal/rerank"
	"github.com/eleboucher/memini/internal/sanitize"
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
	// Author names the NAMED API key that authenticated this write (set by
	// the REST/MCP handlers from the request principal — see
	// internal/api/rest's principalFromContext / internal/apiauth.Principal).
	// "" for the admin key or an unauthenticated/auth-disabled request, which
	// stamp no author at all. stampAuthor writes this into
	// metadata["author"], but only when the caller hasn't already set one —
	// see its doc.
	Author string
	// handoffAuthor, set by Update when it leaves a handoff's content alone,
	// is the author to keep instead of the request's actor. See stampHandoff.
	handoffAuthor *actor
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
	if err := validateHandoffSlot(in); err != nil {
		return in, tier, err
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
		vec, err := embed.EmbedOne(ctx, s.embedder, in.Content)
		if err != nil {
			return nil, fmt.Errorf("remember: embed: %w", err)
		}
		delete(in.Metadata, memory.PendingEmbedKey)
		return vec, nil
	}
	ectx, cancel := context.WithTimeout(embed.WithFallback(ctx), s.writeEmbedTimeout)
	defer cancel()
	vec, err := embed.EmbedOne(ectx, s.embedder, in.Content)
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
	in, tier, err := validateRememberInput(in, s.classifyMaxChars)
	if err != nil {
		s.metrics.RememberResult("error", string(tier))
		return nil, err
	}
	reportEffectiveTier(in.EffectiveTier, tier)
	in = s.stampClassifiedTier(in, tier)
	in = stampAuthor(in)
	in = stampHandoff(ctx, in)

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
	var existing *memory.Memory
	if in.ID != "" {
		ex, gerr := s.store.Get(ctx, in.Namespace, in.ID)
		switch {
		case gerr == nil:
			existing = ex
		case errors.Is(gerr, store.ErrNotFound):
		default:
			s.metrics.RememberResult("error", string(tier))
			return nil, fmt.Errorf("remember: load existing: %w", gerr)
		}
	}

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
	}
	// An update by ID preserves the original creation time, so a tag- or
	// metadata-only edit doesn't make an old memory appear freshly created and
	// win every "prefer the most recent" recency conflict in recall/answer.
	if existing != nil {
		m.CreatedAt = existing.CreatedAt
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
			s.metrics.RememberResult("ok", string(tier))
			return result, nil
		}
	}

	// The write is decided; a client hanging up now must not undo it. Every
	// driver's Upsert is a transaction, and both database/sql and pgx roll an
	// in-flight transaction back on context cancellation — so without this, a
	// disconnect landing between here and the commit loses an accepted memory
	// and reports a 500 for it. Everything after this point is already
	// detached or best-effort, so this is the last place that could happen.
	wctx, wcancel := store.DurableCtx(ctx)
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
		if dec.Target != "" {
			return nil, dec.Target
		}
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
		if err != nil {
			return nil, ""
		}
		vec, err := s.embedBounded(ctx, content)
		if err != nil {
			return nil, ""
		}
		prior := target.Content
		target.Content = content
		target.Embedding = vec
		if dec.Summary != "" {
			target.Summary = dec.Summary
		}
		if err := s.store.Upsert(ctx, target); err != nil {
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

// stampAuthor records who wrote a memory when a NAMED API key authenticated
// the request, mirroring stampClassifiedTier's "mutate in.Metadata in place"
// convention. A no-op when in.Author is "" (the admin key or an
// unauthenticated/auth-disabled request — see RememberInput.Author's doc) OR
// when the caller already set metadata["author"] explicitly: an
// importer/migration replaying an original author knows better than the auth
// layer's guess, so its value always wins over the request principal's.
func stampAuthor(in RememberInput) RememberInput {
	if in.Author == "" {
		return in
	}
	if _, ok := in.Metadata["author"]; ok {
		return in
	}
	if in.Metadata == nil {
		in.Metadata = map[string]any{}
	}
	in.Metadata["author"] = in.Author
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
	usage := 1 + math.Log1p(float64(m.AccessCount))
	target := math.Min(m.EffectiveConfidence(now), 0.9*memory.ConfidenceSeedFresh/usage)
	if err := s.store.MarkContradicted(ctx, m.Namespace, m.ID, newID, target, now); err != nil &&
		!errors.Is(err, store.ErrNotFound) {
		slog.WarnContext(ctx, "contradict: mark failed",
			"namespace", m.Namespace, "id", m.ID, "contradicted_by", newID, "err", err)
		return
	}
	slog.InfoContext(ctx, "contradict: invalidated stale fact",
		"namespace", m.Namespace, "id", m.ID, "contradicted_by", newID)
}

// buildFactsOnWrite routes a fresh short-term capture to write-time fact
// building: LLM distillation (batched per session when configured and the
// capture carries a session_id, else per-capture) or the heuristic extractor
// when no LLM is set.
func (s *Service) buildFactsOnWrite(ctx context.Context, m *memory.Memory, tier memory.Tier, isCreate bool) {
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
				Namespace: m.Namespace,
				Content:   r.Content,
				Tier:      r.Kind.Tier(),
				Level:     memory.LevelExplicit,
				Tags:      []string{string(r.Kind)},
				Metadata:  meta,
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

// Forget deletes a memory by ID.
func (s *Service) Forget(ctx context.Context, namespace, id string) error {
	start := time.Now()
	defer func() { s.metrics.OpDuration("forget", time.Since(start)) }()
	// Snapshot before deleting: after the row is gone there is nothing left to
	// describe it, and an activity feed that can only say "some memory was
	// forgotten" is not worth much. Best-effort — a failed read here must not
	// block the delete.
	var doomed *memory.Memory
	if _, ok := s.eventLog(); ok {
		doomed, _ = s.store.Get(ctx, namespace, id)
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
	if _, ok := s.eventLog(); ok {
		replaced, _ = s.store.Get(ctx, namespace, id)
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
	deleted, err := maintenance.ForgetByTag(ctx, s.store, namespace, tag)
	if err != nil {
		s.metrics.ForgetResult("error")
		return deleted, err
	}
	s.metrics.ForgetResult("ok")
	return deleted, nil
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
