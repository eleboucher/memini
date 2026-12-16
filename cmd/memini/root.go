package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/spf13/cobra"

	"github.com/eleboucher/memini/internal/api/rest"
	"github.com/eleboucher/memini/internal/api/ui"
	"github.com/eleboucher/memini/internal/apiauth"
	"github.com/eleboucher/memini/internal/chunk"
	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/logging"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/rerank"
	"github.com/eleboucher/memini/internal/search"
	"github.com/eleboucher/memini/internal/server"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/postgres"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
	"github.com/eleboucher/memini/internal/version"

	mcpapi "github.com/eleboucher/memini/internal/api/mcp"
)

var rootCmd = &cobra.Command{
	Use:           "memini",
	Short:         "memini — a memory service for AI agents",
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runServer,
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

func runServer(cmd *cobra.Command, _ []string) error {
	// Checked first, before config.Load(): a deleted knob set here means the
	// operator's env still expects the old opt-in shared-scope model, which
	// no longer exists — booting as if it were never set would silently drop
	// that expectation. Deliberately NOT inside config.Load() itself: `memini
	// migrate scopes` (cmd/memini/migrate.go) also calls config.Load() and
	// needs MEMINI_GLOBAL_NAMESPACE readable to print its own adoption
	// instructions, so gating Load() would deadlock the one command that
	// handles this migration. See config.FatalDeprecatedVars for the full
	// rationale.
	if fatal := config.FatalDeprecatedVars(); len(fatal) > 0 {
		return errors.New(strings.Join(fatal, "\n"))
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := logging.New(cfg.LogLevel, cfg.LogFormat)
	log.Info("starting memini",
		"version", version.String(),
		"backend", cfg.Backend,
		"llm_enabled", cfg.LLMEnabled(),
		"default_namespace", cfg.DefaultNamespace,
		"namespace_source", string(cfg.NamespaceSrc),
	)

	for _, w := range config.DeprecationWarnings() {
		log.Warn("deprecated configuration", "detail", w)
	}

	if cfg.NamespaceSrc != config.NamespaceFromEnv {
		log.Warn("default namespace derived from server's cwd — likely wrong in HTTP mode. "+
			"Set X-Memini-Namespace on every request (plugin does this) or set MEMINI_DEFAULT_NAMESPACE",
			"namespace", cfg.DefaultNamespace, "source", cfg.NamespaceSrc)
	}
	if cfg.MCPMaxTokens > 0 {
		log.Info("MCP recall, briefing and list results are cut at a token budget when a call passes no max_tokens; "+
			"MEMINI_MCP_MAX_TOKENS=0 turns it off", "max_tokens", cfg.MCPMaxTokens)
	}

	ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// One registry shared by the service stack (app/store/embed metrics) AND
	// the HTTP server's /metrics handler. Without this the two would create
	// independent registries and every series registered on the service one
	// would be invisible at /metrics.
	reg := prometheus.NewRegistry()

	svc, st, deps, joinWorkers, cleanup, err := buildServiceStack(ctx, cfg, log, reg)
	if err != nil {
		return err
	}
	defer cleanup()
	defer joinWorkers()

	srv, err := newServer(cfg, svc, st, deps, log, reg)
	if err != nil {
		return err
	}

	return srv.Run(ctx)
}

// newServer mounts the REST API, MCP handler, and optional admin UI onto a
// fresh server and returns it ready to Run. Kept separate from runServer so
// integration tests exercise the exact same HTTP wiring without re-running the
// process bootstrap. reg must be the same registry the service stack writes
// to, otherwise /metrics exposes only HTTP-side series and every
// app/store/embed collector stays invisible.
func newServer(
	cfg *config.Config, svc *service.Service, st store.Store, deps *server.DepTracker,
	log *slog.Logger, reg *prometheus.Registry,
) (*server.Server, error) {
	srv := server.New(server.Options{
		Addr:            cfg.HTTPAddr,
		ShutdownTimeout: cfg.ShutdownTimeout,
		APIKey:          cfg.APIKey,
		MetricsAddr:     cfg.MetricsAddr,
		UIAddr:          cfg.UIAddr,
	}, log, reg)
	srv.SetReady(func(ctx context.Context) error { return st.Ping(ctx) })
	srv.SetDeps(deps)
	srv.SetRepairStats(svc.RepairBacklog)
	srv.SetLLMConfigured(cfg.LLMEnabled())
	srv.SetRerankConfigured(cfg.RerankEnabled())

	// keyStore is nil for a backing store that predates APIKeyStore (a driver
	// that hasn't run the api_keys migration); both the REST and MCP surfaces
	// degrade to admin-key-only auth in that case — see apiauth.Config.
	keyStore, _ := st.(store.APIKeyStore)

	// fileKeys (K2b) is loaded exactly once here, at boot — see
	// config.Config.APIKeysFile's doc for the format and why there's no live
	// reload. A malformed/invalid file is fatal to boot (fail loud): every
	// validation error names this file and the offending entry (see
	// apiauth.LoadFileKeys). cfg.APIKeysFile == "" is a complete no-op:
	// fileKeys stays nil and every downstream apiauth.Config behaves exactly
	// as it did before this field existed.
	var fileKeys *apiauth.FileKeySet
	if cfg.APIKeysFile != "" {
		fk, ferr := apiauth.LoadFileKeys(cfg.APIKeysFile)
		if ferr != nil {
			return nil, ferr
		}
		fileKeys = fk
		// A file key with the same name as an existing DB row doesn't delete
		// or edit that row — it just always wins at auth time (file checked
		// before the table, apiauth.Config.Authenticate). Surface that as a
		// boot-time warning rather than silently shadowing it, so an operator
		// notices the DB row is now dead weight. The check is ADVISORY: a
		// ListAPIKeys failure here is logged and boot continues — matching
		// apiauth's tableNonEmpty, which absorbs an error on the very same
		// query rather than failing the request (see ShadowedDBKeyNames' doc).
		switch shadowed, serr := fk.ShadowedDBKeyNames(context.Background(), keyStore); {
		case serr != nil:
			log.Warn("could not check the declarative api keys file for shadowed db-stored keys; "+
				"continuing boot — any same-named db key is silently unused until this is re-checked",
				"file", cfg.APIKeysFile, "error", serr)
		case len(shadowed) > 0:
			log.Warn("declarative api keys file shadows existing db-stored keys by name; "+
				"the file entry wins at auth time and the db row is unused until removed",
				"file", cfg.APIKeysFile, "shadowed_keys", shadowed)
		}
	}

	// One shared apiauth.Config for both HTTP surfaces: Config is a value
	// type but its table-emptiness cache lives behind a pointer (see
	// apiauth.Config's doc), so handing REST and MCP their own independent
	// New(...) call would give each an UNSHARED cache — a REST key mutation's
	// Invalidate() (apikeys.go) would never reach MCP's copy, leaving /mcp
	// accepting unauthenticated requests for up to keyTableCacheTTL after the
	// first key is created via REST. Building it once here and passing this
	// exact value to both keeps the cache (and Invalidate's reach) shared.
	keyAuth := apiauth.New(cfg.APIKey, keyStore).WithFileKeys(fileKeys).WithStrictNamespaces(cfg.KeyNamespacesStrict)

	// Asked of the auth policy itself rather than of cfg.APIKey: a keys file
	// or a named key in the store closes the API just as the env key does.
	if _, open, _ := keyAuth.Authenticate(context.Background(), ""); open && !loopbackAddr(cfg.HTTPAddr) {
		log.Warn("no API key is configured (MEMINI_API_KEY, MEMINI_API_KEYS_FILE or a named key) " +
			"and the listen address is not loopback: the full API (including deletes and " +
			"cross-namespace reads) is open to anyone who can reach the port")
	}

	var crossOrigin *http.CrossOriginProtection
	if cfg.CrossOriginProtection {
		crossOrigin = http.NewCrossOriginProtection()
		for _, origin := range cfg.TrustedOriginList() {
			if err := crossOrigin.AddTrustedOrigin(origin); err != nil {
				return nil, fmt.Errorf("MEMINI_TRUSTED_ORIGINS: %w", err)
			}
		}
	}

	limiter := apiauth.NewLimiter(cfg.KeyMaxInFlight, cfg.KeyRatePerMinute)

	rest.New(svc, rest.AuthConfig{
		APIKey:           cfg.APIKey,
		APIKeyStore:      keyStore,
		FileKeys:         fileKeys,
		KeyAuth:          &keyAuth,
		NamespaceHeader:  config.DefaultNamespaceHeader,
		DefaultNamespace: cfg.DefaultNamespace,
		HomeHeader:       config.DefaultHomeHeader,
		RequestTimeout:   cfg.RequestTimeout,
		CrossOrigin:      crossOrigin,
		ClientDefaults:   cfg.ClientDefaults,
		InjectMinScore:   injectMinScore(cfg),

		AdminOnlyMaintenance: cfg.AdminOnlyMaintenance,
		ReadOnlyDenyAnswer:   cfg.ReadOnlyDenyAnswer,
		Limiter:              limiter,
	}).Mount(srv.Router())

	mcpHandler := mcpapi.HTTPHandlerWithAuth(svc, config.DefaultNamespaceHeader, cfg.DefaultNamespace,
		config.DefaultHomeHeader, keyAuth, append(mcpServerOptions(cfg), mcpapi.WithLimiter(limiter))...)
	srv.Router().Handle("/mcp", mcpHandler)
	srv.Router().Handle("/mcp/*", mcpHandler)

	if cfg.UIEnabled {
		dedicated := cfg.UIAddr != "" && cfg.UIAddr != cfg.HTTPAddr
		spa, err := ui.Handler()
		if err != nil {
			return nil, fmt.Errorf("mount ui: %w", err)
		}
		srv.MountUI(spa)
		if dedicated {
			log.Info("admin UI served on dedicated listener", "addr", cfg.UIAddr)
		} else {
			log.Info("admin UI mounted at /")
		}
	}

	return srv, nil
}

// mcpServerOptions maps the MCP settings onto the options every MCP server is
// built with.
func mcpServerOptions(cfg *config.Config) []mcpapi.ServerOption {
	return append([]mcpapi.ServerOption{
		mcpapi.WithToolTimeout(cfg.RequestTimeout),
		mcpapi.WithReadOnlyDenyAnswer(cfg.ReadOnlyDenyAnswer),
	}, mcpOutputOptions(cfg)...)
}

// mcpOutputOptions are the MCP output settings shared by the HTTP and stdio
// servers. The tool timeout is not among them: stdio has never had one.
func mcpOutputOptions(cfg *config.Config) []mcpapi.ServerOption {
	return []mcpapi.ServerOption{
		mcpapi.WithDefaultMaxTokens(cfg.MCPMaxTokens),
		mcpapi.WithListMaxLimit(cfg.MCPListMaxLimit),
		mcpapi.WithHistoryMax(cfg.MCPHistoryMax),
		mcpapi.WithCompactText(cfg.MCPCompactText),
	}
}

// configureStore installs the metrics sink and the per-memory revision cap
// on a store that supports them.
func configureStore(st store.Store, m store.Metrics, cfg *config.Config) {
	if sm, ok := st.(interface{ SetMetrics(store.Metrics) }); ok {
		sm.SetMetrics(m)
	}
	if rc, ok := st.(interface{ SetRevisionCap(int) }); ok {
		rc.SetRevisionCap(cfg.RevisionMaxPerMemory)
	}
}

// buildServiceStack constructs the store, embedder, service, and starts
// background workers. Returns the service, the store, a dependency tracker
// recording embedder/LLM call outcomes (feeds GET /healthz?verbose=1; wire
// it via server.SetDeps), a join function for workers, and a cleanup
// function that closes the store. reg is the shared Prometheus registry the
// service-side metrics are written to; the HTTP server reads from the same
// registry to expose them at /metrics.
func buildServiceStack(
	ctx context.Context, cfg *config.Config, log *slog.Logger, reg *prometheus.Registry,
) (*service.Service, store.Store, *server.DepTracker, func(), func(), error) {
	dims, err := startDimsMigration(ctx, cfg, log)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}

	// openStore (not buildStore): the embed-model reconciliation below needs the
	// embedder to re-embed on a model change, which the buildStore guard can't do.
	st, err := openStore(ctx, cfg)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}

	warnEmbeddingWidth(ctx, st, cfg.EmbedDims, log)

	deps := server.NewDepTracker()

	metricsImpl := newConsolidateMetrics(reg)

	embedder, embedGate, err := buildGatedEmbedder(cfg, log, metricsImpl.EmbedInFlight, metricsImpl)
	if err != nil {
		_ = st.Close()
		return nil, nil, nil, nil, nil, err
	}

	configureStore(st, metricsImpl, cfg)
	if em, ok := embedder.(interface{ SetMetrics(embed.Metrics) }); ok {
		em.SetMetrics(metricsImpl)
	}
	embedder = embed.Instrument(embedder, outerBackendLabel(embedder), metricsImpl)
	// Outermost wrap: every Embed call from here on (service pipeline, the
	// reconcile/backfill/dedup jobs below, and the boot probe) feeds the
	// dependency tracker that verbose healthz reads.
	embedder = recordingEmbedder{Embedder: embedder, deps: deps}

	// The dims migration's data phase: every memory gets a vector at the new
	// width, the model is recorded, and the marker clears. Runs before the
	// model reconciliation so a width change with a model change underneath is
	// covered by this one unconditional pass (reconcileEmbedModel then finds
	// the recorded model already matching and no-ops).
	if err := reconcileVectors(ctx, st, embedder, cfg, dims, log); err != nil {
		_ = st.Close()
		return nil, nil, nil, nil, nil, err
	}

	// Boot probe: surface an unreachable embeddings endpoint in the startup
	// log immediately rather than on the first write. Skipped when no
	// endpoint is configured (embed.Disabled) — there is nothing to reach.
	if cfg.EmbedBaseURL != "" {
		if err := probeEmbedder(ctx, embedder, cfg.EmbedDimsStrict, log); err != nil {
			_ = st.Close()
			return nil, nil, nil, nil, nil, err
		}
	}

	homeSince, err := personalToHomeSince(ctx, st, cfg)
	if err != nil {
		_ = st.Close()
		return nil, nil, nil, nil, nil, err
	}
	var svcOpts []service.Option
	var chatClient llm.Client
	if cfg.LLMEnabled() {
		extraBody, err := cfg.LLMExtraBodyMap()
		if err != nil {
			_ = st.Close()
			return nil, nil, nil, nil, nil, err
		}
		extraHeaders, err := cfg.LLMExtraHeadersMap()
		if err != nil {
			_ = st.Close()
			return nil, nil, nil, nil, nil, err
		}
		client, err := llm.New(llm.API(cfg.LLMAPI), llm.Config{
			BaseURL: cfg.LLMBaseURL, APIKey: cfg.LLMAPIKey, Model: cfg.LLMModel, DistillModel: cfg.DistillModel,
			Timeout:   cfg.LLMTimeout,
			MaxTokens: cfg.LLMMaxTokens, ExtraBody: extraBody, ExtraHeaders: extraHeaders,
		})
		if err != nil {
			_ = st.Close()
			return nil, nil, nil, nil, nil, err
		}
		chatClient = recordingLLM{Client: client, deps: deps}
		// The distiller is shared by write-time distillation and the batch
		// promoter, so wire it whenever an LLM is configured — not only when the
		// promoter is on, or MEMINI_PROMOTE_INTERVAL=0 would silently disable
		// distill-on-write too.
		svcOpts = append(svcOpts, service.WithConsolidator(chatClient), service.WithAnswerer(chatClient),
			service.WithDistiller(chatClient))
		log.Info("LLM consolidation + answering enabled",
			"api", cfg.LLMAPI, "model", cfg.LLMModel, "mode", cfg.ConsolidateMode)
		if consolidateGateOpen(cfg) {
			log.Info("MEMINI_CONSOLIDATE_MIN_SCORE is at or below the lowest score a unit-norm embedding can produce, "+
				"so every durable write with a neighbour asks the LLM; see memini_consolidate_gate_total and the "+
				"setting's reference entry for values to try",
				"min_score", cfg.ConsolidateMinScore, "floor", service.ConsolidateScoreFloor)
		}
	}
	// Promotion self-selects its engine: the LLM distiller when configured, the
	// marker extractor otherwise. Wired outside the LLM block so LLM-less
	// deployments get the usage-earned backstop too.
	if cfg.PromoteInterval > 0 {
		svcOpts = append(svcOpts, service.WithPromoteMinAccess(cfg.PromoteMinAccess))
		log.Info("episodic→semantic promotion enabled",
			"interval", cfg.PromoteInterval, "min_access", cfg.PromoteMinAccess)
	}
	warnRerankContextUnused(cfg, log)
	if cfg.RerankEnabled() {
		reranker, name, err := buildReranker(cfg, chatClient, log, metricsImpl.RerankInFlight)
		if err != nil {
			_ = st.Close()
			return nil, nil, nil, nil, nil, err
		}
		if reranker != nil {
			// Outermost wrap: every recall-path Rerank call feeds the dependency
			// tracker that verbose healthz reads under the "reranker" key.
			reranker = recordingReranker{Reranker: reranker, deps: deps}
			warnRerankPoolZero(cfg, log)
			svcOpts = append(svcOpts,
				service.WithReranker(reranker, name),
				service.WithRerankTimeout(cfg.RerankTimeout),
				service.WithRerankPool(cfg.RerankPool),
				service.WithPromptRerank(cfg.RerankPrompt),
				service.WithRerankTruncation(rerankTruncates(cfg)),
			)
			// With the score gate on, an empty rerank result is the gate's
			// verdict ("nothing relevant"), not a backend pathology — recall
			// must return empty instead of falling back to ungated composite
			// order. config.validate() already refused RerankMinScore on the
			// LLM backend, so this is cross-encoder-only by construction.
			if cfg.RerankMinScore > 0 {
				svcOpts = append(svcOpts, service.WithRerankEmptyVerdict())
			}
		}
	}
	if cfg.RankingMode == config.RankingAnchored {
		svcOpts = append(svcOpts, service.WithAnchoredRanking(cfg.AnchoredMinScore))
	}
	svcOpts = append(svcOpts,
		service.WithShortTermCap(cfg.ShortTermCap),
		service.WithConsolidateMode(service.ConsolidateMode(cfg.ConsolidateMode)),
		service.WithConsolidateMinScore(cfg.ConsolidateMinScore),
		service.WithQueryPrefix(cfg.EmbedQueryPrefix),
		service.WithScoreFusion(cfg.RecallFusionWeight),
		service.WithCascade(cfg.Cascade),
		service.WithWriteDedup(cfg.WriteDedupScore, service.WriteDedupAction(cfg.WriteDedupAction)),
		service.WithSplitDedupLLMMerge(cfg.SplitDedupLLMMerge),
		service.WithCorroboration(defaultCorroborateMinScore),
		service.WithContradictionDownrank(contradictMinScore(cfg)),
		service.WithTemporalTargeting(defaultTemporalBoost, search.RegexAnchorExtractor{}),
		service.WithRecallEmbedTimeout(cfg.RecallEmbedTimeout),
		service.WithRecallRewriteTimeout(cfg.RecallRewriteTimeout),
		service.WithWriteEmbedTimeout(cfg.WriteEmbedTimeout),
		service.WithBackgroundEmbedTimeout(cfg.BackgroundEmbedTimeout),
		service.WithDistillTimeout(cfg.DistillTimeout),
		service.WithRecallMinScore(cfg.RecallMinScore),
		service.WithBudgetPacking(cfg.RecallBudgetPacking),
		service.WithMMR(cfg.RecallMMRLambda),
		service.WithRecallMinSemanticScore(cfg.RecallMinSemanticScore),
		service.WithRecallSemanticReserve(cfg.RecallSemanticReserve),
		service.WithImportancePoolReserve(cfg.RecallImportanceReserve),
		service.WithImportancePoolMin(cfg.RecallImportanceMin),
		service.WithTurnEchoWindow(cfg.TurnEchoWindow),
		service.WithEpisodicMinChars(cfg.EpisodicMinChars),
		service.WithClassifyMaxChars(cfg.ClassifyMaxChars),
		service.WithEmbedMaxItemChars(noticeEmbedCap(cfg)),
		service.WithPromoteWholeMaxChars(cfg.PromoteWholeMaxChars),
		service.WithEventLog(cfg.ActivityLog),
		service.WithHandoffSameKeyOnly(cfg.HandoffSameKeyOnly),
		// Write-time fact building self-selects: distill (LLM) no-ops without a
		// consolidator; extract (heuristic) only fires when no LLM is configured.
		service.WithDistillOnWrite(cfg.DistillOnWrite),
		service.WithDistillBatch(cfg.DistillBatchTokens, cfg.DistillBatchMaxAge),
		service.WithExtractOnWrite(cfg.DistillOnWrite),
		service.WithExtractStrict(cfg.ExtractStrict),
		service.WithPersonalFactsToHome(homeSince),
		service.WithFactKeys(cfg.EmbedFactKeys),
		service.WithMetrics(metricsImpl),
	)
	// Spaced-repetition stability is a process-global tuning constant (peer to
	// the fixed retention half-life it modulates), read at ranking time by
	// memory.Quality — set it here from config rather than threading it through
	// every recall call.
	memory.StabilityK = cfg.StabilityK
	memory.AssessedSalienceWeight = cfg.AssessedSalienceWeight
	if cfg.ChunkEmbed {
		svcOpts = append(svcOpts, service.WithChunkEmbed(chunk.Config{
			Size:       cfg.ChunkSize,
			Overlap:    cfg.ChunkOverlap,
			MinContent: cfg.ChunkMinContent,
			MaxChunks:  cfg.ChunkMaxPerMemory,
		}))
		svcOpts = append(svcOpts, service.WithChunkScoreWeight(cfg.ChunkScoreWeight),
			service.WithChunkHeaders(cfg.ChunkContextHeaders))
		log.Info("chunked embedding on",
			"size", cfg.ChunkSize, "overlap", cfg.ChunkOverlap,
			"min_content", cfg.ChunkMinContent, "score_weight", cfg.ChunkScoreWeight,
			"context_headers", cfg.ChunkContextHeaders)
	}
	svc := service.New(st, embedder, svcOpts...)
	metricsImpl.SetBreakerState(svc.RecallBreakerState)

	workerCtx, stopWorkers := context.WithCancel(ctx)
	var workers sync.WaitGroup
	joinWorkers := func() {
		stopWorkers()
		workers.Wait()
		svc.WaitBackground()
	}
	workers.Go(func() { svc.StartConsolidator(workerCtx) })
	workers.Go(func() { svc.StartDistillBatcher(workerCtx) })
	workers.Go(func() { svc.RunPromoter(workerCtx, cfg.PromoteInterval) })
	// Drains the deferred-repair queue: a write that could not reach the
	// embedder commits its own "needs repair" state, and this worker re-embeds
	// it and replays the write-time enrichment it missed. Woken directly by a
	// degraded write, so the poll interval is only a backstop.
	workers.Go(func() { svc.RunRepairWorker(workerCtx, cfg.RepairPollInterval) })
	if embedGate != nil && cfg.EmbedKeepWarmInterval > 0 {
		log.Info("embedder keep-warm enabled", "interval", cfg.EmbedKeepWarmInterval)
		// A cold load is what the ping is for, so it gets the background budget.
		workers.Go(func() {
			embedGate.KeepWarm(workerCtx, cfg.EmbedKeepWarmInterval, cfg.BackgroundEmbedTimeout)
		})
	}
	// Runs durable background jobs (consolidation) from the job table, so a
	// restart loses none. Woken by the write that queues a job; the poll is a
	// backstop and falls back to its own default when the repair poll is off.
	workers.Go(func() { svc.RunJobWorker(workerCtx, cfg.RepairPollInterval) })
	// Rearms parked jobs and logs dead ones. Keeps its own default cadence
	// when MEMINI_BACKFILL_INTERVAL disables the repair sweeper.
	workers.Go(func() { svc.RunJobSweeper(workerCtx, cfg.BackfillInterval) })
	// The safety net behind it: re-arms repairs parked by a long outage, and
	// adopts rows that owe a vector but carry no repair state (written by a
	// release predating the repair columns, or by a path that bypasses
	// Remember). Falls back to the pre-repair backfill loop on a store with no
	// repair queue.
	workers.Go(func() { svc.RunRepairSweeper(workerCtx, cfg.BackfillInterval) })
	// Shares BackfillInterval with the embed backfill: both are the same kind of
	// job (repair an index the write path could not finish) and there is no
	// reason for an operator to tune them apart. No-op unless MEMINI_CHUNK_EMBED.
	workers.Go(func() { svc.RunChunkBackfill(workerCtx, cfg.BackfillInterval) })
	sweeper := maintenance.NewSweeper(st, log, maintenance.SweeperConfig{
		Interval:             cfg.SweepInterval,
		ShortTermCap:         cfg.ShortTermCap,
		TombstoneTTL:         cfg.TombstoneTTL,
		DemoteAfter:          cfg.DemoteAfter,
		ActivityRetention:    cfg.ActivityRetention,
		ActivityMaxRows:      cfg.ActivityMaxRows,
		RevisionMaxPerMemory: cfg.RevisionMaxPerMemory,
		RevisionMaxAge:       cfg.RevisionMaxAge,
		OnDemoted:            metricsImpl.Demoted,
	})
	workers.Go(func() { sweeper.Run(workerCtx) })
	if cfg.DedupInterval > 0 {
		dedupOpts := maintenance.DedupOptions{
			Similarity: cfg.DedupSimilarity,
			Tiers:      cfg.DedupTierList(),
		}
		if cfg.DedupLLMMerge && chatClient != nil {
			dedupOpts.Merger = chatClient
			log.Info("dedup LLM merge enabled", "model", cfg.LLMModel)
		}
		dedupJob := maintenance.NewDedupJob(st, embedder, metricsImpl, log, cfg.DedupInterval, dedupOpts)
		workers.Go(func() { dedupJob.Run(workerCtx) })
		log.Info("periodic dedup enabled",
			"interval", cfg.DedupInterval,
			"similarity", cfg.DedupSimilarity)
	}
	// Backfills LLM-assessed importance on durable memories that never got one.
	// Needs the chat client, so it stays off entirely when no LLM is configured.
	if cfg.AssessInterval > 0 && chatClient != nil {
		assessJob := maintenance.NewAssessJob(st, chatClient, log, cfg.AssessInterval, maintenance.AssessOptions{
			Batch:     cfg.AssessBatch,
			MaxPerRun: cfg.AssessMaxPerRun,
			MinAge:    cfg.AssessMinAge,
		})
		workers.Go(func() { assessJob.Run(workerCtx) })
		log.Info("periodic importance assessment enabled",
			"interval", cfg.AssessInterval,
			"max_per_run", cfg.AssessMaxPerRun)
	}

	cleanup := func() {
		if err := st.Close(); err != nil {
			log.Warn("closing store", "err", err)
		}
	}

	return svc, st, deps, joinWorkers, cleanup, nil
}

func loopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// rerankTruncates mirrors what the configured reranker actually cuts: bytes
// for the LLM backend, runes for the cross-encoder (whose per-document limit is
// tightened by the batch budget). A limit of 0 means nothing is ever cut.
func rerankTruncates(cfg *config.Config) func(string) bool {
	if cfg.RerankIsLLM() {
		limit := cfg.RerankLLMMaxDocChars
		return func(s string) bool { return limit > 0 && len(s) > limit }
	}
	limit := cfg.RerankMaxDocChars
	if b := cfg.RerankMaxBatchChars; b > 0 && (limit <= 0 || limit > b) {
		limit = b
	}
	return func(s string) bool { return limit > 0 && utf8.RuneCountInString(s) > limit }
}

// warnRerankPoolZero warns when a reranker is configured with a zero pool:
// it then only reorders the results recall already chose.
func warnRerankPoolZero(cfg *config.Config, log *slog.Logger) {
	if cfg.RerankEnabled() && cfg.RerankPool <= 0 {
		log.Warn("a reranker is configured but MEMINI_RERANK_POOL is 0: " +
			"it only reorders the results recall already chose and cannot surface a memory ranked below them. " +
			"Set MEMINI_RERANK_POOL (for example 25) to let it")
	}
}

// warnRerankContextUnused warns when MEMINI_RERANK_CONTEXT_TOKENS is set but no
// cross-encoder reranker is configured to apply it.
func warnRerankContextUnused(cfg *config.Config, log *slog.Logger) {
	if cfg.RerankContextTokens <= 0 {
		return
	}
	switch {
	case !cfg.RerankEnabled():
		log.Warn("MEMINI_RERANK_CONTEXT_TOKENS is set but no reranker is configured: it is ignored. " +
			"Set MEMINI_RERANK to a cross-encoder URL, or unset it")
	case cfg.RerankIsLLM():
		log.Warn("MEMINI_RERANK_CONTEXT_TOKENS has no effect with MEMINI_RERANK=llm: " +
			"it derives the cross-encoder's document cap only. " +
			"The LLM reranker is bounded by MEMINI_RERANK_LLM_MAX_DOC_CHARS")
	}
}

