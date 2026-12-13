package bench

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eleboucher/memini/internal/api/render"
	"github.com/eleboucher/memini/internal/chunk"
	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/extract"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

const benchNamespace = "bench"

// ingestWindow bounds items per Embed call; embed.Batched further splits each
// call into endpoint-safe HTTP sub-batches.
const ingestWindow = 200

func nsOf(group string) string {
	if group == "" {
		return benchNamespace
	}
	return group
}

// NamespaceOf exposes nsOf to the external bench_test package (the synthesis
// spike needs the store namespace a question group maps to).
func NamespaceOf(group string) string { return nsOf(group) }

// docPrefix is prepended to document text before embedding (not stored), for
// asymmetric embedders that need a document-side instruction (e.g. nomic's
// "search_document: "). Empty by default; query-instruction-only models like
// qwen3-embedding leave it unset and use MEMINI_EMBED_QUERY_PREFIX instead.
func docPrefix() string { return os.Getenv("MEMINI_EMBED_DOC_PREFIX") }

// IngestMode selects how the corpus enters the store.
type IngestMode string

const (
	// IngestUpsert writes items directly via store.Upsert (the historical
	// default): pure retrieval measurement, write-path features inert.
	IngestUpsert IngestMode = "upsert"
	// IngestWrite routes items through service.Remember, exercising the shipped
	// write path: tier classification, gates, fingerprint/write dedup,
	// corroboration, and contradiction invalidation all participate.
	IngestWrite IngestMode = "write"
)

// RecallHit is one retrieved memory. IDs usually holds a single dataset item
// ID; write-mode ingest can merge several items into one stored memory
// (fingerprint/write dedup), in which case the hit carries every item ID that
// landed on it. Rows the write path derived itself (extract-on-write) map to
// no item and keep their memory ID, which never matches gold — write-mode
// recall is conservative by construction.
//
// BudgetTokens is the hit's cost against a server-enforced token budget for a
// concise response, the projection the plugin asks for.
type RecallHit struct {
	IDs          []string
	Content      string
	BudgetTokens int
}

// System is a memory system under test.
type System interface {
	Name() string
	Ingest(ctx context.Context, items []Item) error
	Recall(ctx context.Context, group, query string, k int) ([]RecallHit, error)
}

