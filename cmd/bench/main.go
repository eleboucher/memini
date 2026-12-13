//go:build bench

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/eleboucher/memini/bench"
	"github.com/eleboucher/memini/internal/chunk"
	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/llm"
	rerankpkg "github.com/eleboucher/memini/internal/rerank"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/postgres"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

func run() error {
	suite := flag.String("suite", "sample", "sample | file | longmemeval | locomo | locomo-sessions")
	data := flag.String("data", "", "dataset path (for file/longmemeval/locomo)")
	k := flag.String("k", "5", "retrieval cutoff K (comma-separated for multiple, e.g. 5,10)")
	dims := flag.Int("dims", 256, "embedding dimensions (local embedder)")
	limit := flag.Int("limit", 0, "cap the number of questions (0 = all)")
	concurrency := flag.Int("concurrency", 8, "parallel embedding workers during ingest")
	outDir := flag.String("out", "bench/results", "directory for JSON results")
	rerank := flag.Bool("rerank", false, "compare pure-RRF vs recency-aware composite ranking (needs a timestamped dataset, e.g. longmemeval)")
	rerankCats := flag.String("rerank-cats", "knowledge-update,temporal-reasoning",
		"comma-separated question categories for -rerank (empty = all)")
	fusionAlpha := flag.Float64("fusion", 0.5,
		"hybrid fusion: >=0 = score fusion with this vector weight (0.5 = balanced, default); <0 = RRF")
	rankingMode := flag.String("ranking-mode", config.RankingLegacy,
		"recall ranking (MEMINI_RANKING_MODE): legacy | anchored; anchored also drops stopwords from the sqlite keyword query")
	semanticFloor := flag.Float64("semantic-floor", 0,
		"raw vector-score floor (MEMINI_RECALL_MIN_SEMANTIC_SCORE; the server default is 0.46); 0 = no gate")
	poolFactor := flag.Int("pool-factor", 0, "per-leg recall pool factor (max(k*factor, floor); 0 = default)")
	poolFloor := flag.Int("pool-floor", 0, "per-leg recall pool floor (0 = default)")
	holdout := flag.String("holdout", "all", "longmemeval question split: tune (450) | held (50) | all")
	sessionDoc := flag.String("session-doc", "full", "longmemeval doc construction: full | user-only | dated")
	llmRerank := flag.Bool("llm-rerank", false, "with-LLM tier: production order vs LLM rerank (needs MEMINI_LLM_*; use -limit)")
	llmRerankPool := flag.Int("llm-rerank-pool", 20, "candidates handed to the reranker per question")
	ceRerankURL := flag.String("rerank-url", "",
		"rerank tier with a cross-encoder /rerank endpoint at this base URL (e.g. http://localhost:8002/v1)")
	ceRerankModel := flag.String("rerank-model", "", "cross-encoder model name for -rerank-url")
	factKeys := flag.Bool("fact-keys", false,
		"embed each memory's content plus its heuristically extracted facts (MEMINI_EMBED_FACT_KEYS)")
	extractStrict := flag.Bool("extract-strict", false,
		"with -ingest=write: extract facts with the strict heuristic extractor (MEMINI_EXTRACT_STRICT)")
	mmrLambda := flag.Float64("mmr", 0,
		"re-order the final window by maximal marginal relevance with this lambda (MEMINI_RECALL_MMR_LAMBDA); 0 = off")
	chunkEmbed := flag.Bool("chunk", false,
		"embed long memories in overlapping chunks and union them into recall (MEMINI_CHUNK_EMBED)")
	chunkHeaders := flag.Bool("chunk-headers", false,
		"with -chunk, prefix each chunk's embedding text with the memory's first line and tags (MEMINI_CHUNK_CONTEXT_HEADERS)")
	chunkSize := flag.Int("chunk-size", config.DefaultChunkSize, "runes per chunk (MEMINI_CHUNK_SIZE)")
	chunkOverlap := flag.Int("chunk-overlap", config.DefaultChunkOverlap,
		"runes each chunk repeats from the previous (MEMINI_CHUNK_OVERLAP)")
	chunkMinContent := flag.Int("chunk-min-content", config.DefaultChunkMinContent,
		"content at or under this many runes gets no chunks (MEMINI_CHUNK_MIN_CONTENT)")
	chunkWeight := flag.Float64("chunk-score-weight", 1,
		"scale chunk scores against document scores (MEMINI_CHUNK_SCORE_WEIGHT); "+
			"this is the knob max-pool's length bias needs settled")
	ceMaxDocChars := flag.Int("rerank-max-doc-chars", config.DefaultRerankMaxDocChars,
		"cross-encoder: truncate each candidate to this many runes (defaults to the server's MEMINI_RERANK_MAX_DOC_CHARS default)")
	ceMaxBatchChars := flag.Int("rerank-max-batch-chars", config.DefaultRerankMaxBatchChars,
		"cross-encoder: cap total query+docs bytes per request, splitting as needed "+
			"(defaults to the server's MEMINI_RERANK_MAX_BATCH_CHARS default)")
	vecGate := flag.String("vec-gate", "",
		"sweep the absolute vector-relevance gate over these thresholds "+
			"(comma-separated, e.g. 0,0.2,0.3,0.4); positive recall vs foreign-namespace injection")
	rerankGate := flag.String("rerank-gate", "",
		"sweep a cross-encoder rerank-score gate over these thresholds (needs -rerank-url); "+
			"positive recall vs foreign-namespace injection")
	rerankGatePool := flag.Int("rerank-gate-pool", 20, "candidates reranked per question for -rerank-gate")
	ingest := flag.String("ingest", "upsert",
		"corpus ingestion: upsert (direct store writes, historical default) | "+
			"write (production Remember path: classify, gates, dedup, corroborate/contradict)")
	distill := flag.Bool("distill", false,
		"with -ingest=write: distill each episodic capture into durable facts at write time "+
			"via the MEMINI_LLM_* chat backend (supersedes the heuristic extractor, as in production)")
	rewrite := flag.Bool("rewrite", false,
		"enable LLM query expansion on the hybrid recall path (needs MEMINI_LLM_*); "+
			"rewrites the query into 2-3 variants and fuses via RRF")
	arm := flag.String("arm", "",
		"dataset arm: readset (candidates spread over primary+ancestor+home namespaces) | "+
			"smallpool (2-5 candidates per namespace) | readset-smallpool (both); "+
			"the readset arms also run a single-namespace control")
	backend := flag.String("backend", backendSQLite,
		"store backend: sqlite (default, every published number) | postgres (Postgres+VectorChord)")
	postgresDSN := flag.String("postgres-dsn", os.Getenv("MEMINI_TEST_POSTGRES_DSN"),
		"URL-form DSN for -backend=postgres; the run uses a scratch database created beside it and dropped at exit")
	pgKeywordRank := flag.String("pg-keyword-rank", postgres.KeywordRankTSRank,
		"keyword ranking function for -backend=postgres: ts_rank | ts_rank_cd (MEMINI_POSTGRES_KEYWORD_RANK)")
	pgKeywordNorm := flag.Int("pg-keyword-normalization", 0,
		"normalization bit mask for -pg-keyword-rank (MEMINI_POSTGRES_KEYWORD_RANK_NORMALIZATION)")
	tables := flag.String("tables", "",
		"regenerate the generated tables in this README from the result JSON under -out, then exit")
	hf := newHarnessFlags()
	compare := flag.String("compare", "", "a.json,b.json: print the differences between two reports and exit")
	flag.Parse()

	if *tables != "" {
		return renderTables(*tables, *outDir)
	}
	if *compare != "" {
		return runCompare(*compare)
	}
	harness := bench.IsHarnessSuite(*suite)
	if err := checkSuiteFlags(harness); err != nil {
		return err
	}

	ingestMode, err := parseIngestMode(*ingest)
	if err != nil {
		return err
	}
	counting, distiller, err := buildDistiller(*distill, ingestMode)
	if err != nil {
		return err
	}

	ds, meta, err := loadRunDataset(harness, *suite, *data, *sessionDoc, *holdout, *backend, *limit, *distill)
	if err != nil {
		return err
	}

	fake, err := useFakeEmbedder(*hf.embedder)
	if err != nil {
		return err
	}
	embedder, dim, saveCache, err := buildEmbedder(*dims, fake)
	if err != nil {
		return err
	}
	defer func() {
		if err := saveCache(); err != nil {
			fmt.Fprintf(os.Stderr, "bench: saving embedding cache failed: %v\n", err)
		}
	}()

	// Same query-side embedding instruction the server honors in production.
	queryPrefix := os.Getenv("MEMINI_EMBED_QUERY_PREFIX")
	if queryPrefix != "" {
		fmt.Fprintf(os.Stderr, "query prefix: %q\n", queryPrefix)
	}

	ctx := context.Background()
	anchored := *rankingMode == config.RankingAnchored
	pgOpts := []postgres.Option{postgres.WithKeywordRank(*pgKeywordRank, *pgKeywordNorm)}
	st, closeStore, err := openStore(ctx, *backend, *postgresDSN, dim, *rankingMode, pgOpts)
	if err != nil {
		return err
	}
	defer closeStore()

	ks := parseKs(*k)
	if harness {
		return runHarnessSuite(ctx, st, embedder, ds, meta, hf, harnessRun{
			suite: *suite, mode: ingestMode, outDir: *outDir, queryPrefix: queryPrefix, fake: fake, ks: explicitKs(ks),
		})
	}

	// Rerank comparison: isolate the recency-aware re-ranker against pure RRF on
	// the same retrieved candidates, using each question's reference time.
	if *rerank {
		rr, err := bench.RerankCompare(ctx, st, embedder, ds, splitList(*rerankCats), ks[0], queryPrefix)
		if err != nil {
			return err
		}
		fmt.Println(bench.RerankMarkdown(rr, ks[0]))
		return nil
	}

	// Rerank tier: production order vs reranked, on retrieval recall. One reranker
	// call per question — use -limit to subset. Cross-encoder (-rerank-url) is
	// fast; the LLM (-llm-rerank) is slow.
	if (*llmRerank || *ceRerankURL != "") && *rerankGate == "" {
		reranker, err := buildReranker(*ceRerankURL, *ceRerankModel, *ceMaxDocChars, *ceMaxBatchChars)
		if err != nil {
			return err
		}
		rr, err := bench.LLMRerankCompare(ctx, st, embedder, reranker, ds, ks[0], *llmRerankPool, queryPrefix)
		if err != nil {
			return err
		}
		fmt.Println(bench.RerankMarkdown(rr, ks[0]))
		return nil
	}

	// Relevance-gate sweeps: positive recall (own namespace) vs negative injection
	// (foreign namespace) across thresholds, on the vector score or the rerank score.
	if *vecGate != "" {
		return runVecGate(ctx, st, embedder, ds, ks[0], parseFloatList(*vecGate), *concurrency, queryPrefix, *fusionAlpha)
	}
	if *rerankGate != "" {
		return runRerankGate(ctx, st, embedder, ds, ks[0], parseFloatList(*rerankGate), *rerankGatePool,
			*ceRerankURL, *ceRerankModel, *ceMaxDocChars, *ceMaxBatchChars, queryPrefix)
	}

	opts := bench.SystemOpts{
		Concurrency: *concurrency, QueryPrefix: queryPrefix, FusionAlpha: *fusionAlpha,
		PoolFactor: *poolFactor, PoolFloor: *poolFloor, Mode: ingestMode, Distiller: distiller,
		Anchored: anchored, SemanticFloor: *semanticFloor, MMRLambda: *mmrLambda, FactKeys: *factKeys,
		ExtractStrict: *extractStrict,
	}
	if *rewrite {
		if err := enableQueryRewrite(&opts); err != nil {
			return err
		}
	}
	if *chunkEmbed {
		opts.Chunk = true
		opts.ChunkCfg = chunk.Config{
			Size: *chunkSize, Overlap: *chunkOverlap,
			MinContent: *chunkMinContent, MaxChunks: config.DefaultChunkMaxPerMemory,
		}
		opts.ChunkScoreWeight = *chunkWeight
		opts.ChunkHeaders = *chunkHeaders
		fmt.Fprintf(os.Stderr, "chunked embedding: size=%d overlap=%d min_content=%d weight=%v\n",
			*chunkSize, *chunkOverlap, *chunkMinContent, *chunkWeight)
	}
	runs := []armRun{{ds: ds, systems: bench.MeminiSystemsOpts(st, embedder, opts)}}
	if *arm != "" {
		// The read-set arms score a flat control in a second store.
		flatStore, closeFlat, err := openStore(ctx, *backend, *postgresDSN, dim, *rankingMode, pgOpts)
		if err != nil {
			return err
		}
		defer closeFlat()
		ds.Name += "-" + *arm
		runs, err = armRuns(*arm, ds, st, flatStore, embedder, opts)
		if err != nil {
			return err
		}
	}
	results, err := scoreRuns(ctx, runs, ks)
	if err != nil {
		return err
	}

	printPerK(results, ks)
	printDistillStats(counting)

	cfg := runConfig{
		Suite: *suite, Dataset: ds.Name, Holdout: *holdout, SessionDoc: *sessionDoc,
		IngestMode: string(ingestMode), Distill: *distill, Ks: ks, Limit: *limit, Concurrency: *concurrency,
		FusionAlpha: *fusionAlpha, PoolFactor: *poolFactor, PoolFloor: *poolFloor,
		EmbedBaseURL: os.Getenv("MEMINI_EMBED_BASE_URL"), EmbedModel: embedModel(fake), EmbedDims: dim,
		QueryPrefix: queryPrefix, DocPrefix: os.Getenv("MEMINI_EMBED_DOC_PREFIX"),
		GitCommit: gitCommit(), Backend: *backend, Arm: *arm,
		RankingMode: strings.TrimPrefix(*rankingMode, config.RankingLegacy), SemanticFloor: *semanticFloor,
		MMRLambda: *mmrLambda, ChunkHeaders: opts.ChunkHeaders,
		FactKeys: *factKeys, ExtractStrict: *extractStrict,
	}
	return writeReport(*outDir, ds.Name, cfg, results)
}