func buildReranker(cfg *config.Config, chat llm.Client, log *slog.Logger, onInFlight func(n int64)) (rerank.Reranker, string, error) {
	if cfg.RerankIsLLM() {
		if chat == nil {
			// An explicitly requested capability that cannot exist is a
			// misconfiguration, not a degraded mode: fail loud at startup.
			return nil, "", fmt.Errorf("MEMINI_RERANK=llm but no LLM is configured; set MEMINI_LLM_BASE_URL or unset MEMINI_RERANK")
		}
		log.Info("LLM recall reranking enabled (adds one LLM call per recall)",
			"model", cfg.LLMModel)
		return wrapRerank(rerank.NewLLM(chat, cfg.RerankLLMMaxDocChars), cfg.RerankMaxConcurrency, onInFlight, log, "llm"), "llm", nil
	}
	if cfg.RerankModel == "" {
		log.Warn("MEMINI_RERANK is set without MEMINI_RERANK_MODEL; the /rerank request omits the model field (backend-dependent behavior)")
	}
	ce, err := rerank.New(rerank.Config{
		BaseURL:       cfg.Rerank,
		Model:         cfg.RerankModel,
		APIKey:        cfg.RerankAPIKey,
		MaxDocChars:   cfg.RerankMaxDocChars,
		MaxQueryChars: cfg.RerankMaxQueryChars,
		MaxBatchChars: cfg.RerankMaxBatchChars,
		MinScore:      cfg.RerankMinScore,
	})
	if err != nil {
		return nil, "", err
	}
	log.Info("cross-encoder recall reranking enabled (adds one reranker call per recall)",
		"base_url", cfg.Rerank, "model", cfg.RerankModel, "min_score", cfg.RerankMinScore)
	return wrapRerank(ce, cfg.RerankMaxConcurrency, onInFlight, log, "cross_encoder"), "cross_encoder", nil
}