// SystemOpts configures MeminiSystemsOpts. The zero value reproduces
// MeminiSystems' historical defaults (fixed benchClock, undated ingest).
type SystemOpts struct {
	Concurrency int
	QueryPrefix string
	FusionAlpha float64 // >= 0: convex score fusion weight; < 0: RRF, in bench builds only
	PoolFactor  int
	PoolFloor   int
	// Anchored runs recall in the anchored ranking mode (MEMINI_RANKING_MODE=
	// anchored) with no fused-score floor. The SQLite stopword filter that
	// rides the same mode in production is a store option, so the caller opens
	// the store with it. SemanticFloor is the raw vector-score floor
	// (MEMINI_RECALL_MIN_SEMANTIC_SCORE), which the anchored mode also uses as
	// the zero of its scale; 0 leaves the gate off, the harness's long-standing
	// behaviour.
	Anchored      bool
	SemanticFloor float64
	Mode          IngestMode
	Distiller     llm.Distiller
	// Dated honors Item.Time instead of the fixed benchClock: upsert rows are
	// stamped and dated at Item.Time; write-mode ingest advances a per-item clock
	// (with ValidFrom, never-TTL, and session_id metadata), so contradiction and
	// temporal recall see the real chronology. RecallNow is the clock recall runs
	// under once ingest completes (zero = benchClock). Ignored when Dated is false.
	Dated     bool
	RecallNow time.Time
	// Chunk turns chunked embedding on (MEMINI_CHUNK_EMBED), so a run measures
	// the union of the document and chunk vector legs rather than the document
	// leg alone. ChunkScoreWeight scales the chunk leg (MEMINI_CHUNK_SCORE_WEIGHT,
	// 0 means 1): max-pooling has a length bias, and this is the knob for it, so
	// it is the one thing a benchmark is actually needed to settle.
	Chunk            bool
	ChunkCfg         chunk.Config
	ChunkScoreWeight float64
	// ChunkHeaders prefixes each chunk's embedding text with the memory's
	// summary or first line and its tags (MEMINI_CHUNK_CONTEXT_HEADERS).
	ChunkHeaders bool
	// FactKeys builds each memory's vector from its content plus the facts the
	// heuristic extractor finds in it (MEMINI_EMBED_FACT_KEYS), in both ingest
	// modes.
	FactKeys bool
	// ExtractStrict selects the strict heuristic extractor for write-time
	// extraction (MEMINI_EXTRACT_STRICT); only -ingest=write extracts.
	ExtractStrict bool
	// MMRLambda > 0 re-orders recall's final window by maximal marginal
	// relevance (MEMINI_RECALL_MMR_LAMBDA).
	MMRLambda float64
	// QueryRewrite enables LLM query expansion on the hybrid system's Recall
	// path — the A/B lever for measuring read-path LLM value. Needs Answerer.
	QueryRewrite bool
	// Answerer, when non-nil, enables LLM-backed recall features (query
	// expansion). Must implement llm.Completer.
	Answerer llm.Completer
	// Deterministic makes write-mode runs over one dataset repeatable: two runs
	// store the same rows (ID, content, tier) and return the same results. The
	// service draws every ID, including those made by background work, from a
	// sequential generator ("bench-%08d", one counter per system set);
	// write-mode ingest settles background work and queued consolidation after
	// every item; Concurrency is forced to 1 so upserts land in dataset order;
	// and the vector and keyword systems judge expiry at the recall clock
	// rather than the wall clock. Ranking itself is untouched: repeatability
	// comes from fixed insertion order. The zero value keeps the historical
	// behaviour, with random IDs.
	Deterministic bool
}

// meminiBackend holds the store/embedder shared across retrieval strategies;
// ingestion runs once and is reused.
type meminiBackend struct {
	store       store.Store
	embedder    embed.Embedder
	svc         *service.Service
	queryPrefix string
	concurrency int
	mode        IngestMode
	distiller   llm.Distiller
	// dated honors Item.Time; clock is the advancing/adjustable time source the
	// service reads when dated (nil-load never happens: set before svc is built),
	// and recallNow is the clock recall runs under after ingest.
	dated     bool
	clock     atomic.Pointer[time.Time]
	recallNow time.Time
	// queryRewrite enables LLM query expansion on the hybrid Recall path.
	queryRewrite bool
	chunk        bool
	factKeys     bool
	// deterministic mirrors SystemOpts.Deterministic; idSeq backs its ID
	// generator, one counter per backend so runs in one process match.
	deterministic bool
	idSeq         atomic.Uint64
	// alias maps stored memory ID -> the dataset item IDs that landed on it
	// (write mode only; built once during ingest, read-only afterwards).
	alias  map[string][]string
	once   sync.Once
	ingErr error
}

// effectiveNow is the time recall (and derived-row listing) runs under: the
// configured RecallNow when dated, otherwise the fixed benchClock.
func (b *meminiBackend) effectiveNow() time.Time {
	if b.dated && !b.recallNow.IsZero() {
		return b.recallNow
	}
	return benchClock()
}

// benchClock pins recall's time source to the ingest timestamp so a benchmark
// measures pure retrieval ranking: with all memories sharing one LastAccessedAt
// the recency factor is uniform and the composite re-ranker reduces to the RRF
// order. Combined with synchronous reinforcement, runs are deterministic and
// free of background writes racing the next query.
var benchClock = func() time.Time { return time.Unix(1_700_000_000, 0).UTC() }