// writeReport writes the run's config snapshot and results as one JSON file so
// past numbers stay self-describing and reproducible.
func writeReport(outDir, name string, cfg runConfig, results []bench.Result) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	outPath := filepath.Join(outDir, name+".json")
	report := resultFile{Config: cfg, Results: results}
	buf, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(outPath, append(buf, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %s\n", outPath)
	return nil
}

// runConfig snapshots everything that shaped a run, embedded in the result
// JSON so past numbers stay self-describing and reproducible.
type runConfig struct {
	Suite       string  `json:"suite"`
	Dataset     string  `json:"dataset"`
	Holdout     string  `json:"holdout,omitempty"`
	SessionDoc  string  `json:"session_doc,omitempty"`
	IngestMode  string  `json:"ingest_mode"`
	Distill     bool    `json:"distill,omitempty"`
	Ks          []int   `json:"ks"`
	Limit       int     `json:"limit,omitempty"`
	Concurrency int     `json:"concurrency"`
	FusionAlpha float64 `json:"fusion_alpha"`
	// RankingMode is recorded only for an anchored run and SemanticFloor only
	// when set, so a default run's file is what it was before the flags existed.
	RankingMode   string  `json:"ranking_mode,omitempty"`
	SemanticFloor float64 `json:"semantic_floor,omitempty"`
	MMRLambda     float64 `json:"mmr_lambda,omitempty"`
	ChunkHeaders  bool    `json:"chunk_headers,omitempty"`
	FactKeys      bool    `json:"fact_keys,omitempty"`
	ExtractStrict bool    `json:"extract_strict,omitempty"`
	PoolFactor    int     `json:"pool_factor,omitempty"`
	PoolFloor     int     `json:"pool_floor,omitempty"`
	EmbedBaseURL  string  `json:"embed_base_url,omitempty"`
	EmbedModel    string  `json:"embed_model"`
	EmbedDims     int     `json:"embed_dims"`
	QueryPrefix   string  `json:"query_prefix,omitempty"`
	DocPrefix     string  `json:"doc_prefix,omitempty"`
	GitCommit     string  `json:"git_commit,omitempty"`
	Backend       string  `json:"backend,omitempty"`
	Arm           string  `json:"arm,omitempty"`
}

// armRun is one dataset variant and the systems scored on it.
type armRun struct {
	ds      *bench.Dataset
	systems []bench.System
}

// scoreRuns scores every system of every run at each K.
func scoreRuns(ctx context.Context, runs []armRun, ks []int) ([]bench.Result, error) {
	var results []bench.Result
	for _, run := range runs {
		for _, sys := range run.systems {
			rs, err := bench.Run(ctx, sys, run.ds, ks)
			if err != nil {
				return nil, err
			}
			results = append(results, rs...)
		}
	}
	return results, nil
}

// armRuns builds the dataset variants for -arm. The read-set arms pair the
// multi-namespace variant with a flat control holding the same candidates in
// one namespace, each in its own store (item ids are shared).
func armRuns(
	arm string, ds *bench.Dataset, st, flatStore store.Store, e embed.Embedder, opts bench.SystemOpts,
) ([]armRun, error) {
	if opts.Mode != bench.IngestUpsert {
		return nil, fmt.Errorf("-arm needs -ingest=upsert (the ancestor and home legs only read durable tiers)")
	}
	var legged, flat *bench.Dataset
	switch arm {
	case "smallpool":
		return []armRun{{ds: bench.SmallPoolDataset(ds, 1, false), systems: bench.MeminiSystemsOpts(st, e, opts)}}, nil
	case "readset":
		legged, flat = bench.ReadSetDataset(ds, false), bench.ReadSetDataset(ds, true)
	case "readset-smallpool":
		legged, flat = bench.SmallPoolDataset(ds, 3, false), bench.SmallPoolDataset(ds, 3, true)
	default:
		return nil, fmt.Errorf("unknown -arm %q (want readset|smallpool|readset-smallpool)", arm)
	}
	return []armRun{
		{ds: legged, systems: []bench.System{bench.ReadSetSystem(st, e, opts)}},
		{ds: flat, systems: []bench.System{bench.FlatControlSystem(flatStore, e, opts)}},
	}, nil
}

const (
	backendSQLite   = "sqlite"
	backendPostgres = "postgres"
)

// openStore opens the store under test: a throwaway sqlite-vec file, or a
// scratch Postgres+VectorChord database. In the anchored ranking mode sqlite is
// opened with the stopword filter the mode turns on (Postgres already drops
// them).
func openStore(
	ctx context.Context, backend, dsn string, dims int, rankingMode string, pgOpts []postgres.Option,
) (store.Store, func(), error) {
	if rankingMode != config.RankingLegacy && rankingMode != config.RankingAnchored {
		return nil, nil, fmt.Errorf("unknown -ranking-mode %q (want legacy|anchored)", rankingMode)
	}
	switch backend {
	case backendSQLite:
		tmpDir, err := os.MkdirTemp("", "memini-bench-")
		if err != nil {
			return nil, nil, err
		}
		var storeOpts []sqlitevec.Option
		if rankingMode == config.RankingAnchored {
			storeOpts = append(storeOpts, sqlitevec.WithStopwordFilter())
		}
		st, err := sqlitevec.Open(ctx, filepath.Join(tmpDir, "bench.db"), dims, storeOpts...)
		if err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, nil, err
		}
		return st, func() {
			_ = st.Close()
			_ = os.RemoveAll(tmpDir)
		}, nil
	case backendPostgres:
		if dsn == "" {
			return nil, nil, fmt.Errorf("-backend=postgres needs -postgres-dsn (or MEMINI_TEST_POSTGRES_DSN)")
		}
		return bench.OpenPostgres(ctx, dsn, dims, pgOpts...)
	default:
		return nil, nil, fmt.Errorf("unknown -backend %q (want sqlite|postgres)", backend)
	}
}