// consolidateGateOpen reports whether LLM consolidation runs with a gate that
// cannot skip a write whose nearest neighbour came from the vector search.
func consolidateGateOpen(cfg *config.Config) bool {
	return cfg.LLMEnabled() && cfg.ConsolidateMode != string(service.ConsolidateOff) &&
		cfg.ConsolidateMinScore <= service.ConsolidateScoreFloor
}

// wrapRerank applies the optional concurrency cap. max <= 0 is a no-op.
func wrapRerank(r rerank.Reranker, max int, onInFlight func(n int64), log *slog.Logger, name string) rerank.Reranker {
	if max <= 0 {
		return r
	}
	log.Info("rerank concurrency cap", "backend", name, "max_in_flight", max)
	return rerank.NewLimited(r, max, onInFlight)
}

// buildStore opens the configured store and verifies the recorded embedding
// model matches MEMINI_EMBED_MODEL (or an explicitly declared alias), so a
// silent model swap (same dims, vectors in an incomparable space) fails loudly
// instead of quietly degrading recall. The `reembed` command uses openStore
// directly to bypass this guard.
func buildStore(ctx context.Context, cfg *config.Config) (store.Store, error) {
	st, err := openStore(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := guardEmbedModel(ctx, st, cfg); err != nil {
		_ = st.Close()
		return nil, err
	}
	return st, nil
}

// injectMinScore is the default injection floor the handshake gives plugins
// when the built-in one does not fit the ranking mode: the anchored mode's own
// floor, or nil (keep the built-in default) in legacy mode.
func injectMinScore(cfg *config.Config) *float64 {
	if cfg.RankingMode != config.RankingAnchored {
		return nil
	}
	return &cfg.AnchoredInjectMinScore
}

// prepareSQLitePath acts on how the default database path was resolved (see
// config.resolveSQLitePath): it creates the per-user data directory the first
// time it is used, and says so when the working directory's memini.db is used
// because it already exists.
func prepareSQLitePath(cfg *config.Config) error {
	switch cfg.SQLitePathSrc {
	case config.SQLitePathFromDataDir:
		if err := os.MkdirAll(filepath.Dir(cfg.SQLitePath), 0o700); err != nil {
			return fmt.Errorf("creating the data directory for %s: %w (set MEMINI_SQLITE_PATH to choose another path)",
				cfg.SQLitePath, err)
		}
	case config.SQLitePathFromCwd:
		msg := "using memini.db in the working directory because it exists; " +
			"set MEMINI_SQLITE_PATH to its absolute path to use it from any directory"
		if dst := config.DataDirSQLitePath(); dst != "" {
			msg += ", or stop memini and move memini.db (with any memini.db-wal and memini.db-shm) to " + dst
		}
		logging.New(cfg.LogLevel, cfg.LogFormat).Info(msg)
	}
	return nil
}

// openStore opens the configured store without the embed-model guard.
func openStore(ctx context.Context, cfg *config.Config) (store.Store, error) {
	switch cfg.Backend {
	case config.BackendSQLite:
		var opts []sqlitevec.Option
		if cfg.RankingMode == config.RankingAnchored {
			opts = append(opts, sqlitevec.WithStopwordFilter())
		}
		if cfg.EmbedKeepRetired {
			// The width is checked by guardEmbedModel and changed by
			// switchVectorSet instead.
			opts = append(opts, sqlitevec.WithVectorResize())
		}
		if err := prepareSQLitePath(cfg); err != nil {
			return nil, err
		}
		return sqlitevec.Open(ctx, cfg.SQLitePath, cfg.EmbedDims, opts...)
	case config.BackendPostgres:
		// Both lists parsed cleanly in config validation.
		lists, _ := cfg.PostgresVchordListsValues()
		probes, _ := cfg.PostgresVchordProbesValues()
		pgOpts := []postgres.Option{
			postgres.WithKeywordRank(cfg.PostgresKeywordRank, cfg.PostgresKeywordRankNormalization),
			postgres.WithVchordLists(lists), postgres.WithVchordProbes(probes),
		}
		if cfg.EmbedKeepRetired {
			// The width is checked by guardEmbedModel and changed by
			// switchVectorSet instead.
			pgOpts = append(pgOpts, postgres.WithVectorResize())
		}
		return postgres.Open(ctx, cfg.PostgresDSN, cfg.EmbedDims, pgOpts...)
	default:
		return nil, fmt.Errorf("unknown backend %q", cfg.Backend)
	}
}

// personalToHomeSince returns when MEMINI_DISTILL_PERSONAL_TO_HOME was first
// enabled on st, recording now on the first boot with it on. Zero when the
// setting is off.
func personalToHomeSince(ctx context.Context, st store.Store, cfg *config.Config) (time.Time, error) {
	if !cfg.DistillPersonalToHome {
		return time.Time{}, nil
	}
	ms, ok := st.(store.MetaStore)
	if !ok {
		return time.Time{}, errors.New("MEMINI_DISTILL_PERSONAL_TO_HOME needs a store that keeps metadata")
	}
	v, err := ms.Meta(ctx, store.MetaPersonalToHomeSince)
	if err != nil {
		return time.Time{}, err
	}
	if v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return time.Time{}, fmt.Errorf("malformed %s %q: %w", store.MetaPersonalToHomeSince, v, err)
		}
		return t, nil
	}
	now := time.Now().UTC()
	return now, ms.SetMeta(ctx, store.MetaPersonalToHomeSince, now.Format(time.RFC3339Nano))
}