func newMeminiBackend(st store.Store, e embed.Embedder, o SystemOpts) *meminiBackend {
	if o.Concurrency < 1 {
		o.Concurrency = 1
	}
	if o.Deterministic {
		o.Concurrency = 1
	}
	if o.Mode == "" {
		o.Mode = IngestUpsert
	}
	b := &meminiBackend{
		store: st, embedder: e, queryPrefix: o.QueryPrefix, concurrency: o.Concurrency,
		mode: o.Mode, distiller: o.Distiller, dated: o.Dated, recallNow: o.RecallNow,
		queryRewrite: o.QueryRewrite, chunk: o.Chunk, factKeys: o.FactKeys,
		deterministic: o.Deterministic,
	}
	// When dated, the service reads a mutable clock: ingest advances it per item,
	// then parks it at effectiveNow for the recall phase. Undated runs keep the
	// fixed benchClock so historical LongMemEval/LoCoMo numbers are unchanged.
	clockFn := benchClock
	if o.Dated {
		start := benchClock()
		b.clock.Store(&start)
		clockFn = func() time.Time { return *b.clock.Load() }
	}
	opts := []service.Option{
		service.WithClock(clockFn), service.WithSyncReinforce(),
		service.WithQueryPrefix(o.QueryPrefix), service.WithScoreFusion(o.FusionAlpha),
		service.WithRecallPool(o.PoolFactor, o.PoolFloor),
	}
	if o.Anchored {
		opts = append(opts, service.WithAnchoredRanking(0))
	}
	if o.FactKeys {
		opts = append(opts, service.WithFactKeys(true))
	}
	if o.MMRLambda > 0 {
		opts = append(opts, service.WithMMR(o.MMRLambda))
	}
	if o.SemanticFloor > 0 {
		opts = append(opts, service.WithRecallMinSemanticScore(o.SemanticFloor))
	}
	if o.Answerer != nil {
		opts = append(opts, service.WithAnswerer(o.Answerer))
	}
	if o.Deterministic {
		opts = append(opts, service.WithIDGenerator(func() string {
			return fmt.Sprintf("bench-%08d", b.idSeq.Add(1))
		}))
	}
	if o.Chunk {
		cfg := o.ChunkCfg
		if cfg.Size <= 0 {
			cfg = chunk.DefaultConfig()
		}
		w := o.ChunkScoreWeight
		if w <= 0 {
			w = 1
		}
		opts = append(opts, service.WithChunkEmbed(cfg), service.WithChunkScoreWeight(w),
			service.WithChunkHeaders(o.ChunkHeaders))
	}
	if o.Mode == IngestWrite {
		// Mirror the shipped server's write-path wiring (cmd/memini/root.go):
		// write-dedup hint band, corroboration, contradiction invalidation, the
		// episodic low-signal gate, and heuristic extract-on-write. Recall-side
		// settings stay identical to upsert mode so the two modes differ only in
		// how the corpus was written.
		opts = append(opts,
			service.WithWriteDedup(0.625, service.WriteDedupHint),
			service.WithCorroboration(0.70),
			service.WithContradictionDownrank(0.625),
			service.WithEpisodicMinChars(120),
			service.WithExtractOnWrite(true),
			service.WithExtractStrict(o.ExtractStrict),
		)
		// Distill-on-write mirrors the shipped server's LLM wiring: with a
		// distiller set it supersedes the heuristic extractor (production
		// behavior).
		if o.Distiller != nil {
			opts = append(opts,
				service.WithDistiller(o.Distiller),
				service.WithDistillOnWrite(true),
			)
		}
	}
	b.svc = service.New(st, e, opts...)
	return b
}