// suiteLongMemEval names the LongMemEval suite and its result file.
const suiteLongMemEval = "longmemeval"

// localEmbedModel is the embed_model recorded for a run on the deterministic
// local embedder: a smoke run, never a measurement.
const localEmbedModel = "embedtest"

// embedModel mirrors buildEmbedder's model resolution for the config snapshot.
func embedModel(fake bool) string {
	if fake {
		return localEmbedModel
	}
	if m := os.Getenv("MEMINI_EMBED_MODEL"); m != "" {
		return m
	}
	return "text-embedding-3-small"
}

// gitCommit returns the working tree's short commit hash, best-effort.
func gitCommit() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// buildDistiller constructs the counted LLM distiller for -distill runs (nils
// when off). The counting wrapper reports ingest cost/compression at the end.
func buildDistiller(on bool, mode bench.IngestMode) (*bench.CountingDistiller, llm.Distiller, error) {
	if !on {
		return nil, nil, nil
	}
	if mode != bench.IngestWrite {
		return nil, nil, fmt.Errorf("bench: -distill requires -ingest=write")
	}
	client, err := llm.New(llm.API(os.Getenv("MEMINI_LLM_API")), llm.Config{
		BaseURL:      os.Getenv("MEMINI_LLM_BASE_URL"),
		APIKey:       os.Getenv("MEMINI_LLM_API_KEY"),
		Model:        os.Getenv("MEMINI_LLM_MODEL"),
		DistillModel: os.Getenv("MEMINI_DISTILL_MODEL"),
	})
	if err != nil {
		return nil, nil, err
	}
	counting := bench.NewCountingDistiller(client)
	model := os.Getenv("MEMINI_DISTILL_MODEL")
	if model == "" {
		model = os.Getenv("MEMINI_LLM_MODEL")
	}
	fmt.Fprintf(os.Stderr, "distill-on-write: model %s via %s\n",
		model, os.Getenv("MEMINI_LLM_BASE_URL"))
	return counting, counting, nil
}