// reconcileVectors brings the stored vectors in line with the configured
// embedder at startup: it finishes a dims migration whose schema phase ran,
// then reconciles the embedding model.
func reconcileVectors(
	ctx context.Context, st store.Store, embedder embed.Embedder, cfg *config.Config, dims dimsPlan, log *slog.Logger,
) error {
	if dims.Migrate || dims.Resume {
		if err := finishDimsMigration(ctx, st, embedder, cfg, dims, log); err != nil {
			return err
		}
	}
	return reconcileEmbedModel(ctx, st, embedder, cfg, log)
}

// startDimsMigration runs the schema phase of a dims migration at startup:
// a configured embedding width that differs from the store's requires the
// vector index to be rebuilt before the store can open at all (Open guards the
// width). Plan first, never mutating without the opt-in, then rebuild; the data
// phase (finishDimsMigration) runs once the embedder exists.
func startDimsMigration(ctx context.Context, cfg *config.Config, log *slog.Logger) (dimsPlan, error) {
	dims, err := planEmbedDims(ctx, cfg)
	if err != nil {
		return dims, err
	}
	if err := guardEmbedDims(dims, cfg, cfg.ReembedOnDimsChange); err != nil {
		return dims, err
	}
	if dims.Migrate || dims.Resume {
		// The migration's transactions need SQLite's temporary directory to be
		// writable; sqlite-vec masks a failure there as a generic SQLITE_ERROR,
		// so check before the first transaction runs.
		if err := checkTempDirWritable(cfg); err != nil {
			return dims, err
		}
	}
	if !dims.Migrate {
		return dims, nil
	}
	log.Warn("embedding dims changed; rebuilding the vector index at startup "+
		"(MEMINI_REEMBED_ON_DIMS_CHANGE is set) — every stored vector is dropped and every memory re-embedded",
		"from", dims.Stored, "to", dims.Configured)
	if err := beginDimsMigration(ctx, cfg, dims.Configured); err != nil {
		// A concurrent migration (another replica or a reembed run) may have
		// completed between the probe and here. Re-plan once: a store that
		// converged (width at the target, no marker — the marker only clears
		// after a full re-embed) needs no rebuild or re-embed from this
		// process; any other state keeps the error.
		if plan2, err2 := planEmbedDims(ctx, cfg); err2 == nil && !plan2.Migrate && !plan2.Resume {
			log.Info("embedding-dims migration already converged (concurrent run); proceeding")
			return plan2, nil
		}
		return dims, err
	}
	return dims, nil
}