// drainChunks builds every pending chunk before the recall phase. The server
// does this on a ticker; a benchmark has no ticker and must not measure a
// half-built index, so it runs the loop to completion here. A no-op when
// chunking is off, and on a corpus of short memories (every bench dataset today
// tops out around 370 runes, well under the chunk floor) it finds nothing to do
// — which is itself the "short memories are untouched" claim, checked against
// real data rather than asserted.
func (b *meminiBackend) drainChunks(ctx context.Context) {
	if !b.chunk {
		return
	}
	total := 0
	for {
		n, err := b.svc.BackfillChunks(ctx)
		if err != nil {
			b.ingErr = fmt.Errorf("chunk backfill: %w", err)
			return
		}
		if n == 0 {
			break
		}
		total += n
	}
	// BackfillChunks reports a deferred tick (embedder down) and a drained
	// queue identically — (0, nil) — because the server's ticker retries
	// either way. A one-shot drain cannot, so verify emptiness rather than
	// trust the loop: measuring the chunk-union system against a half-built
	// index would report the feature as worthless with a green run.
	if left, err := b.svc.ChunkBacklog(ctx); err != nil {
		b.ingErr = fmt.Errorf("chunk backlog: %w", err)
	} else if left > 0 {
		b.ingErr = fmt.Errorf("chunk backfill stalled with %d memories still unchunked (embedder down?)", left)
	}
	fmt.Fprintf(os.Stderr, "bench: chunked %d memories\n", total)
}

// ingest loads the corpus once: direct upserts (upsert mode) or the production
// write path (write mode).

func (b *meminiBackend) ingest(ctx context.Context, items []Item) error {
	b.once.Do(func() {
		if b.mode == IngestWrite {
			b.ingestWrite(ctx, items)
		} else {
			b.ingestUpsert(ctx, items)
		}
		b.drainChunks(ctx)
	})
	return b.ingErr
}

// ingestUpsert embeds item windows concurrently and upserts under a single
// lock (sqlite is single-writer).
func (b *meminiBackend) ingestUpsert(ctx context.Context, items []Item) {
	now := time.Unix(1_700_000_000, 0).UTC()
	var (
		wg       sync.WaitGroup
		upsertMu sync.Mutex
		errMu    sync.Mutex
	)
	sem := make(chan struct{}, b.concurrency)
	setErr := func(err error) {
		errMu.Lock()
		if b.ingErr == nil {
			b.ingErr = err
		}
		errMu.Unlock()
	}

	for start := 0; start < len(items); start += ingestWindow {
		end := min(start+ingestWindow, len(items))
		wg.Add(1)
		sem <- struct{}{}
		go func(window []Item) {
			defer wg.Done()
			defer func() { <-sem }()

			dp := docPrefix()
			texts := make([]string, len(window))
			for i, it := range window {
				texts[i] = dp + it.Content
				if b.factKeys {
					texts[i] = dp + extract.IndexText(it.Content, false)
				}
			}
			vecs, err := b.embedder.Embed(ctx, texts)
			if err != nil {
				setErr(err)
				return
			}
			upsertMu.Lock()
			defer upsertMu.Unlock()
			for i, it := range window {
				ts := now
				var validFrom *time.Time
				if b.dated && !it.Time.IsZero() {
					ts = it.Time
					vf := it.Time
					validFrom = &vf
				}
				if err := b.store.Upsert(ctx, &memory.Memory{
					ID: it.ID, Namespace: nsOf(it.Group), Tier: memory.TierSemantic,
					Content: it.Content, CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts,
					ValidFrom: validFrom, Embedding: vecs[i],
				}); err != nil {
					setErr(err)
					return
				}
			}
		}(items[start:end])
	}
	wg.Wait()
	// Park the recall clock at effectiveNow so temporal targeting aims from the
	// query's reference time, not the ingest start.
	if b.dated {
		rn := b.effectiveNow()
		b.clock.Store(&rn)
	}
}