// prepareDataset loads, names, splits, and subsets the dataset for a run.
func prepareDataset(suite, data, sessionDoc, holdout, backend string, limit int, distill bool) (*bench.Dataset, error) {
	ds, err := loadDataset(suite, data, bench.DocMode(sessionDoc))
	if err != nil {
		return nil, err
	}
	if suite == suiteLongMemEval && sessionDoc != "" && sessionDoc != string(bench.DocFull) {
		ds.Name += "-" + sessionDoc
	}
	ds, err = bench.SplitHoldout(ds, holdout)
	if err != nil {
		return nil, err
	}
	if distill {
		ds.Name += "-distill" // keep result files distinct from the no-distill arm
	}
	if backend != backendSQLite {
		ds.Name += "-" + backend // keep result files distinct from the sqlite runs
	}
	if limit > 0 {
		ds = subset(ds, limit)
	}
	fmt.Fprintf(os.Stderr, "dataset %q: %d items, %d questions\n", ds.Name, len(ds.Items), len(ds.Questions))
	return ds, nil
}

// printDistillStats reports a -distill run's ingest cost and compression.
func printDistillStats(counting *bench.CountingDistiller) {
	if counting == nil {
		return
	}
	s := counting.Stats()
	perEpisode := 0.0
	if s.Episodes > 0 {
		perEpisode = float64(s.Facts) / float64(s.Episodes)
	}
	fmt.Printf("\n### distill-on-write cost (token counts are ~4-bytes/token payload estimates; "+
		"the fixed prompt template adds ~300 tok/call)\n\n"+
		"| Calls | Errors | Episodes in | Facts out | Facts/episode | In tokens | Out tokens |\n"+
		"|--:|--:|--:|--:|--:|--:|--:|\n| %d | %d | %d | %d | %.2f | %d | %d |\n",
		s.Calls, s.Errors, s.Episodes, s.Facts, perEpisode, s.InTokens, s.OutTokens)
}