// dimsPlan is the outcome of matching the configured embedding width against
// the width the store's vectors were built with, and what the caller must do
// around opening the store. A width change is a migration, not a rename:
// every stored vector is dropped and recomputed, because vectors at the old
// width live in an incomparable space.
type dimsPlan struct {
	// Stored is the width the store's vectors were built with; 0 means a
	// fresh store with nothing recorded yet.
	Stored int
	// Configured is cfg.EmbedDims, the target width.
	Configured int
	// Migrate means the vector index must be rebuilt (the store's width
	// differs from the configured one). openStore rejects the store until the
	// rebuild has run.
	Migrate bool
	// Resume means an interrupted migration's re-embed still has to complete:
	// the schema already carries the target width, but the marker says the
	// vectors were never all rewritten.
	Resume bool
	// Marker is the in-progress migration's recorded value ("" when none).
	Marker string
}

// planEmbedDims matches the configured embedding width against the store's
// recorded width and reports what must happen before and after opening the
// store. It never mutates the store; the mutation is beginDimsMigration, and
// only guardEmbedDims has cleared it.
func planEmbedDims(ctx context.Context, cfg *config.Config) (dimsPlan, error) {
	plan := dimsPlan{Configured: cfg.EmbedDims}
	if cfg.EmbedKeepRetired {
		// The vector switch (switchVectorSet) handles a width change and keeps
		// the old vectors; rebuilding the index here first would drop them.
		return plan, nil
	}
	stored, err := probeEmbedDims(ctx, cfg)
	if err != nil {
		return plan, err
	}
	plan.Stored = stored
	marker, err := probeDimsMarker(ctx, cfg)
	if err != nil {
		return plan, err
	}
	plan.Marker = marker
	switch {
	case stored == 0 && marker == "":
		// Fresh store: openStore adopts the configured width.
	case marker != "":
		plan.Resume = true
		// A marker whose recorded width disagrees with the configuration
		// (external interference, or a config change mid-migration): rebuild
		// again so the store converges on the configured width.
		if stored != 0 && stored != cfg.EmbedDims {
			plan.Migrate = true
		}
	case stored != cfg.EmbedDims:
		plan.Migrate = true
	}
	return plan, nil
}

// guardEmbedDims enforces the opt-in for a dimensionality migration: without
// authorization a needed migration (or resume) is a hard error naming both
// widths and both escape hatches. With authorization it also demands a working
// embeddings endpoint up front — failing after the schema rebuild would leave
// the store vectorless with nothing left to rebuild it from.
func guardEmbedDims(plan dimsPlan, cfg *config.Config, authorized bool) error {
	if !plan.Migrate && !plan.Resume {
		return nil
	}
	if !authorized {
		if plan.Resume && !plan.Migrate {
			return fmt.Errorf("an embedding-dims migration is in progress (%s) but the opt-in is not set; "+
				"the store's vectors are incomplete until it finishes. Set MEMINI_REEMBED_ON_DIMS_CHANGE=true "+
				"to resume it at startup, or run `memini reembed --dims-changed --yes`", plan.Marker)
		}
		return embedDimsMismatchErr(plan.Stored, plan.Configured)
	}
	if cfg.EmbedBaseURL == "" {
		if plan.Migrate {
			return fmt.Errorf("the embedding width must change from %d to %d, which rebuilds the vector index "+
				"and re-embeds every memory, but no embeddings endpoint is configured; "+
				"set MEMINI_EMBED_BASE_URL before migrating", plan.Stored, plan.Configured)
		}
		return fmt.Errorf("an embedding-dims migration is in progress (%s) and must re-embed every memory, "+
			"but no embeddings endpoint is configured; set MEMINI_EMBED_BASE_URL", plan.Marker)
	}
	return nil
}

// embedDimsMismatchErr describes a stored-vs-configured embedding width
// conflict and the ways out, matching embedModelMismatchErr's shape.
func embedDimsMismatchErr(stored, configured int) error {
	return fmt.Errorf("store was created with %d embedding dims but is configured for %d; "+
		"vectors of different widths are not comparable, so the vector index must be rebuilt and every "+
		"memory re-embedded. Set MEMINI_EMBED_DIMS=%d to match the existing data, run "+
		"`memini reembed --dims-changed` to migrate, or set MEMINI_REEMBED_ON_DIMS_CHANGE=true to do it "+
		"automatically at startup (both drop the stored vectors)", stored, configured, stored)
}

// probeEmbedDims reports the width the configured store's vectors were built
// with (0 for a fresh store), per backend.
func probeEmbedDims(ctx context.Context, cfg *config.Config) (int, error) {
	switch cfg.Backend {
	case config.BackendSQLite:
		return sqlitevec.StoredDims(ctx, cfg.SQLitePath)
	case config.BackendPostgres:
		return postgres.StoredDims(ctx, cfg.PostgresDSN)
	default:
		return 0, fmt.Errorf("unknown backend %q", cfg.Backend)
	}
}

// probeDimsMarker reads the in-progress dims-migration marker, per backend.
func probeDimsMarker(ctx context.Context, cfg *config.Config) (string, error) {
	switch cfg.Backend {
	case config.BackendSQLite:
		return sqlitevec.DimsMigration(ctx, cfg.SQLitePath)
	case config.BackendPostgres:
		return postgres.DimsMigration(ctx, cfg.PostgresDSN)
	default:
		return "", fmt.Errorf("unknown backend %q", cfg.Backend)
	}
}