// ingestWrite feeds items through service.Remember sequentially in dataset
// order (write-path interactions like corroborate/contradict are
// order-sensitive; sequential ingest keeps runs deterministic). Remember
// generates its own IDs, so the alias map records which item(s) each stored
// memory answers for.
func (b *meminiBackend) ingestWrite(ctx context.Context, items []Item) {
	if docPrefix() != "" {
		fmt.Fprintln(os.Stderr,
			"bench: MEMINI_EMBED_DOC_PREFIX ignored with write-mode ingest (production Remember embeds raw content)")
	}
	b.alias = make(map[string][]string, len(items))
	never := -time.Second
	var gated, merged int
	for _, it := range items {
		in := service.RememberInput{Namespace: nsOf(it.Group), Content: it.Content}
		if b.dated {
			// Advance the per-item clock so corroborate/contradict and valid_to
			// invalidation see the real chronology; never-expire TTL (question
			// dates can fall long after a session); session_id metadata for the
			// session-echo guard.
			if !it.Time.IsZero() {
				t := it.Time.UTC()
				b.clock.Store(&t)
				vf := it.Time.UTC()
				in.ValidFrom = &vf
			}
			in.TTL = &never
			if it.Session != "" {
				in.Metadata = map[string]any{"session_id": it.Session}
			}
		}
		m, err := b.svc.Remember(ctx, in)
		if err != nil {
			b.ingErr = fmt.Errorf("write-mode ingest %s: %w", it.ID, err)
			return
		}
		if b.deterministic {
			// Settle this item's detached side-effects before the next item, so
			// what they write (and the IDs they draw) never depends on timing.
			b.svc.WaitBackground()
			if err := b.svc.FlushConsolidation(ctx); err != nil {
				b.ingErr = fmt.Errorf("write-mode ingest %s: flush consolidation: %w", it.ID, err)
				return
			}
		}
		if m == nil { // dropped by the episodic low-signal gate: accepted, not stored
			gated++
			continue
		}
		if len(b.alias[m.ID]) > 0 { // fingerprint/dedup landed this item on an existing memory
			merged++
		}
		b.alias[m.ID] = append(b.alias[m.ID], it.ID)
	}
	if b.dated {
		rn := b.effectiveNow()
		b.clock.Store(&rn)
	}
	// Settle detached side-effects (extract, corroborate, contradict,
	// auto-supersede) and any queued LLM consolidation before the first recall.
	b.svc.WaitBackground()
	if err := b.svc.FlushConsolidation(ctx); err != nil {
		b.ingErr = fmt.Errorf("write-mode ingest: flush consolidation: %w", err)
		return
	}
	fmt.Fprintf(os.Stderr, "bench: write-mode ingest: %d items -> %d memories, %d gated, %d merged\n",
		len(items), len(b.alias), gated, merged)
	if err := b.attributeDerived(ctx, items); err != nil {
		b.ingErr = fmt.Errorf("write-mode ingest: attribute derived rows: %w", err)
	}
}

// attributeDerived maps rows the write path derived itself (extract-on-write
// facts, distilled facts) back to the dataset items their source episodics
// answer for, via the provenance metadata stamped at derivation (source_id,
// source_ids, promoted_from). Without this a derived row in the top-K can
// never count as a hit even when it carries the gold session's content, so
// fact-building arms would be structurally penalized on recall.
func (b *meminiBackend) attributeDerived(ctx context.Context, items []Item) error {
	namespaces := map[string]bool{}
	for _, it := range items {
		namespaces[nsOf(it.Group)] = true
	}
	derived := 0
	for ns := range namespaces {
		mems, err := b.store.List(ctx, ns, store.Filter{Now: b.effectiveNow()}, 0)
		if err != nil {
			return err
		}
		for _, m := range mems {
			if len(b.alias[m.ID]) > 0 {
				continue
			}
			var itemIDs []string
			seen := map[string]bool{}
			for _, src := range sourceMemoryIDs(m.Metadata) {
				for _, id := range b.alias[src] {
					if !seen[id] {
						seen[id] = true
						itemIDs = append(itemIDs, id)
					}
				}
			}
			if len(itemIDs) > 0 {
				b.alias[m.ID] = itemIDs
				derived++
			}
		}
	}
	if derived > 0 {
		fmt.Fprintf(os.Stderr, "bench: write-mode ingest: %d derived rows attributed to source items\n", derived)
	}
	return nil
}