func parseIngestMode(s string) (bench.IngestMode, error) {
	mode := bench.IngestMode(s)
	switch mode {
	case bench.IngestUpsert, bench.IngestWrite:
		return mode, nil
	default:
		return "", fmt.Errorf("unknown -ingest %q (want upsert|write)", s)
	}
}

// parseFloatList parses a comma-separated list of non-negative floats, skipping
// malformed or negative entries.
func parseFloatList(csv string) []float64 {
	var out []float64
	for p := range strings.SplitSeq(csv, ",") {
		if v, err := strconv.ParseFloat(strings.TrimSpace(p), 64); err == nil && v >= 0 {
			out = append(out, v)
		}
	}
	return out
}

func runVecGate(ctx context.Context, st store.Store, e embed.Embedder, ds *bench.Dataset,
	k int, ts []float64, concurrency int, queryPrefix string, fusionAlpha float64,
) error {
	rr, err := bench.VecGateSweep(ctx, st, e, ds, k, ts, concurrency, queryPrefix, fusionAlpha)
	if err != nil {
		return err
	}
	fmt.Println(bench.VecGateMarkdown(rr, k))
	return nil
}

func runRerankGate(ctx context.Context, st store.Store, e embed.Embedder, ds *bench.Dataset,
	k int, ts []float64, pool int, ceURL, ceModel string, maxDoc, maxBatch int, queryPrefix string,
) error {
	if ceURL == "" {
		return fmt.Errorf("bench: -rerank-gate needs -rerank-url")
	}
	ce, err := rerankpkg.New(rerankpkg.Config{
		BaseURL: ceURL, Model: ceModel, APIKey: os.Getenv("MEMINI_RERANK_API_KEY"),
		MaxDocChars: maxDoc, MaxBatchChars: maxBatch,
	})
	if err != nil {
		return err
	}
	rr, err := bench.RerankGateSweep(ctx, st, e, ce, ds, k, pool, ts, queryPrefix)
	if err != nil {
		return err
	}
	fmt.Println(bench.RerankGateMarkdown(rr, k))
	return nil
}