// beginDimsMigration runs the schema phase of the dimensionality migration:
// the vector index is rebuilt at dims and the migration marker recorded,
// atomically. The data phase (re-embed + record model + clear marker) belongs
// to finishDimsMigration, which runs once an embedder exists.
func beginDimsMigration(ctx context.Context, cfg *config.Config, dims int) error {
	switch cfg.Backend {
	case config.BackendSQLite:
		return sqlitevec.RetargetDims(ctx, cfg.SQLitePath, dims)
	case config.BackendPostgres:
		return postgres.RetargetDims(ctx, cfg.PostgresDSN, dims)
	default:
		return fmt.Errorf("unknown backend %q", cfg.Backend)
	}
}

// clearDimsMarker removes the migration marker after the migration's re-embed
// has completed for every memory.
func clearDimsMarker(ctx context.Context, cfg *config.Config) error {
	switch cfg.Backend {
	case config.BackendSQLite:
		return sqlitevec.ClearDimsMigration(ctx, cfg.SQLitePath)
	case config.BackendPostgres:
		return postgres.ClearDimsMigration(ctx, cfg.PostgresDSN)
	default:
		return fmt.Errorf("unknown backend %q", cfg.Backend)
	}
}

// finishDimsMigration completes the dimensionality migration's data phase:
// re-embed every memory at the new width, record the embedding model, and
// clear the marker. On any failure the marker stays — the next startup (or a
// re-run of `memini reembed --dims-changed`) sees it and resumes, rather than
// serving a half-migrated store.
func finishDimsMigration(
	ctx context.Context, st store.Store, embedder embed.Embedder,
	cfg *config.Config, plan dimsPlan, log *slog.Logger,
) error {
	rep, err := maintenance.Reembed(ctx, st, embedder, nil, 0, reembedIndexText(cfg), nil)
	if err != nil {
		return fmt.Errorf("dims migration re-embed: %w (the migration is recorded; re-run or restart "+
			"with MEMINI_REEMBED_ON_DIMS_CHANGE=true to resume it)", err)
	}
	ems, ok := st.(store.EmbedModelStore)
	if !ok {
		return fmt.Errorf("dims migration re-embedded %d memories but the store does not record its embedding model", rep.Reembedded)
	}
	if err := ems.SetEmbedModel(ctx, cfg.EmbedModel); err != nil {
		return fmt.Errorf("re-embedded %d memories but recording the model failed: %w", rep.Reembedded, err)
	}
	if err := clearDimsMarker(ctx, cfg); err != nil {
		return fmt.Errorf("re-embedded %d memories but clearing the migration marker failed: %w", rep.Reembedded, err)
	}
	log.Info("embedding-dims migration complete",
		"from", plan.Stored, "to", plan.Configured,
		"memories", rep.Reembedded, "namespaces", rep.Namespaces, "model", cfg.EmbedModel)
	return nil
}

// guardEmbedModel records the configured embedding model on a fresh store and,
// on an existing one, refuses to proceed when it differs from what the vectors
// were produced with. An explicitly declared alias is an operator-approved
// rename and updates the label without embedding. A pre-existing store with no
// recorded model adopts the current one (it is the best guess available).
// Stores that don't track the model are left untouched.
func guardEmbedModel(ctx context.Context, st store.Store, cfg *config.Config) error {
	ems, ok := st.(store.EmbedModelStore)
	if !ok {
		return nil
	}
	recorded, err := ems.EmbedModel(ctx)
	if err != nil {
		return err
	}
	if recorded == "" {
		if err := ems.SetEmbedModel(ctx, cfg.EmbedModel); err != nil {
			return err
		}
		recorded = cfg.EmbedModel
	}
	if recorded != cfg.EmbedModel {
		if !embedModelAliasMatches(recorded, cfg) {
			return embedModelMismatchErr(recorded, cfg.EmbedModel)
		}
		if err := ems.SetEmbedModel(ctx, cfg.EmbedModel); err != nil {
			return err
		}
	}
	live, switching, err := needsVectorSwitch(ctx, st, cfg)
	if err != nil || !switching {
		return err
	}
	return fmt.Errorf("the stored vectors are %s but MEMINI_EMBED_MODEL and MEMINI_EMBED_DIMS ask for %s/%d, "+
		"or a switch between them did not finish; run `memini reembed --yes` or start the server with "+
		"MEMINI_REEMBED_ON_MODEL_CHANGE=true to switch, keeping the current vectors", live, cfg.EmbedModel, cfg.EmbedDims)
}

func embedModelAliasMatches(recorded string, cfg *config.Config) bool {
	return slices.Contains(cfg.EmbedModelAliasList(), recorded)
}

// embedModelMismatchErr describes a recorded-vs-configured embedding model
// conflict and the three ways out (match the env, re-embed once, or opt into
// automatic re-embedding).
func embedModelMismatchErr(recorded, configured string) error {
	return fmt.Errorf("store was created with embedding model %q but is configured for %q; "+
		"vectors from different models are not comparable, so recall would silently degrade. "+
		"Set MEMINI_EMBED_MODEL=%s to match the existing data, run `memini reembed` to re-embed "+
		"every memory under %q, or set MEMINI_REEMBED_ON_MODEL_CHANGE=true to re-embed automatically "+
		"at startup (add MEMINI_EMBED_KEEP_RETIRED=true to keep the current vectors for switching back)",
		recorded, configured, recorded, configured)
}

// reconcileEmbedModel handles an embedding-model change for the long-running
// server, where an embedder is available. It adopts the configured model on a
// fresh store, and on a changed model either re-embeds every memory in place
// (when MEMINI_REEMBED_ON_MODEL_CHANGE is set) or refuses to start. Stores that
// don't track the model are left untouched.
func reconcileEmbedModel(
	ctx context.Context, st store.Store, embedder embed.Embedder, cfg *config.Config, log *slog.Logger,
) error {
	ems, ok := st.(store.EmbedModelStore)
	if !ok {
		return nil
	}
	recorded, err := ems.EmbedModel(ctx)
	if err != nil {
		return err
	}
	if recorded == "" {
		if err := ems.SetEmbedModel(ctx, cfg.EmbedModel); err != nil {
			return err
		}
		recorded = cfg.EmbedModel
	}
	if cfg.EmbedKeepRetired {
		if recorded != cfg.EmbedModel && embedModelAliasMatches(recorded, cfg) {
			if err := ems.SetEmbedModel(ctx, cfg.EmbedModel); err != nil {
				return fmt.Errorf("recording embedding model alias rename: %w", err)
			}
		}
		return reconcileKeptVectors(ctx, st, embedder, cfg, log)
	}
	if recorded == cfg.EmbedModel {
		return nil
	}
	if embedModelAliasMatches(recorded, cfg) {
		if err := ems.SetEmbedModel(ctx, cfg.EmbedModel); err != nil {
			return fmt.Errorf("recording embedding model alias rename: %w", err)
		}
		log.Warn("embedding model alias accepted; relabeling stored vectors without re-embedding",
			"from", recorded, "to", cfg.EmbedModel)
		return nil
	}
	if !cfg.ReembedOnModelChange {
		return embedModelMismatchErr(recorded, cfg.EmbedModel)
	}
	if cfg.EmbedBaseURL == "" {
		return fmt.Errorf("MEMINI_REEMBED_ON_MODEL_CHANGE is set and the model changed from %q to %q, "+
			"but no embeddings endpoint is configured; set MEMINI_EMBED_BASE_URL", recorded, cfg.EmbedModel)
	}
	// The re-embed's SQLite transactions need the temporary directory to be
	// writable; sqlite-vec masks a failure there as a generic SQLITE_ERROR.
	if err := checkTempDirWritable(cfg); err != nil {
		return err
	}
	log.Warn("embedding model changed; re-embedding every memory at startup "+
		"(MEMINI_REEMBED_ON_MODEL_CHANGE is set) — this blocks startup and calls the embeddings endpoint once per memory",
		"from", recorded, "to", cfg.EmbedModel)
	rep, err := maintenance.Reembed(ctx, st, embedder, nil, 0, reembedIndexText(cfg), nil)
	if err != nil {
		return fmt.Errorf("auto re-embed after model change: %w", err)
	}
	if err := ems.SetEmbedModel(ctx, cfg.EmbedModel); err != nil {
		return fmt.Errorf("re-embedded %d memories but recording the model failed: %w", rep.Reembedded, err)
	}
	log.Info("re-embedding complete",
		"memories", rep.Reembedded, "namespaces", rep.Namespaces, "model", cfg.EmbedModel)
	return nil
}