// sourceMemoryIDs collects the provenance pointers a derived row carries.
// source_ids survives the store's JSON metadata roundtrip as []any.
func sourceMemoryIDs(meta map[string]any) []string {
	if meta == nil {
		return nil
	}
	var ids []string
	if s, ok := meta["source_id"].(string); ok && s != "" {
		ids = append(ids, s)
	}
	if s, ok := meta["promoted_from"].(string); ok && s != "" {
		ids = append(ids, s)
	}
	switch v := meta["source_ids"].(type) {
	case []string:
		ids = append(ids, v...)
	case []any:
		for _, e := range v {
			if s, ok := e.(string); ok && s != "" {
				ids = append(ids, s)
			}
		}
	}
	return ids
}

// searchFilter is the filter the vector and keyword systems search with. A
// deterministic run judges expiry at the recall clock; otherwise the store
// falls back to the wall clock, as it always has.
func (b *meminiBackend) searchFilter() store.Filter {
	if b.deterministic {
		return store.Filter{Now: b.effectiveNow()}
	}
	return store.Filter{}
}

// tierCounts counts live rows per tier across the namespaces of items, at the
// recall clock.
func (b *meminiBackend) tierCounts(ctx context.Context, items []Item) (map[string]int, error) {
	namespaces := map[string]bool{}
	for _, it := range items {
		namespaces[nsOf(it.Group)] = true
	}
	counts := map[string]int{}
	for ns := range namespaces {
		mems, err := b.store.List(ctx, ns, store.Filter{Now: b.effectiveNow()}, 0)
		if err != nil {
			return nil, err
		}
		for _, m := range mems {
			counts[string(m.Tier)]++
		}
	}
	return counts, nil
}

// hits converts scored results to RecallHits, translating stored-memory IDs
// back to dataset item IDs in write mode.
func (b *meminiBackend) hits(res []store.Scored) []RecallHit {
	out := make([]RecallHit, len(res))
	for i, r := range res {
		ids := []string{r.Memory.ID}
		if a, ok := b.alias[r.Memory.ID]; ok {
			ids = a
		}
		out[i] = RecallHit{IDs: ids, Content: r.Memory.Content, BudgetTokens: conciseBudgetTokens(r.Memory)}
	}
	return out
}

// conciseBudgetTokens mirrors budgetItemCost in internal/service/budget.go for
// a concise response: the estimate the server charges one item against a
// recall's MaxTokens when EstimateConcise is set. Keep the two in step.
func conciseBudgetTokens(m *memory.Memory) int {
	text, _ := render.Concise(m.Content, m.Summary, render.SearchMax)
	return render.ApproxTokens(text) + render.ItemOverheadTokens
}

// OfflineEmbedder is the deterministic bag-of-words embedder behind the same
// batching wrapper the server uses, so the server's per-item character cap
// applies to offline runs too.
func OfflineEmbedder(dims int) embed.Embedder {
	return embed.NewBatched(embedtest.New(dims),
		config.DefaultEmbedMaxBatch, config.DefaultEmbedMaxBatchChars, config.DefaultEmbedMaxItemChars)
}

// MeminiSystems returns the hybrid, vector-only, and keyword-only retrieval
// strategies sharing one ingested store. queryPrefix, when non-empty, is
// prepended to query embeddings (hybrid and vector legs), matching
// MEMINI_EMBED_QUERY_PREFIX in production. fusionAlpha < 0 uses RRF (bench
// builds only); >= 0 uses convex-combination score fusion with that vector
// weight. poolFactor/poolFloor
// override hybrid recall's per-leg pool sizing (non-positive keeps defaults).
// mode selects direct upserts (historical default) or the production write path.
// distiller, non-nil with write mode, enables LLM distill-on-write (nil keeps
// the heuristic extractor).
func MeminiSystems(
	st store.Store, e embed.Embedder, concurrency int, queryPrefix string, fusionAlpha float64,
	poolFactor, poolFloor int, mode IngestMode, distiller llm.Distiller,
) []System {
	return MeminiSystemsOpts(st, e, SystemOpts{
		Concurrency: concurrency, QueryPrefix: queryPrefix, FusionAlpha: fusionAlpha,
		PoolFactor: poolFactor, PoolFloor: poolFloor, Mode: mode, Distiller: distiller,
	})
}