func parseKs(csv string) []int {
	var ks []int
	for p := range strings.SplitSeq(csv, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && n > 0 {
			ks = append(ks, n)
		}
	}
	if len(ks) == 0 {
		ks = []int{5}
	}
	sort.Ints(ks)
	return ks
}

// printPerCategory prints each hybrid system's per-category recall at the given K.
func printPerCategory(results []bench.Result, k int) {
	for _, r := range results {
		if strings.HasPrefix(r.System, "memini-hybrid") && r.K == k && len(r.PerCategory) > 0 {
			fmt.Printf("\n### %s by category (recall_any@%d)\n\n| Category | Recall |\n|---|--:|\n", r.System, k)
			cats := make([]string, 0, len(r.PerCategory))
			for c := range r.PerCategory {
				cats = append(cats, c)
			}
			sort.Strings(cats)
			for _, c := range cats {
				fmt.Printf("| %s | %.1f%% |\n", c, r.PerCategory[c]*100)
			}
		}
	}
}

// subset evenly samples up to limit questions across the dataset and prunes
// items to the groups those questions reference.
func subset(ds *bench.Dataset, limit int) *bench.Dataset {
	if limit >= len(ds.Questions) {
		return ds
	}
	step := float64(len(ds.Questions)) / float64(limit)
	groups := map[string]bool{}
	qs := make([]bench.Question, 0, limit)
	for i := range limit {
		q := ds.Questions[int(float64(i)*step)]
		qs = append(qs, q)
		groups[q.Group] = true
	}
	var items []bench.Item
	for _, it := range ds.Items {
		if groups[it.Group] {
			items = append(items, it)
		}
	}
	return &bench.Dataset{Name: ds.Name, Items: items, Questions: qs}
}

func loadDataset(suite, path string, docMode bench.DocMode) (*bench.Dataset, error) {
	switch suite {
	case "sample":
		return bench.Sample()
	case "file":
		return bench.LoadFile(requirePath(path))
	case suiteLongMemEval:
		return bench.LoadLongMemEval(requirePath(path), docMode)
	case "locomo":
		return bench.LoadLoCoMo(requirePath(path))
	case "locomo-sessions":
		return bench.LoadLoCoMoSessions(requirePath(path))
	default:
		return nil, fmt.Errorf("unknown suite %q", suite)
	}
}

func requirePath(p string) string {
	if p == "" {
		fmt.Fprintln(os.Stderr, "bench: -data is required for this suite")
		os.Exit(2)
	}
	return p
}

// buildEmbedder uses a real endpoint when configured, else a deterministic
// local embedder. The returned hook persists the on-disk embedding cache.
func buildEmbedder(localDims int, fake bool) (embed.Embedder, int, func() error, error) {
	noop := func() error { return nil }
	if base := os.Getenv("MEMINI_EMBED_BASE_URL"); base != "" && !fake {
		dims := localDims
		if v := os.Getenv("MEMINI_EMBED_DIMS"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				dims = n
			}
		}
		model := os.Getenv("MEMINI_EMBED_MODEL")
		if model == "" {
			model = "text-embedding-3-small"
		}
		c, err := embed.NewOpenAI(embed.OpenAIConfig{
			BaseURL: base, APIKey: os.Getenv("MEMINI_EMBED_API_KEY"), Model: model, Dims: dims,
		})
		if err != nil {
			return nil, 0, noop, err
		}
		// Batch to keep payloads under endpoint limits; persist to disk to avoid
		// re-embedding across runs.
		cachePath := filepath.Join(os.TempDir(),
			fmt.Sprintf("memini-embcache-%s-%d.gob", strings.NewReplacer("/", "_", ":", "_").Replace(model), dims))
		batched := embed.NewBatched(c, config.DefaultEmbedMaxBatch,
			config.DefaultEmbedMaxBatchChars, config.DefaultEmbedMaxItemChars)
		dc := newDiskCache(batched, cachePath)
		fmt.Fprintf(os.Stderr, "using embeddings endpoint %s (model=%s dims=%d); embedding cache %s (%d cached)\n",
			base, model, dims, cachePath, dc.Len())
		return dc, dims, dc.Save, nil
	}
	fmt.Fprintf(os.Stderr, "using deterministic local embedder (dims=%d) — set MEMINI_EMBED_BASE_URL for a real model\n", localDims)
	return bench.OfflineEmbedder(localDims), localDims, noop, nil
}