// noticeEmbedCap is the per-item rune cap the service reports against: the
// batcher's cap minus the document prefix, which WithDocumentPrefix prepends
// before the cap acts. 0 (no cap) stays 0; a cap the prefix swallows floors at 1.
// Without an embeddings endpoint nothing is embedded, so nothing is truncated
// and the cap is 0.
func noticeEmbedCap(cfg *config.Config) int {
	if cfg.EmbedBaseURL == "" || cfg.EmbedMaxItemChars <= 0 {
		return 0
	}
	return max(1, cfg.EmbedMaxItemChars-utf8.RuneCountInString(cfg.EmbedDocPrefix))
}

// reconcileKeptVectors is reconcileEmbedModel with MEMINI_EMBED_KEEP_RETIRED
// set: a change of model or width switches vector sets instead of re-embedding
// over the old vectors.
func reconcileKeptVectors(
	ctx context.Context, st store.Store, embedder embed.Embedder, cfg *config.Config, log *slog.Logger,
) error {
	live, switching, err := needsVectorSwitch(ctx, st, cfg)
	if err != nil || !switching {
		return err
	}
	if !cfg.ReembedOnModelChange {
		return guardEmbedModel(ctx, st, cfg)
	}
	if cfg.EmbedBaseURL == "" {
		return fmt.Errorf("MEMINI_REEMBED_ON_MODEL_CHANGE is set and the vectors must switch from %s to %s/%d, "+
			"but no embeddings endpoint is configured; set MEMINI_EMBED_BASE_URL", live, cfg.EmbedModel, cfg.EmbedDims)
	}
	// The switch re-embeds through SQLite transactions that need the temporary
	// directory to be writable; sqlite-vec masks a failure there as a generic
	// SQLITE_ERROR.
	if err := checkTempDirWritable(cfg); err != nil {
		return err
	}
	log.Warn("embedding model or width changed; switching vector sets at startup, keeping the current ones "+
		"(MEMINI_EMBED_KEEP_RETIRED) — this blocks startup and embeds every memory without a kept vector",
		"from", live.String(), "to", fmt.Sprintf("%s/%d", cfg.EmbedModel, cfg.EmbedDims))
	rep, err := switchVectorSet(ctx, st, embedder, cfg, log, nil)
	if err != nil {
		return fmt.Errorf("switching vector sets: %w", err)
	}
	log.Info("vector switch complete", "embedded", rep.Reembedded, "memories", rep.Total,
		"model", cfg.EmbedModel, "dims", cfg.EmbedDims)
	return nil
}

// buildEmbedder is buildGatedEmbedder for the one-shot commands, which report
// no metrics and run no keep-warm.
func buildEmbedder(cfg *config.Config, log *slog.Logger) (embed.Embedder, error) {
	embedder, _, err := buildGatedEmbedder(cfg, log, nil, nil)
	return embedder, err
}

// buildGatedEmbedder builds the embedder stack and also returns the gate every
// backend-bound call passes through, nil when no endpoint is configured. The
// server needs it to run keep-warm.
func buildGatedEmbedder(
	cfg *config.Config, log *slog.Logger, onInFlight func(n int64), calls embed.CallMetrics,
) (embed.Embedder, *embed.Gate, error) {
	if cfg.EmbedBaseURL == "" {
		log.Warn("no embeddings endpoint configured; writes are stored keyword-searchable only " +
			"and recall degrades to keyword-only search until MEMINI_EMBED_BASE_URL is set")
		return embed.Disabled{D: cfg.EmbedDims}, nil, nil
	}
	client, err := embed.NewOpenAI(embed.OpenAIConfig{
		BaseURL: cfg.EmbedBaseURL,
		APIKey:  cfg.EmbedAPIKey,
		Model:   cfg.EmbedModel,
		Dims:    cfg.EmbedDims,
	})
	if err != nil {
		return nil, nil, err
	}
	// Limited sits inside Batched and Cached so cache hits skip the slot.
	limited := embed.NewLimited(client, cfg.EmbedMaxConcurrency, onInFlight)
	if cfg.EmbedMaxConcurrency > 0 {
		log.Info("embed concurrency cap", "max_in_flight", cfg.EmbedMaxConcurrency)
	}
	// The gate wraps the limiter so its timings include time spent queued.
	gate := embed.NewGate(limited, embed.GateConfig{BackgroundMax: cfg.EmbedBackgroundConcurrency, Metrics: calls})
	batched := embed.NewBatched(gate, cfg.EmbedMaxBatch, cfg.EmbedMaxBatchChars, cfg.EmbedMaxItemChars)
	cached, err := embed.NewCached(batched, 4096)
	if err != nil {
		return nil, nil, err
	}
	return embed.WithDocumentPrefix(cached, cfg.EmbedDocPrefix), gate, nil
}

// Fixed internal defaults (no env override). The benchmark harness overrides the
// retrieval knobs via service.Option; production runs these baked values.
const (
	// Baked retrieval default (formerly MEMINI_TEMPORAL_BOOST). RecallMinScore
	// and RecallSemanticReserve are configurable again (see internal/config).
	defaultTemporalBoost = 0.40
	// defaultCorroborateMinScore gates corroboration routing (short-term write →
	// confidence growth on the durable fact it restates). Above the 0.664
	// nearest-neighbour ceiling the dedup bench measured for genuinely distinct
	// memories, while low enough to catch reworded restatements (in the
	// sqlitevec 1/(1+L2) score space 0.70 ≈ cosine 0.91). The action is mild
	// (one bounded confidence step per 24h), so a rare false positive costs
	// little.
	defaultCorroborateMinScore = 0.70
	// defaultContradictMinScore gates contradiction routing (fresh durable write
	// → invalidate the stale fact it contradicts). Reuses the write-dedup entry
	// score: bench/contradiction_test.go measured 0 restatement and 0 distinct
	// misfires at this floor on qwen3-0.6b and MiniLM-L6, with 56–72% update
	// recall — and it sits below defaultCorroborateMinScore, since a genuine
	// update diverges from its base more than a restatement does.
	defaultContradictMinScore = 0.625
)

// contradictMinScore returns the contradiction-routing floor, or 0 when the
// MEMINI_CONTRADICT_DOWNRANK kill-switch is off.
func contradictMinScore(cfg *config.Config) float64 {
	if !cfg.ContradictionDownrank {
		return 0
	}
	return defaultContradictMinScore
}

func outerBackendLabel(e embed.Embedder) string {
	switch e.(type) {
	case *embed.Cached:
		return "cached"
	case *embed.Batched:
		return "batched"
	case *embed.OpenAIClient:
		return "openai"
	case embed.Disabled:
		return "disabled"
	default:
		return "wrapped"
	}
}