// MeminiSystemsOpts is MeminiSystems with the full option set, including dated
// ingest (SystemOpts.Dated) for temporally-ordered corpora.
func MeminiSystemsOpts(st store.Store, e embed.Embedder, o SystemOpts) []System {
	b := newMeminiBackend(st, e, o)
	return []System{
		&hybridSystem{b},
		&vectorSystem{b},
		&keywordSystem{b},
	}
}

type hybridSystem struct{ b *meminiBackend }

func (s *hybridSystem) Name() string {
	if s.b.queryRewrite {
		return "memini-hybrid-rewrite"
	}
	return "memini-hybrid"
}
func (s *hybridSystem) Ingest(ctx context.Context, it []Item) error { return s.b.ingest(ctx, it) }
func (s *hybridSystem) Recall(ctx context.Context, group, q string, k int) ([]RecallHit, error) {
	res, err := s.b.svc.Recall(ctx, service.RecallInput{Namespace: nsOf(group), Query: q, Limit: k, QueryRewrite: s.b.queryRewrite})
	if err != nil {
		return nil, err
	}
	return s.b.hits(res), nil
}

// TierCounter is a system that can report what it stored, per tier.
type TierCounter interface {
	TierCounts(ctx context.Context, ds *Dataset) (map[string]int, error)
}

// TierCounts reports live stored rows per tier across the dataset's
// namespaces. The system must already be ingested.
func (s *hybridSystem) TierCounts(ctx context.Context, ds *Dataset) (map[string]int, error) {
	return s.b.tierCounts(ctx, ds.Items)
}

// RecallPlugin recalls the way the plugin's prompt hook does. NoReinforce
// keeps repeated passes over one store independent of each other.
func (s *hybridSystem) RecallPlugin(ctx context.Context, group, q string, req PluginRequest) ([]RecallHit, error) {
	res, err := s.b.svc.Recall(ctx, service.RecallInput{
		Namespace: nsOf(group), Query: q, Limit: req.Limit, MaxTokens: req.MaxTokens,
		EstimateConcise: true, MinRankScore: req.MinRankScore, Source: "prompt", NoReinforce: true,
	})
	if err != nil {
		return nil, err
	}
	return s.b.hits(res), nil
}

type vectorSystem struct{ b *meminiBackend }

func (s *vectorSystem) Name() string                                { return "memini-vector" }
func (s *vectorSystem) Ingest(ctx context.Context, it []Item) error { return s.b.ingest(ctx, it) }
func (s *vectorSystem) Recall(ctx context.Context, group, q string, k int) ([]RecallHit, error) {
	vec, err := embed.EmbedOne(ctx, s.b.embedder, s.b.queryPrefix+q)
	if err != nil {
		return nil, err
	}
	res, err := s.b.store.VectorSearch(ctx, nsOf(group), vec, s.b.searchFilter(), k)
	if err != nil {
		return nil, err
	}
	return s.b.hits(res), nil
}

type keywordSystem struct{ b *meminiBackend }

func (s *keywordSystem) Name() string                                { return "memini-keyword" }
func (s *keywordSystem) Ingest(ctx context.Context, it []Item) error { return s.b.ingest(ctx, it) }
func (s *keywordSystem) Recall(ctx context.Context, group, q string, k int) ([]RecallHit, error) {
	res, err := s.b.store.KeywordSearch(ctx, nsOf(group), q, s.b.searchFilter(), k)
	if err != nil {
		return nil, err
	}
	return s.b.hits(res), nil
}

func scoredIDs(res []store.Scored) []string {
	out := make([]string, len(res))
	for i, r := range res {
		out[i] = r.Memory.ID
	}
	return out
}