// buildReranker constructs the rerank tier's backend: a cross-encoder at ceURL
// when set, else an LLM reranker from the MEMINI_LLM_* environment (matching how
// cmd/memini and cmd/locomo-qa configure their chat backend).
func buildReranker(ceURL, ceModel string, maxDocChars, maxBatchChars int) (rerankpkg.Reranker, error) {
	if ceURL != "" {
		return rerankpkg.New(rerankpkg.Config{
			BaseURL: ceURL, Model: ceModel, APIKey: os.Getenv("MEMINI_RERANK_API_KEY"),
			MaxDocChars: maxDocChars, MaxBatchChars: maxBatchChars,
		})
	}
	client, err := llm.New(llm.API(os.Getenv("MEMINI_LLM_API")), llm.Config{
		BaseURL: os.Getenv("MEMINI_LLM_BASE_URL"),
		APIKey:  os.Getenv("MEMINI_LLM_API_KEY"),
		Model:   os.Getenv("MEMINI_LLM_MODEL"),
	})
	if err != nil {
		return nil, err
	}
	return rerankpkg.NewLLM(client, rerankpkg.DefaultLLMMaxChars), nil
}

// harnessFlags are the flags only the harness suites use.
type harnessFlags struct {
	embedder, family *string
	budget           *int
	gate             *string
	update           *bool
	baselineDir      *string
}

// harnessRun is the resolved, non-harness-specific state of one harness run.
type harnessRun struct {
	suite, outDir, queryPrefix string
	mode                       bench.IngestMode
	fake                       bool
	ks                         []int // nil = bench.HarnessKs
}

// harnessAllowedFlags are the flags that may be set on a harness suite. Any
// other knob would produce a report the gate cannot compare.
var harnessAllowedFlags = map[string]bool{
	"suite": true, "data": true, "k": true, "dims": true, "out": true, "ingest": true,
	"embedder": true, "embed-family": true, "budget": true, "gate": true,
	"update-baseline": true, "baseline-dir": true,
}

// harnessOnlyFlags mean nothing on any other suite.
var harnessOnlyFlags = []string{"embed-family", "budget", "gate", "update-baseline", "baseline-dir"}

// setFlags is the set of flags given on the command line.
func setFlags() map[string]bool {
	set := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

// checkSuiteFlags rejects flags the chosen suite cannot honour.
func checkSuiteFlags(harness bool) error {
	set := setFlags()
	if harness {
		for _, name := range slices.Sorted(maps.Keys(set)) {
			if !harnessAllowedFlags[name] {
				return fmt.Errorf("-%s cannot be used with a harness suite: the report would not be comparable", name)
			}
		}
		return nil
	}
	for _, name := range harnessOnlyFlags {
		if set[name] {
			return fmt.Errorf("-%s applies only to the codingagent and longcontent suites", name)
		}
	}
	return nil
}

// explicitKs returns ks only when -k was given, else nil (the harness default).
func explicitKs(ks []int) []int {
	if setFlags()["k"] {
		return ks
	}
	return nil
}

// runCompare prints the differences between two reports given as "a,b".
func runCompare(arg string) error {
	paths := strings.Split(arg, ",")
	if len(paths) != 2 {
		return fmt.Errorf("-compare wants two comma-separated report paths, got %q", arg)
	}
	a, err := bench.ReadReport(strings.TrimSpace(paths[0]))
	if err != nil {
		return err
	}
	b, err := bench.ReadReport(strings.TrimSpace(paths[1]))
	if err != nil {
		return err
	}
	fmt.Println(bench.Compare(a, b, bench.ToleranceFor(a)).String())
	return nil
}

// runHarnessSuite measures a harness suite, prints the tables, writes the
// reports and applies -gate / -update-baseline.
func runHarnessSuite(
	ctx context.Context, st store.Store, e embed.Embedder, ds *bench.Dataset, meta *bench.CodingAgentMeta,
	hf harnessFlags, hr harnessRun,
) error {
	if *hf.gate != "" && *hf.update {
		return fmt.Errorf("-gate and -update-baseline cannot be combined")
	}
	embedderName, family := "openai-compatible", *hf.family
	if hr.fake {
		embedderName, family = bench.EmbedderFake, "bag-of-words"
	} else if *hf.update && family == "" {
		return fmt.Errorf("-update-baseline on a real embedder needs -embed-family")
	}
	req := bench.DefaultPluginRequest()
	req.MaxTokens = *hf.budget
	rep, err := bench.RunHarness(ctx, st, e, ds, meta, bench.HarnessOpts{
		Suite: hr.suite, Mode: hr.mode, Ks: hr.ks, Plugin: req,
		Embedder: embedderName, EmbedFamily: family, QueryPrefix: hr.queryPrefix,
	})
	if err != nil {
		return err
	}
	printHarness(rep)

	name := bench.BaselineName(hr.suite, embedderName, family, rep.Config.EmbedDims, hr.mode)
	full := *rep
	full.Config.GitCommit = gitCommit()
	full.Config.EmbedBaseURL = os.Getenv("MEMINI_EMBED_BASE_URL")
	full.Config.EmbedModel = embedModel(hr.fake)
	outPath := filepath.Join(hr.outDir, name)
	if err := bench.WriteReport(outPath, &full); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %s\n", outPath)

	if *hf.update {
		path := filepath.Join(*hf.baselineDir, name)
		if err := bench.WriteReport(path, rep.Redacted()); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "wrote baseline %s\n", path)
	}
	if *hf.gate != "" {
		return gateAgainst(*hf.gate, name, rep)
	}
	return nil
}

// gateAgainst compares rep with the baseline at path, or at dir/name when path
// is a directory.
func gateAgainst(path, name string, rep *bench.Report) error {
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		path = filepath.Join(path, name)
	}
	base, err := bench.ReadReport(path)
	if err != nil {
		return fmt.Errorf("gate baseline %s: %w", path, err)
	}
	d := bench.Compare(base, rep, bench.ToleranceFor(base))
	fmt.Println(d.String())
	if d.Failed() {
		return fmt.Errorf("gate failed against %s", path)
	}
	return nil
}

// printPerK prints one table per K, best system first, then the hybrid
// systems' per-category recall at the largest K.
func printPerK(results []bench.Result, ks []int) {
	for _, kk := range ks {
		var forK []bench.Result
		for _, r := range results {
			if r.K == kk {
				forK = append(forK, r)
			}
		}
		fmt.Println(bench.Markdown(forK))
	}
	printPerCategory(results, ks[len(ks)-1])
}

// printHarness prints the per-K tables, then the plugin block and stored tiers.
func printHarness(rep *bench.Report) {
	printPerK(rep.Results, rep.Config.Ks)
	if p := rep.Plugin; p != nil {
		fmt.Printf("\n### plugin request (limit %d, budget %d tokens, min score %.2f)\n\n"+
			"| Recall | Tokens mean | Hits | Empty answerable | Stale | Abstention returned |\n|--:|--:|--:|--:|--:|--:|\n"+
			"| %.1f%% | %.0f | %d | %d | %d | %d |\n",
			p.Request.Limit, p.Request.MaxTokens, p.Request.MinRankScore,
			p.RecallAtLimit*100, p.TokensInjectedMean, p.HitsReturned, p.EmptyAnswerable, p.StaleQuestions, p.AbstentionReturned)
	}
	if len(rep.Stored) > 0 {
		fmt.Printf("\n### stored tiers\n\n| Tier | Rows |\n|---|--:|\n")
		for _, tier := range slices.Sorted(maps.Keys(rep.Stored)) {
			fmt.Printf("| %s | %d |\n", tier, rep.Stored[tier])
		}
	}
}

// newHarnessFlags registers the flags only the harness suites use.
func newHarnessFlags() harnessFlags {
	return harnessFlags{
		embedder: flag.String("embedder", "",
			"fake = offline bag-of-words embedder even when MEMINI_EMBED_BASE_URL is set (empty = use the endpoint when configured)"),
		family: flag.String("embed-family", "",
			"public embedder model family recorded in the report (required with -update-baseline on a real embedder)"),
		budget: flag.Int("budget", bench.DefaultPluginRequest().MaxTokens,
			"codingagent/longcontent: plugin recall token budget"),
		gate: flag.String("gate", "",
			"codingagent/longcontent: compare against this baseline file, or a directory holding it; exit 1 on regression"),
		update:      flag.Bool("update-baseline", false, "codingagent/longcontent: write the redacted report to the baseline directory"),
		baselineDir: flag.String("baseline-dir", "bench/baselines", "directory holding committed baselines"),
	}
}

// loadRunDataset loads a harness suite or prepares a classic one. A harness
// -data defaults to the committed coding-agent dataset.
func loadRunDataset(harness bool, suite, data, sessionDoc, holdout, backend string, limit int, distill bool,
) (*bench.Dataset, *bench.CodingAgentMeta, error) {
	if !harness {
		ds, err := prepareDataset(suite, data, sessionDoc, holdout, backend, limit, distill)
		return ds, nil, err
	}
	if data == "" {
		data = "bench/data/codingagent_v1.json"
	}
	return bench.LoadHarnessSuite(suite, data)
}

// useFakeEmbedder resolves -embedder: fake forces the offline embedder; empty
// uses it only when no endpoint is configured.
func useFakeEmbedder(flagValue string) (bool, error) {
	switch flagValue {
	case bench.EmbedderFake:
		return true, nil
	case "":
		return os.Getenv("MEMINI_EMBED_BASE_URL") == "", nil
	default:
		return false, fmt.Errorf("unknown -embedder %q (want %s)", flagValue, bench.EmbedderFake)
	}
}

// enableQueryRewrite turns on LLM query expansion for the hybrid system.
func enableQueryRewrite(opts *bench.SystemOpts) error {
	client, err := llm.New(llm.API(os.Getenv("MEMINI_LLM_API")), llm.Config{
		BaseURL: os.Getenv("MEMINI_LLM_BASE_URL"),
		APIKey:  os.Getenv("MEMINI_LLM_API_KEY"),
		Model:   os.Getenv("MEMINI_LLM_MODEL"),
	})
	if err != nil {
		return err
	}
	opts.QueryRewrite = true
	opts.Answerer = client
	fmt.Fprintf(os.Stderr, "query-rewrite: model %s via %s\n",
		os.Getenv("MEMINI_LLM_MODEL"), os.Getenv("MEMINI_LLM_BASE_URL"))
	return nil
}

// splitList splits a comma-separated list, dropping blank entries.
func splitList(csv string) []string {
	var out []string
	for c := range strings.SplitSeq(csv, ",") {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}
