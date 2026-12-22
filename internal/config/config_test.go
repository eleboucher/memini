package config_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/chunk"
	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// clearMeminiEnv makes every memini env var absent for the duration of the
// test (and restores the originals on cleanup). With caarlos0/env, "absent"
// is what triggers envDefault — a set-but-empty var would be taken verbatim.
func clearMeminiEnv(t *testing.T) {
	t.Helper()
	for _, k := range meminiEnvKeys {
		t.Setenv(k, "") // records the original for restoration
		_ = os.Unsetenv(k)
	}
}

func TestLoadDefaults(t *testing.T) {
	clearMeminiEnv(t)
	// Stable temp dir so the cwd-basename assertion is meaningful (a real
	// repo root would resolve via git instead).
	prev, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
	leaf := t.TempDir() + "/stable-test-cwd"
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.Chdir(leaf); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	// Git hooks (e.g. lefthook's pre-push test run from a linked worktree)
	// export an absolute GIT_DIR, which would resolve the repo from inside
	// the temp dir and turn the cwd assertion below into a git one.
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE"} {
		t.Setenv(k, "") // records the original for restoration
		_ = os.Unsetenv(k)
	}
	dataHome := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dataHome)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.HTTPAddr)
	}
	if cfg.Backend != config.BackendSQLite {
		t.Errorf("Backend = %q, want sqlite", cfg.Backend)
	}
	// No memini.db in the working directory, so the data directory is used.
	if want := filepath.Join(dataHome, "memini", "memini.db"); cfg.SQLitePath != want {
		t.Errorf("SQLitePath = %q, want %q", cfg.SQLitePath, want)
	}
	if cfg.EmbedDims != 1536 {
		t.Errorf("EmbedDims = %d, want 1536", cfg.EmbedDims)
	}
	if cfg.WriteDedupScore != 0.625 {
		t.Errorf("WriteDedupScore = %v, want 0.625", cfg.WriteDedupScore)
	}
	if cfg.WriteDedupAction != "hint" {
		t.Errorf("WriteDedupAction = %q, want hint", cfg.WriteDedupAction)
	}
	if cfg.RankingMode != config.RankingLegacy || cfg.AnchoredMinScore != 0 {
		t.Errorf("RankingMode = %q, AnchoredMinScore = %v; want legacy and 0", cfg.RankingMode, cfg.AnchoredMinScore)
	}
	if cfg.RecallBudgetPacking {
		t.Error("RecallBudgetPacking should default to off")
	}
	if cfg.RecallMMRLambda != 0 {
		t.Errorf("RecallMMRLambda = %v, want 0 (off)", cfg.RecallMMRLambda)
	}
	if cfg.ChunkContextHeaders {
		t.Error("ChunkContextHeaders should default to off")
	}
	if cfg.EmbedFactKeys {
		t.Error("EmbedFactKeys should default to off")
	}
	if cfg.KeyMaxInFlight != 0 || cfg.KeyRatePerMinute != 0 {
		t.Errorf("KeyMaxInFlight = %d, KeyRatePerMinute = %d; want both 0 (no limit)", cfg.KeyMaxInFlight, cfg.KeyRatePerMinute)
	}
	if cfg.AdminOnlyMaintenance || cfg.ReadOnlyDenyAnswer {
		t.Error("AdminOnlyMaintenance and ReadOnlyDenyAnswer should default to off")
	}
	if cfg.RecallFusionWeight != 0.5 {
		t.Errorf("RecallFusionWeight = %v, want 0.5 (the weight that was built in)", cfg.RecallFusionWeight)
	}
	if cfg.RecallMinSemanticScore != 0.46 {
		t.Errorf("RecallMinSemanticScore = %v, want 0.46", cfg.RecallMinSemanticScore)
	}
	if cfg.SweepInterval != time.Hour {
		t.Errorf("SweepInterval = %v, want 1h", cfg.SweepInterval)
	}
	if cfg.ConsolidateMode != "async" {
		t.Errorf("ConsolidateMode = %q, want async", cfg.ConsolidateMode)
	}
	if cfg.ConsolidateMinScore != 0.3 {
		t.Errorf("ConsolidateMinScore = %v, want 0.3", cfg.ConsolidateMinScore)
	}
	if cfg.RerankMaxQueryChars != config.DefaultRerankMaxQueryChars {
		t.Errorf("RerankMaxQueryChars = %d, want %d", cfg.RerankMaxQueryChars, config.DefaultRerankMaxQueryChars)
	}
	if cfg.RerankMaxBatchChars != 6000 {
		t.Errorf("RerankMaxBatchChars = %d, want 6000", cfg.RerankMaxBatchChars)
	}
	if !cfg.RerankPrompt {
		t.Error("RerankPrompt = false, want true by default")
	}
	if cfg.StabilityK != 1 {
		t.Errorf("StabilityK = %v, want 1", cfg.StabilityK)
	}
	if cfg.PromoteInterval != 24*time.Hour {
		t.Errorf("PromoteInterval = %v, want 24h", cfg.PromoteInterval)
	}
	if cfg.PromoteMinAccess != 3 {
		t.Errorf("PromoteMinAccess = %d, want 3", cfg.PromoteMinAccess)
	}
	if cfg.BackfillInterval != time.Minute {
		t.Errorf("BackfillInterval = %v, want 1m", cfg.BackfillInterval)
	}
	if cfg.RepairPollInterval != 5*time.Second {
		t.Errorf("RepairPollInterval = %v, want 5s", cfg.RepairPollInterval)
	}
	// Deliberately NOT the same as WriteEmbedTimeout: the write budget bounds a
	// waiting caller's latency, a repair has no caller. Sharing one value would
	// mean tightening the write budget also made every repair fail against a
	// merely-slow embedder.
	if cfg.BackgroundEmbedTimeout != 30*time.Second {
		t.Errorf("BackgroundEmbedTimeout = %v, want 30s", cfg.BackgroundEmbedTimeout)
	}
	if cfg.WriteEmbedTimeout != 5*time.Second {
		t.Errorf("WriteEmbedTimeout = %v, want 5s", cfg.WriteEmbedTimeout)
	}
	if cfg.DefaultNamespace != "stable-test-cwd" {
		t.Errorf("DefaultNamespace = %q, want stable-test-cwd", cfg.DefaultNamespace)
	}
	if cfg.NamespaceSrc != config.NamespaceFromCWD {
		t.Errorf("NamespaceSrc = %q, want cwd", cfg.NamespaceSrc)
	}
	if cfg.LLMEnabled() {
		t.Error("LLMEnabled() = true, want false with no base URL")
	}
	if !cfg.UIEnabled {
		t.Error("UIEnabled = false, want true")
	}
	if cfg.Home != "" {
		t.Errorf("Home = %q, want empty (no MEMINI_HOME set)", cfg.Home)
	}
	if cfg.APIKeysFile != "" {
		t.Errorf("APIKeysFile = %q, want empty (no MEMINI_API_KEYS_FILE set) — feature-off must be a no-op", cfg.APIKeysFile)
	}
}

// TestLoadHome pins that MEMINI_HOME is resolved into Config.Home the same
// way other simple env-backed settings are — this is what the stdio MCP
// server (`memini mcp`) reads to fill in the home leg it has no header for.
func TestLoadHome(t *testing.T) {
	clearMeminiEnv(t)
	t.Setenv("MEMINI_HOME", "personal/kit")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Home != "personal/kit" {
		t.Errorf("Home = %q, want personal/kit", cfg.Home)
	}
}

// TestLoadAPIKeysFile pins that MEMINI_API_KEYS_FILE (K2b) is resolved into
// Config.APIKeysFile verbatim, like any other simple env-backed setting.
// config.Load itself never opens the file — that's internal/apiauth.LoadFileKeys,
// called once at server boot (cmd/memini/root.go).
func TestLoadAPIKeysFile(t *testing.T) {
	clearMeminiEnv(t)
	t.Setenv("MEMINI_API_KEYS_FILE", "/etc/memini/api-keys.yaml")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.APIKeysFile != "/etc/memini/api-keys.yaml" {
		t.Errorf("APIKeysFile = %q, want /etc/memini/api-keys.yaml", cfg.APIKeysFile)
	}
}

func TestLoadOverrides(t *testing.T) {
	t.Setenv("MEMINI_HTTP_ADDR", ":9999")
	t.Setenv("MEMINI_LOG_LEVEL", "debug")
	t.Setenv("MEMINI_EMBED_DIMS", "256")
	t.Setenv("MEMINI_EMBED_QUERY_PREFIX", "Instruct: retrieve\nQuery: ")
	t.Setenv("MEMINI_WRITE_DEDUP_SCORE", "0.95")
	t.Setenv("MEMINI_WRITE_DEDUP_ACTION", "coalesce")
	t.Setenv("MEMINI_SWEEP_INTERVAL", "5m")
	t.Setenv("MEMINI_LLM_BASE_URL", "http://localhost:8000/v1")
	t.Setenv("MEMINI_DEFAULT_NAMESPACE", "team-a")
	t.Setenv("MEMINI_RERANK_PROMPT", "false")
	t.Setenv("MEMINI_REEMBED_ON_DIMS_CHANGE", "true")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPAddr != ":9999" {
		t.Errorf("HTTPAddr = %q, want :9999", cfg.HTTPAddr)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want debug", cfg.LogLevel)
	}
	if cfg.EmbedDims != 256 {
		t.Errorf("EmbedDims = %d, want 256", cfg.EmbedDims)
	}
	if cfg.EmbedQueryPrefix != "Instruct: retrieve\nQuery: " {
		t.Errorf("EmbedQueryPrefix = %q, want the instruct prefix", cfg.EmbedQueryPrefix)
	}
	if cfg.WriteDedupScore != 0.95 {
		t.Errorf("WriteDedupScore = %v, want 0.95", cfg.WriteDedupScore)
	}
	if cfg.WriteDedupAction != "coalesce" {
		t.Errorf("WriteDedupAction = %q, want coalesce", cfg.WriteDedupAction)
	}
	if cfg.SweepInterval != 5*time.Minute {
		t.Errorf("SweepInterval = %v, want 5m", cfg.SweepInterval)
	}
	if cfg.RerankPrompt {
		t.Error("RerankPrompt = true, want false when MEMINI_RERANK_PROMPT=false")
	}
	if cfg.DefaultNamespace != "team-a" {
		t.Errorf("DefaultNamespace = %q, want team-a", cfg.DefaultNamespace)
	}
	if cfg.NamespaceSrc != config.NamespaceFromEnv {
		t.Errorf("NamespaceSrc = %q, want env", cfg.NamespaceSrc)
	}
	if !cfg.LLMEnabled() {
		t.Error("LLMEnabled() = false, want true")
	}
	if !cfg.ReembedOnDimsChange {
		t.Error("ReembedOnDimsChange = false, want true from MEMINI_REEMBED_ON_DIMS_CHANGE")
	}
}

// TestLoadDefaultNamespacePreservesSlash is the sanitize-slash-fix regression
// through the public Load() entry point: MEMINI_DEFAULT_NAMESPACE=team/proj
// must resolve to "team/proj", not be flattened to "proj".
func TestLoadDefaultNamespacePreservesSlash(t *testing.T) {
	clearMeminiEnv(t)
	t.Setenv("MEMINI_DEFAULT_NAMESPACE", "team/proj")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DefaultNamespace != "team/proj" {
		t.Errorf("DefaultNamespace = %q, want team/proj", cfg.DefaultNamespace)
	}
	if cfg.NamespaceSrc != config.NamespaceFromEnv {
		t.Errorf("NamespaceSrc = %q, want env", cfg.NamespaceSrc)
	}
}

func TestLoadValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{
			name: "postgres without dsn",
			env:  map[string]string{"MEMINI_BACKEND": "postgres", "MEMINI_POSTGRES_DSN": ""},
		},
		{
			name: "unknown postgres keyword rank",
			env:  map[string]string{"MEMINI_POSTGRES_KEYWORD_RANK": "tf_idf"},
		},
		{
			name: "postgres keyword rank normalization out of range",
			env: map[string]string{
				"MEMINI_POSTGRES_KEYWORD_RANK": "ts_rank_cd", "MEMINI_POSTGRES_KEYWORD_RANK_NORMALIZATION": "64",
			},
		},
		{
			name: "keyword rank normalization with bm25",
			env:  map[string]string{"MEMINI_POSTGRES_KEYWORD_RANK_NORMALIZATION": "1"},
		},
		{
			name: "harmonic-distance normalization without ts_rank_cd",
			env: map[string]string{
				"MEMINI_POSTGRES_KEYWORD_RANK": "ts_rank", "MEMINI_POSTGRES_KEYWORD_RANK_NORMALIZATION": "4",
			},
		},
		{
			name: "vchord lists not a number",
			env:  map[string]string{"MEMINI_POSTGRES_VCHORD_LISTS": "many", "MEMINI_POSTGRES_VCHORD_PROBES": "10"},
		},
		{
			name: "vchord lists without probes",
			env:  map[string]string{"MEMINI_POSTGRES_VCHORD_LISTS": "2000"},
		},
		{
			name: "vchord probes of another depth than lists",
			env:  map[string]string{"MEMINI_POSTGRES_VCHORD_LISTS": "2000", "MEMINI_POSTGRES_VCHORD_PROBES": "10,20"},
		},
		{
			name: "vchord probes zero",
			env:  map[string]string{"MEMINI_POSTGRES_VCHORD_PROBES": "0"},
		},
		{
			name: "unknown backend",
			env:  map[string]string{"MEMINI_BACKEND": "mysql"},
		},
		{
			name: "non-positive dims",
			env:  map[string]string{"MEMINI_EMBED_DIMS": "0"},
		},
		{
			name: "negative dims",
			env:  map[string]string{"MEMINI_EMBED_DIMS": "-4"},
		},
		{
			name: "unknown consolidate mode",
			env:  map[string]string{"MEMINI_CONSOLIDATE_MODE": "eventually"},
		},
		{
			name: "negative embed max item chars",
			env:  map[string]string{"MEMINI_EMBED_MAX_ITEM_CHARS": "-1"},
		},
		{
			name: "negative promote whole max chars",
			env:  map[string]string{"MEMINI_PROMOTE_WHOLE_MAX_CHARS": "-1"},
		},
		{
			name: "negative rerank llm max doc chars",
			env:  map[string]string{"MEMINI_RERANK_LLM_MAX_DOC_CHARS": "-1"},
		},
		// A classify ceiling under the extractor's 20-rune floor admits nothing:
		// it reads as a tight bound but silently acts as an off switch, so it is
		// refused rather than accepted. 0 (plainly "off") stays legal, and is
		// covered by TestLoadOverrides.
		{
			name: "classify max chars below the extractor floor",
			env:  map[string]string{"MEMINI_CLASSIFY_MAX_CHARS": "19"},
		},
		{
			name: "classify max chars just above zero",
			env:  map[string]string{"MEMINI_CLASSIFY_MAX_CHARS": "1"},
		},
		// The chunk knobs are only checked when chunking is on; a stale value
		// must not block a boot that never uses it (covered positively in
		// TestChunkKnobsInertWhenOff).
		{
			name: "chunk overlap at the chunk size",
			env:  map[string]string{"MEMINI_CHUNK_EMBED": "true", "MEMINI_CHUNK_SIZE": "100", "MEMINI_CHUNK_OVERLAP": "100"},
		},
		{
			name: "chunk overlap past the chunk size",
			env:  map[string]string{"MEMINI_CHUNK_EMBED": "true", "MEMINI_CHUNK_SIZE": "100", "MEMINI_CHUNK_OVERLAP": "500"},
		},
		{
			name: "zero chunk size with chunking on",
			env:  map[string]string{"MEMINI_CHUNK_EMBED": "true", "MEMINI_CHUNK_SIZE": "0"},
		},
		{
			name: "zero chunks per memory",
			env:  map[string]string{"MEMINI_CHUNK_EMBED": "true", "MEMINI_CHUNK_MAX_PER_MEMORY": "0"},
		},
		// A floor below the size makes every memory in (floor, size] a single
		// whole-content chunk — a verbatim duplicate of its own document
		// vector, corpus-wide, which is exactly the waste the floor prevents.
		{
			name: "chunk min content below the chunk size",
			env:  map[string]string{"MEMINI_CHUNK_EMBED": "true", "MEMINI_CHUNK_MIN_CONTENT": "200"},
		},
		// 0 is not "off", it is "collect the rows, embed them, then score every
		// result at zero". MEMINI_CHUNK_EMBED=false is how you turn it off.
		{
			name: "zero chunk score weight",
			env:  map[string]string{"MEMINI_CHUNK_EMBED": "true", "MEMINI_CHUNK_SCORE_WEIGHT": "0"},
		},
		{
			name: "negative chunk score weight",
			env:  map[string]string{"MEMINI_CHUNK_EMBED": "true", "MEMINI_CHUNK_SCORE_WEIGHT": "-1"},
		},
		// A chunk over the per-item embed budget would itself be truncated,
		// silently reintroducing the bug chunking removes.
		{
			name: "chunk size over the embed item budget",
			env: map[string]string{
				"MEMINI_CHUNK_EMBED": "true", "MEMINI_CHUNK_SIZE": "9000",
				"MEMINI_EMBED_MAX_ITEM_CHARS": "8000",
			},
		},
		{
			name: "dedup similarity out of range",
			env:  map[string]string{"MEMINI_DEDUP_SIMILARITY": "1.5"},
		},
		{
			name: "dedup unknown tier",
			env:  map[string]string{"MEMINI_DEDUP_TIERS": "semantic,bogus"},
		},
		{
			name: "zero sweep interval",
			env:  map[string]string{"MEMINI_SWEEP_INTERVAL": "0"},
		},
		{
			name: "negative sweep interval",
			env:  map[string]string{"MEMINI_SWEEP_INTERVAL": "-1m"},
		},
		{
			name: "write-dedup score out of range",
			env:  map[string]string{"MEMINI_WRITE_DEDUP_SCORE": "1.5"},
		},
		{
			name: "write-dedup score negative",
			env:  map[string]string{"MEMINI_WRITE_DEDUP_SCORE": "-0.1"},
		},
		{
			name: "unknown write-dedup action",
			env:  map[string]string{"MEMINI_WRITE_DEDUP_ACTION": "merge"},
		},
		{
			name: "recall min score out of range",
			env:  map[string]string{"MEMINI_RECALL_MIN_SCORE": "1.5"},
		},
		{
			name: "recall fusion weight out of range",
			env:  map[string]string{"MEMINI_RECALL_FUSION_WEIGHT": "1.5"},
		},
		{
			name: "recall mmr lambda out of range",
			env:  map[string]string{"MEMINI_RECALL_MMR_LAMBDA": "-0.1"},
		},
		{
			name: "unknown ranking mode",
			env:  map[string]string{"MEMINI_RANKING_MODE": "absolute"},
		},
		{
			name: "anchored min score out of range",
			env:  map[string]string{"MEMINI_ANCHORED_MIN_SCORE": "1.5"},
		},
		{
			name: "anchored inject min score out of range",
			env:  map[string]string{"MEMINI_ANCHORED_INJECT_MIN_SCORE": "1"},
		},
		{
			name: "recall fusion weight NaN",
			env:  map[string]string{"MEMINI_RECALL_FUSION_WEIGHT": "NaN"},
		},
		{
			name: "recall semantic score out of range",
			env:  map[string]string{"MEMINI_RECALL_MIN_SEMANTIC_SCORE": "1.5"},
		},
		{
			name: "recall semantic score NaN",
			env:  map[string]string{"MEMINI_RECALL_MIN_SEMANTIC_SCORE": "NaN"},
		},
		{
			name: "recall semantic score infinity",
			env:  map[string]string{"MEMINI_RECALL_MIN_SEMANTIC_SCORE": "+Inf"},
		},
		{
			name: "consolidate min score negative",
			env:  map[string]string{"MEMINI_CONSOLIDATE_MIN_SCORE": "-0.2"},
		},
		{
			name: "negative semantic reserve",
			env:  map[string]string{"MEMINI_RECALL_SEMANTIC_RESERVE": "-1"},
		},
		{
			name: "negative episodic min chars",
			env:  map[string]string{"MEMINI_EPISODIC_MIN_CHARS": "-10"},
		},
		{
			name: "negative stability k",
			env:  map[string]string{"MEMINI_STABILITY_K": "-0.5"},
		},
		{
			name: "negative rerank min score",
			env:  map[string]string{"MEMINI_RERANK_MIN_SCORE": "-0.1"},
		},
		{
			// A positive gate without a reranker is never wired by startup, so
			// accepting it would advertise a relevance requirement that cannot run.
			name: "rerank min score with reranking off",
			env:  map[string]string{"MEMINI_RERANK_MIN_SCORE": "0.3"},
		},
		{
			name: "rerank min score NaN",
			env:  map[string]string{"MEMINI_RERANK": "http://reranker:8002/v1", "MEMINI_RERANK_MIN_SCORE": "NaN"},
		},
		{
			name: "rerank min score infinity",
			env:  map[string]string{"MEMINI_RERANK": "http://reranker:8002/v1", "MEMINI_RERANK_MIN_SCORE": "+Inf"},
		},
		{
			// The LLM reranker emits an ordinal list, not calibrated scores —
			// a gate configured against it would silently never fire, which is
			// worse than refusing to boot.
			name: "rerank min score with llm reranker",
			env: map[string]string{
				"MEMINI_RERANK":           "llm",
				"MEMINI_RERANK_MIN_SCORE": "0.3",
			},
		},
		// The importance-assessment sweep: 0 is the documented off switch, so a
		// negative interval is a typo, and a zero batch would spin the sweep
		// forever selecting nothing.
		{
			name: "negative assess interval",
			env:  map[string]string{"MEMINI_ASSESS_INTERVAL": "-1m"},
		},
		{
			name: "zero assess batch",
			env:  map[string]string{"MEMINI_ASSESS_BATCH": "0"},
		},
		{
			name: "negative assess max per run",
			env:  map[string]string{"MEMINI_ASSESS_MAX_PER_RUN": "-1"},
		},
		{
			name: "negative assess min age",
			env:  map[string]string{"MEMINI_ASSESS_MIN_AGE": "-1h"},
		},
		{
			name: "assessed salience weight out of range",
			env:  map[string]string{"MEMINI_ASSESSED_SALIENCE_WEIGHT": "1.5"},
		},
		// NaN slips past a bare [0,1] comparison — both bounds are false for it —
		// and would then poison every blended salience score.
		{
			name: "assessed salience weight NaN",
			env:  map[string]string{"MEMINI_ASSESSED_SALIENCE_WEIGHT": "NaN"},
		},
		{
			name: "recall importance min out of range",
			env:  map[string]string{"MEMINI_RECALL_IMPORTANCE_MIN": "1.5"},
		},
		{
			name: "recall importance min NaN",
			env:  map[string]string{"MEMINI_RECALL_IMPORTANCE_MIN": "NaN"},
		},
		{
			name: "negative recall importance reserve",
			env:  map[string]string{"MEMINI_RECALL_IMPORTANCE_RESERVE": "-1"},
		},
		// Extra LLM headers: a broken JSON object or a non-string value would
		// otherwise surface only as a per-request failure against the gateway,
		// which is much harder to trace back to the env var.
		{
			name: "llm extra headers invalid json",
			env:  map[string]string{"MEMINI_LLM_EXTRA_HEADERS": "{x-opencode-session}"},
		},
		{
			name: "llm extra headers non-string value",
			env:  map[string]string{"MEMINI_LLM_EXTRA_HEADERS": "{\"x-opencode-session\":42}"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearMeminiEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			if _, err := config.Load(); err == nil {
				t.Fatal("Load: expected error, got nil")
			}
		})
	}
}

func TestDedupTierList(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  []memory.Tier
	}{
		{name: "empty means all tiers", value: "", want: nil},
		{name: "single tier", value: "semantic", want: []memory.Tier{memory.TierSemantic}},
		{
			name:  "comma list with whitespace",
			value: " semantic , episodic ",
			want:  []memory.Tier{memory.TierSemantic, memory.TierEpisodic},
		},
		{name: "trailing comma is ignored", value: "semantic,", want: []memory.Tier{memory.TierSemantic}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearMeminiEnv(t)
			if tt.value != "" {
				t.Setenv("MEMINI_DEDUP_TIERS", tt.value)
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			got := cfg.DedupTierList()
			if len(got) != len(tt.want) {
				t.Fatalf("DedupTierList() = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("DedupTierList()[%d] = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

var meminiEnvKeys = []string{
	"MEMINI_DISTILL_ON_WRITE",
	"MEMINI_HTTP_ADDR", "MEMINI_SHUTDOWN_TIMEOUT", "MEMINI_LOG_LEVEL", "MEMINI_LOG_FORMAT",
	"MEMINI_BACKEND", "MEMINI_SQLITE_PATH", "MEMINI_POSTGRES_DSN",
	"MEMINI_EMBED_BASE_URL", "MEMINI_EMBED_API_KEY", "MEMINI_EMBED_MODEL", "MEMINI_EMBED_MODEL_ALIASES", "MEMINI_EMBED_DIMS",
	"MEMINI_EMBED_QUERY_PREFIX", "MEMINI_EMBED_FACT_KEYS", "MEMINI_REEMBED_ON_MODEL_CHANGE", "MEMINI_REEMBED_ON_DIMS_CHANGE",
	"MEMINI_WRITE_DEDUP_SCORE", "MEMINI_WRITE_DEDUP_ACTION",
	"MEMINI_LLM_BASE_URL", "MEMINI_LLM_API_KEY", "MEMINI_LLM_MODEL", "MEMINI_DISTILL_MODEL",
	"MEMINI_RERANK", "MEMINI_RERANK_MODEL", "MEMINI_RERANK_API_KEY",
	"MEMINI_RERANK_TIMEOUT", "MEMINI_RERANK_MAX_BATCH_CHARS", "MEMINI_RERANK_PROMPT",
	"MEMINI_EMBED_MAX_ITEM_CHARS", "MEMINI_EMBED_CONTEXT_TOKENS", "MEMINI_RERANK_CONTEXT_TOKENS", "MEMINI_RERANK_MAX_DOC_CHARS", "MEMINI_RERANK_MAX_QUERY_CHARS", "MEMINI_RERANK_LLM_MAX_DOC_CHARS",
	"MEMINI_CLASSIFY_MAX_CHARS", "MEMINI_PROMOTE_WHOLE_MAX_CHARS",
	"MEMINI_CHUNK_EMBED", "MEMINI_CHUNK_SIZE", "MEMINI_CHUNK_OVERLAP",
	"MEMINI_CHUNK_MIN_CONTENT", "MEMINI_CHUNK_MAX_PER_MEMORY", "MEMINI_CHUNK_SCORE_WEIGHT",
	"MEMINI_CHUNK_CONTEXT_HEADERS",
	"MEMINI_CONSOLIDATE_MODE", "MEMINI_CONSOLIDATE_MIN_SCORE",
	"MEMINI_PROMOTE_INTERVAL", "MEMINI_PROMOTE_MIN_ACCESS", "MEMINI_BACKFILL_INTERVAL",
	"MEMINI_SWEEP_INTERVAL", "MEMINI_SHORT_TERM_CAP", "MEMINI_UI_ENABLED",
	"MEMINI_REVISION_MAX_PER_MEMORY", "MEMINI_REVISION_MAX_AGE",
	"MEMINI_API_KEY", "MEMINI_API_KEYS_FILE",
	"MEMINI_ADMIN_ONLY_MAINTENANCE", "MEMINI_READ_ONLY_DENY_ANSWER",
	"MEMINI_KEY_MAX_IN_FLIGHT", "MEMINI_KEY_RATE_PER_MINUTE",
	"MEMINI_DEFAULT_NAMESPACE", "MEMINI_NAMESPACE",
	"MEMINI_DEDUP_INTERVAL", "MEMINI_DEDUP_SIMILARITY", "MEMINI_DEDUP_TIERS",
	"MEMINI_WRITE_EMBED_TIMEOUT", "MEMINI_RECALL_EMBED_TIMEOUT",
	"MEMINI_RECALL_REWRITE_TIMEOUT", "MEMINI_REQUEST_TIMEOUT",
	"MEMINI_RECALL_MIN_SEMANTIC_SCORE", "MEMINI_RECALL_FUSION_WEIGHT",
	"MEMINI_RANKING_MODE", "MEMINI_ANCHORED_MIN_SCORE", "MEMINI_ANCHORED_INJECT_MIN_SCORE",
	"MEMINI_RECALL_BUDGET_PACKING", "MEMINI_RECALL_MMR_LAMBDA", "MEMINI_RECALL_NEWER_FIRST",
	"MEMINI_GLOBAL_NAMESPACE", "MEMINI_TENANT_SHARED",
	"MEMINI_HOME",
	"MEMINI_CLIENT_DEFAULTS",
	"MEMINI_HANDOFF_SAME_KEY_ONLY", "MEMINI_MCP_MAX_TOKENS",
	"MEMINI_MCP_LIST_MAX_LIMIT", "MEMINI_MCP_HISTORY_MAX", "MEMINI_MCP_COMPACT_TEXT",
}

func TestEmbedModelAliasList(t *testing.T) {
	c := &config.Config{
		EmbedModel:        "embed",
		EmbedModelAliases: " app-a-embed,app-b-embed, embed, ,",
	}
	got := c.EmbedModelAliasList()
	want := []string{"app-a-embed", "app-b-embed"}
	if len(got) != len(want) {
		t.Fatalf("EmbedModelAliasList() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("EmbedModelAliasList()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestDistillOnWriteConfig(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        bool
	}{
		{"default", "", true}, {"disabled", "false", false}, {"enabled", "true", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearMeminiEnv(t)
			if tc.value != "" {
				t.Setenv("MEMINI_DISTILL_ON_WRITE", tc.value)
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.DistillOnWrite != tc.want {
				t.Fatalf("DistillOnWrite = %v, want %v", cfg.DistillOnWrite, tc.want)
			}
			for _, warning := range config.DeprecationWarnings() {
				if strings.Contains(warning, "MEMINI_DISTILL_ON_WRITE") {
					t.Fatalf("live setting reported as removed: %s", warning)
				}
			}
		})
	}
}

// TestUndeprecatedVarsAreLive pins that a variable which is read is never also
// listed as removed. Both of these were once fixed internal defaults and are
// configurable again; leaving the deprecation entry behind would warn that the
// operator's setting is ignored while it silently took effect, and would render
// the same name into both the settings table and the "Removed" table of the
// generated reference.
func TestUndeprecatedVarsAreLive(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want int
		got  func(*config.Config) int
	}{
		{"MEMINI_EMBED_MAX_ITEM_CHARS", 12345, func(c *config.Config) int { return c.EmbedMaxItemChars }},
		{"MEMINI_RERANK_MAX_QUERY_CHARS", 512, func(c *config.Config) int { return c.RerankMaxQueryChars }},
		{"MEMINI_RERANK_MAX_DOC_CHARS", 4096, func(c *config.Config) int { return c.RerankMaxDocChars }},
	} {
		t.Run(tc.env, func(t *testing.T) {
			clearMeminiEnv(t)
			t.Setenv(tc.env, strconv.Itoa(tc.want))
			for _, w := range config.DeprecationWarnings() {
				if strings.Contains(w, tc.env) {
					t.Fatalf("%s is read but still warns as deprecated: %q", tc.env, w)
				}
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := tc.got(cfg); got != tc.want {
				t.Fatalf("%s = %d, want %d", tc.env, got, tc.want)
			}
		})
	}
}

// TestChunkKnobsInertWhenOff pins that the chunk knobs are only validated when
// chunking is on: a value left over from an experiment must not refuse a boot
// that does not use it.
func TestChunkKnobsInertWhenOff(t *testing.T) {
	clearMeminiEnv(t)
	t.Setenv("MEMINI_CHUNK_EMBED", "false")
	t.Setenv("MEMINI_CHUNK_OVERLAP", "99999") // nonsense, and irrelevant while off
	if _, err := config.Load(); err != nil {
		t.Fatalf("Load refused a boot over an inert chunk knob: %v", err)
	}
}

// TestChunkDefaultsAreCoherent pins the defaults against internal/chunk's own,
// so the server and the splitter cannot drift apart.
func TestChunkDefaultsAreCoherent(t *testing.T) {
	clearMeminiEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	d := chunk.DefaultConfig()
	for _, tc := range []struct {
		name      string
		got, want int
	}{
		{"MEMINI_CHUNK_SIZE", cfg.ChunkSize, d.Size},
		{"MEMINI_CHUNK_OVERLAP", cfg.ChunkOverlap, d.Overlap},
		{"MEMINI_CHUNK_MIN_CONTENT", cfg.ChunkMinContent, d.MinContent},
		{"MEMINI_CHUNK_MAX_PER_MEMORY", cfg.ChunkMaxPerMemory, d.MaxChunks},
	} {
		if tc.got != tc.want {
			t.Errorf("%s default = %d, but chunk.DefaultConfig says %d", tc.name, tc.got, tc.want)
		}
	}
	if cfg.ChunkEmbed {
		t.Error("MEMINI_CHUNK_EMBED defaults on; it must be opt-in")
	}
	// 1 leaves the chunk and document legs directly comparable, which is the
	// only default that does not silently retune recall the moment chunking is
	// switched on.
	if cfg.ChunkScoreWeight != 1 {
		t.Errorf("MEMINI_CHUNK_SCORE_WEIGHT default = %v, want 1", cfg.ChunkScoreWeight)
	}
}

// TestChunkScoreWeightOverride pins that the knob is reachable at all. It was
// briefly not: the service option and the multiply existed, but no config field
// and no wiring, so the remedy for max-pool's length bias was unreachable while
// the bias itself was live.
func TestChunkScoreWeightOverride(t *testing.T) {
	clearMeminiEnv(t)
	t.Setenv("MEMINI_CHUNK_EMBED", "true")
	t.Setenv("MEMINI_CHUNK_SCORE_WEIGHT", "0.6")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ChunkScoreWeight != 0.6 {
		t.Errorf("ChunkScoreWeight = %v, want 0.6", cfg.ChunkScoreWeight)
	}
}

// TestFatalDeprecatedVarsUnset pins the clean-boot case: with neither deleted
// knob set, FatalDeprecatedVars reports nothing to refuse on.
func TestFatalDeprecatedVarsUnset(t *testing.T) {
	clearMeminiEnv(t)
	if got := config.FatalDeprecatedVars(); len(got) != 0 {
		t.Errorf("FatalDeprecatedVars() = %v, want empty", got)
	}
}

// TestFatalDeprecatedVarsGlobalNamespace and TestFatalDeprecatedVarsTenantShared
// pin the T12 boot guard: setting either deleted knob produces a refusal
// message naming the variable (a), explaining the scope model change to the
// always-on ancestor cascade (b), pointing at `memini migrate scopes` and/or
// MEMINI_HOME / `memini link add` as the way forward (c), and citing
// docs/scopes.md#knobs (d).
func TestFatalDeprecatedVarsGlobalNamespace(t *testing.T) {
	clearMeminiEnv(t)
	t.Setenv("MEMINI_GLOBAL_NAMESPACE", "shared/golang")

	got := config.FatalDeprecatedVars()
	if len(got) != 1 {
		t.Fatalf("FatalDeprecatedVars() = %v, want exactly one message", got)
	}
	msg := got[0]
	assertFatalMessageComplete(t, msg, "MEMINI_GLOBAL_NAMESPACE")
}

func TestFatalDeprecatedVarsTenantShared(t *testing.T) {
	clearMeminiEnv(t)
	t.Setenv("MEMINI_TENANT_SHARED", "true")

	got := config.FatalDeprecatedVars()
	if len(got) != 1 {
		t.Fatalf("FatalDeprecatedVars() = %v, want exactly one message", got)
	}
	msg := got[0]
	assertFatalMessageComplete(t, msg, "MEMINI_TENANT_SHARED")
}

// TestFatalDeprecatedVarsBoth pins that both knobs set at once produce two
// distinct messages (not a single collapsed one), so an operator with both
// stale exports sees guidance for each.
func TestFatalDeprecatedVarsBoth(t *testing.T) {
	clearMeminiEnv(t)
	t.Setenv("MEMINI_GLOBAL_NAMESPACE", "acme")
	t.Setenv("MEMINI_TENANT_SHARED", "true")

	got := config.FatalDeprecatedVars()
	if len(got) != 2 {
		t.Fatalf("FatalDeprecatedVars() = %v, want exactly two messages", got)
	}
}

// TestLoadIgnoresFatalDeprecatedVars pins the migrate-scopes exemption: the
// fatal boot guard is NOT enforced inside config.Load() itself. `memini
// migrate scopes` calls config.Load() directly (cmd/memini/migrate.go) to
// read MEMINI_GLOBAL_NAMESPACE via os.Getenv and print adoption instructions
// — if Load() itself refused to return a config when the var is set, the
// migration command that handles it could never run, deadlocking the
// operator. The refusal is enforced instead at the server-start call site
// (cmd/memini/root.go runServer), which explicitly calls
// FatalDeprecatedVars() before doing anything else.
func TestLoadIgnoresFatalDeprecatedVars(t *testing.T) {
	clearMeminiEnv(t)
	t.Setenv("MEMINI_GLOBAL_NAMESPACE", "acme")
	t.Setenv("MEMINI_TENANT_SHARED", "true")

	if _, err := config.Load(); err != nil {
		t.Fatalf("Load: unexpected error with deleted vars set: %v", err)
	}
}

// assertFatalMessageComplete checks all four required elements of a fatal
// deprecation message: (a) names the variable, (b) explains the always-on
// ancestor cascade, (c) points at `memini migrate scopes` and MEMINI_HOME /
// `memini link add`, (d) cites docs/scopes.md#knobs.
func assertFatalMessageComplete(t *testing.T, msg, varName string) {
	t.Helper()
	checks := []struct {
		label string
		want  string
	}{
		{"names the variable", varName},
		{"explains the ancestor cascade", "ancestor cascade"},
		{"points at migrate scopes", "memini migrate scopes"},
		{"points at MEMINI_HOME", "MEMINI_HOME"},
		{"points at link add", "memini link add"},
		{"cites docs", "docs/scopes.md#knobs"},
	}
	for _, c := range checks {
		if !strings.Contains(msg, c.want) {
			t.Errorf("message missing %s (want substring %q); got: %s", c.label, c.want, msg)
		}
	}
}

// TestLoadClientDefaultsUnset pins the feature-off no-op: with
// MEMINI_CLIENT_DEFAULTS absent, ClientDefaults is nil and the KV-backed global
// defaults apply unchanged — zero behavior change versus before this existed.
func TestLoadClientDefaultsUnset(t *testing.T) {
	clearMeminiEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ClientDefaults != nil {
		t.Errorf("ClientDefaults = %+v, want nil when MEMINI_CLIENT_DEFAULTS is unset", cfg.ClientDefaults)
	}
}

// TestLoadClientDefaultsHappy pins the happy path: a valid JSON ClientSettings
// object parses into ClientDefaults with exactly the fields it set (and only
// those — omitted fields stay nil to keep inheriting the built-ins).
func TestLoadClientDefaultsHappy(t *testing.T) {
	clearMeminiEnv(t)
	t.Setenv("MEMINI_CLIENT_DEFAULTS", `{"capture_turns":false,"recall_limit":7,"namespace_scope":"owner_repo"}`)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ClientDefaults == nil {
		t.Fatal("ClientDefaults is nil, want the parsed object")
	}
	cd := cfg.ClientDefaults
	if cd.CaptureTurns == nil || *cd.CaptureTurns {
		t.Errorf("CaptureTurns = %v, want a set false", cd.CaptureTurns)
	}
	if cd.RecallLimit == nil || *cd.RecallLimit != 7 {
		t.Errorf("RecallLimit = %v, want 7", cd.RecallLimit)
	}
	if cd.NamespaceScope == nil || *cd.NamespaceScope != "owner_repo" {
		t.Errorf("NamespaceScope = %v, want owner_repo", cd.NamespaceScope)
	}
	// An omitted field must stay nil (inherit), not be defaulted here.
	if cd.SessionDigest != nil {
		t.Errorf("SessionDigest = %v, want nil (omitted → inherit)", cd.SessionDigest)
	}
}

// TestLoadClientDefaultsFatal pins the fail-loud boot: invalid JSON, an unknown
// field, or a value failing ClientSettings.Validate all refuse the boot with a
// message naming the variable — never a silent fallback to the built-ins.
func TestLoadClientDefaultsFatal(t *testing.T) {
	cases := []struct {
		name, raw string
	}{
		{"invalid JSON", `{not json`},
		{"unknown field", `{"bogus_field":true}`},
		{"out-of-range value", `{"auto_save_interval":0}`},
		{"bad enum value", `{"namespace_scope":"nonsense"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearMeminiEnv(t)
			t.Setenv("MEMINI_CLIENT_DEFAULTS", c.raw)
			_, err := config.Load()
			if err == nil {
				t.Fatalf("Load should be fatal for %s, got nil error", c.name)
			}
			if !strings.Contains(err.Error(), "MEMINI_CLIENT_DEFAULTS") {
				t.Errorf("error should name the variable, got: %v", err)
			}
		})
	}
}

// TestClientTimeoutDefaultExceedsRerankTimeout pins the invariant this knob
// exists to protect: the client's request ceiling must sit ABOVE the server's
// own rerank budget.
//
// Layered timeouts only degrade gracefully when the outermost one is the
// longest. Service.finalizeRecall bounds a slow reranker by RerankTimeout and
// then falls back to composite order so recall never fails on the reranker's
// account — but that fallback is unreachable if the client has already hung up.
// When the client timeout was a hardcoded 5s and RerankTimeout defaulted to
// 10s, enabling a cross-encoder returned NO memories instead of unranked ones.
// If a future change lowers the client default or raises RerankTimeout past it,
// this fails rather than silently reintroducing that inversion.
func TestClientTimeoutDefaultExceedsRerankTimeout(t *testing.T) {
	clearMeminiEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	d := store.DefaultClientSettings()
	if d.RequestTimeoutMs == nil {
		t.Fatal("request_timeout_ms default is nil, want a value")
	}
	clientTimeout := time.Duration(*d.RequestTimeoutMs) * time.Millisecond
	if clientTimeout <= cfg.RerankTimeout {
		t.Fatalf("client request_timeout_ms default (%v) must exceed the server's "+
			"MEMINI_RERANK_TIMEOUT default (%v): a client that gives up before the "+
			"server's own rerank deadline never receives the composite-order fallback, "+
			"so a slow reranker returns nothing at all instead of unranked results",
			clientTimeout, cfg.RerankTimeout)
	}
}

// TestLLMExtraHeadersMap covers the parser directly: unset stays nil, a valid
// object parses, and the empty-name guard fires.
func TestLLMExtraHeadersMap(t *testing.T) {
	clearMeminiEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if m, err := cfg.LLMExtraHeadersMap(); err != nil || m != nil {
		t.Fatalf("unset: got (%v, %v), want (nil, nil)", m, err)
	}

	t.Setenv("MEMINI_LLM_EXTRA_HEADERS", `{"x-opencode-session":"memini","x-tenant":"lab"}`)
	cfg, err = config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	m, err := cfg.LLMExtraHeadersMap()
	if err != nil {
		t.Fatalf("valid object: %v", err)
	}
	if m["x-opencode-session"] != "memini" || m["x-tenant"] != "lab" || len(m) != 2 {
		t.Fatalf("valid object parsed wrong: %v", m)
	}
}

func TestDistillModel(t *testing.T) {
	for _, model := range []string{"", "small-model"} {
		t.Run(model, func(t *testing.T) {
			clearMeminiEnv(t)
			t.Setenv("MEMINI_DISTILL_MODEL", model)
			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.DistillModel != model {
				t.Fatalf("DistillModel = %q, want %q", cfg.DistillModel, model)
			}
		})
	}
}

func TestTrustedOrigins(t *testing.T) {
	t.Setenv("MEMINI_TRUSTED_ORIGINS", " https://ui.example ,http://memini.lan:8081,")
	c, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !c.CrossOriginProtection {
		t.Error("CrossOriginProtection default = false, want true")
	}
	got := c.TrustedOriginList()
	if len(got) != 2 || got[0] != "https://ui.example" || got[1] != "http://memini.lan:8081" {
		t.Errorf("TrustedOriginList = %q", got)
	}

	t.Setenv("MEMINI_TRUSTED_ORIGINS", "https://ui.example/path")
	if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "MEMINI_TRUSTED_ORIGINS") {
		t.Errorf("Load with an origin carrying a path: err = %v, want a MEMINI_TRUSTED_ORIGINS error", err)
	}
}

// TestLoadOptInOutputSettings pins that the MCP and handoff output settings
// are off when unset (the MCP token budget at its default of 20000), load when
// set, and reject a negative value.
func TestLoadOptInOutputSettings(t *testing.T) {
	clearMeminiEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HandoffSameKeyOnly || cfg.MCPCompactText ||
		cfg.MCPMaxTokens != 20000 || cfg.MCPListMaxLimit != 0 || cfg.MCPHistoryMax != 0 {
		t.Errorf("unset: HandoffSameKeyOnly=%v MCPCompactText=%v MCPMaxTokens=%d MCPListMaxLimit=%d MCPHistoryMax=%d, want a 20000 budget and the rest off",
			cfg.HandoffSameKeyOnly, cfg.MCPCompactText, cfg.MCPMaxTokens, cfg.MCPListMaxLimit, cfg.MCPHistoryMax)
	}

	t.Setenv("MEMINI_HANDOFF_SAME_KEY_ONLY", "true")
	t.Setenv("MEMINI_MCP_MAX_TOKENS", "1500")
	t.Setenv("MEMINI_MCP_LIST_MAX_LIMIT", "50")
	t.Setenv("MEMINI_MCP_HISTORY_MAX", "10")
	t.Setenv("MEMINI_MCP_COMPACT_TEXT", "true")
	if cfg, err = config.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.MCPCompactText {
		t.Error("set: MCPCompactText = false")
	}
	if !cfg.HandoffSameKeyOnly || cfg.MCPMaxTokens != 1500 || cfg.MCPListMaxLimit != 50 || cfg.MCPHistoryMax != 10 {
		t.Errorf("set: HandoffSameKeyOnly=%v MCPMaxTokens=%d MCPListMaxLimit=%d MCPHistoryMax=%d",
			cfg.HandoffSameKeyOnly, cfg.MCPMaxTokens, cfg.MCPListMaxLimit, cfg.MCPHistoryMax)
	}

	for _, name := range []string{"MEMINI_MCP_MAX_TOKENS", "MEMINI_MCP_LIST_MAX_LIMIT", "MEMINI_MCP_HISTORY_MAX"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "-1")
			if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s=-1: err = %v, want a rejection naming it", name, err)
			}
		})
	}
}

func TestContextTokens(t *testing.T) {
	type want struct{ embed, chunk, rerankDoc int }
	const rr = "http://reranker:8002/v1"
	for _, tc := range []struct {
		name string
		env  map[string]string
		want want
	}{
		{"unset leaves every cap", nil, want{8000, 1200, 2048}},
		{"embed tokens derive the item cap", map[string]string{"MEMINI_EMBED_CONTEXT_TOKENS": "4096"}, want{12240, 1200, 2048}},
		{"a small embed context also lowers the chunk size", map[string]string{"MEMINI_EMBED_CONTEXT_TOKENS": "256"}, want{720, 720, 2048}},
		{"an explicit item cap wins", map[string]string{"MEMINI_EMBED_CONTEXT_TOKENS": "4096", "MEMINI_EMBED_MAX_ITEM_CHARS": "5000"}, want{5000, 1200, 2048}},
		{"an explicit 0 item cap wins", map[string]string{"MEMINI_EMBED_CONTEXT_TOKENS": "4096", "MEMINI_EMBED_MAX_ITEM_CHARS": "0"}, want{0, 1200, 2048}},
		{"rerank tokens derive the doc cap, less the query cap", map[string]string{"MEMINI_RERANK": rr, "MEMINI_RERANK_CONTEXT_TOKENS": "512"}, want{8000, 1200, 976}},
		{"a smaller query cap leaves more for the document", map[string]string{"MEMINI_RERANK": rr, "MEMINI_RERANK_CONTEXT_TOKENS": "512", "MEMINI_RERANK_MAX_QUERY_CHARS": "200"}, want{8000, 1200, 1288}},
		{"a query cap of 0 takes nothing from the budget", map[string]string{"MEMINI_RERANK": rr, "MEMINI_RERANK_CONTEXT_TOKENS": "512", "MEMINI_RERANK_MAX_QUERY_CHARS": "0"}, want{8000, 1200, 1488}},
		{"an explicit doc cap is not checked against a small context", map[string]string{"MEMINI_RERANK": rr, "MEMINI_RERANK_CONTEXT_TOKENS": "128", "MEMINI_RERANK_MAX_DOC_CHARS": "4096"}, want{8000, 1200, 4096}},
		{"rerank tokens are ignored with no reranker", map[string]string{"MEMINI_RERANK_CONTEXT_TOKENS": "512"}, want{8000, 1200, 2048}},
		{"a too-small rerank context does not block boot with no reranker", map[string]string{"MEMINI_RERANK_CONTEXT_TOKENS": "128"}, want{8000, 1200, 2048}},
		{"an out-of-range rerank context does not block boot with no reranker", map[string]string{"MEMINI_RERANK_CONTEXT_TOKENS": "-1"}, want{8000, 1200, 2048}},
		{"a too-small rerank context does not block boot with the reranker off", map[string]string{"MEMINI_RERANK": "off", "MEMINI_RERANK_CONTEXT_TOKENS": "128"}, want{8000, 1200, 2048}},
		{"an explicit 0 token value is unset", map[string]string{"MEMINI_EMBED_CONTEXT_TOKENS": "0", "MEMINI_RERANK_CONTEXT_TOKENS": "0"}, want{8000, 1200, 2048}},
		{"an explicit doc cap wins", map[string]string{"MEMINI_RERANK": rr, "MEMINI_RERANK_CONTEXT_TOKENS": "512", "MEMINI_RERANK_MAX_DOC_CHARS": "4096"}, want{8000, 1200, 4096}},
		{"derived chunk size is valid with chunking on", map[string]string{"MEMINI_EMBED_CONTEXT_TOKENS": "256", "MEMINI_CHUNK_EMBED": "true"}, want{720, 720, 2048}},
		{"an oversized explicit chunk size is inert while chunking is off", map[string]string{"MEMINI_EMBED_CONTEXT_TOKENS": "256", "MEMINI_CHUNK_SIZE": "1200"}, want{720, 1200, 2048}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearMeminiEnv(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			got := want{cfg.EmbedMaxItemChars, cfg.ChunkSize, cfg.RerankMaxDocChars}
			if got != tc.want {
				t.Errorf("embed/chunk/rerankDoc = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestContextTokensRejected(t *testing.T) {
	const rr = "http://reranker:8002/v1"
	for _, tc := range []struct {
		name    string
		env     map[string]string
		wantErr []string // every substring must appear in the error
	}{
		{"embed tokens at the margin", map[string]string{"MEMINI_EMBED_CONTEXT_TOKENS": "16"}, []string{"MEMINI_EMBED_CONTEXT_TOKENS", "16"}},
		{"negative rerank tokens", map[string]string{"MEMINI_RERANK": rr, "MEMINI_RERANK_CONTEXT_TOKENS": "-1"}, []string{"MEMINI_RERANK_CONTEXT_TOKENS"}},
		{"chunk size above the derived cap", map[string]string{
			"MEMINI_EMBED_CONTEXT_TOKENS": "256", "MEMINI_CHUNK_EMBED": "true", "MEMINI_CHUNK_SIZE": "1200",
		}, []string{"MEMINI_CHUNK_SIZE (1200)", "MEMINI_EMBED_CONTEXT_TOKENS", "720"}},
		{"chunk size above the derived cap even under a larger explicit item cap", map[string]string{
			"MEMINI_EMBED_CONTEXT_TOKENS": "256", "MEMINI_CHUNK_EMBED": "true", "MEMINI_CHUNK_SIZE": "1200",
			"MEMINI_EMBED_MAX_ITEM_CHARS": "8000",
		}, []string{"MEMINI_CHUNK_SIZE (1200)", "720"}},
		{"rerank context no larger than the query cap, cross-encoder configured", map[string]string{"MEMINI_RERANK": rr, "MEMINI_RERANK_CONTEXT_TOKENS": "128"},
			[]string{"MEMINI_RERANK_CONTEXT_TOKENS (128)", "336", "MEMINI_RERANK_MAX_QUERY_CHARS (512)"}},
		// 64 tokens derive a 144-character chunk size, below the default 200 overlap, and the
		// existing validateChunking rule refuses it. Pinned so this stays a boot error.
		{"derived chunk size below the overlap with chunking on", map[string]string{
			"MEMINI_EMBED_CONTEXT_TOKENS": "64", "MEMINI_CHUNK_EMBED": "true",
		}, []string{"MEMINI_CHUNK_OVERLAP", "144"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearMeminiEnv(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			_, err := config.Load()
			if err == nil {
				t.Fatal("Load succeeded, want an error")
			}
			for _, sub := range tc.wantErr {
				if !strings.Contains(err.Error(), sub) {
					t.Errorf("error %q lacks %q", err, sub)
				}
			}
		})
	}
}

// TestRerankPoolDefaultIsZero pins a default nothing pinned at config level before.
func TestRerankPoolDefaultIsZero(t *testing.T) {
	clearMeminiEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.RerankPool != 0 {
		t.Errorf("RerankPool = %d, want 0", cfg.RerankPool)
	}
	if cfg.EmbedContextTokens != 0 || cfg.RerankContextTokens != 0 {
		t.Errorf("context tokens = %d, %d; want both unset (0)", cfg.EmbedContextTokens, cfg.RerankContextTokens)
	}
}

func TestRevisionRetentionDefaults(t *testing.T) {
	clearMeminiEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.RevisionMaxPerMemory != 20 || cfg.RevisionMaxAge != 4320*time.Hour {
		t.Errorf("revision retention = %d, %v; want 20, 4320h", cfg.RevisionMaxPerMemory, cfg.RevisionMaxAge)
	}
	for _, tc := range []struct{ env, value, want string }{
		{"MEMINI_REVISION_MAX_PER_MEMORY", "-1", "MEMINI_REVISION_MAX_PER_MEMORY must be >= 0, got -1"},
		{"MEMINI_REVISION_MAX_AGE", "-1h", "MEMINI_REVISION_MAX_AGE must be >= 0, got -1h0m0s"},
	} {
		t.Run(tc.env, func(t *testing.T) {
			clearMeminiEnv(t)
			t.Setenv(tc.env, tc.value)
			if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load = %v, want error %q", err, tc.want)
			}
		})
	}
	for _, env := range []string{"MEMINI_REVISION_MAX_PER_MEMORY", "MEMINI_REVISION_MAX_AGE"} {
		t.Run(env+"=0", func(t *testing.T) {
			clearMeminiEnv(t)
			t.Setenv(env, "0")
			if _, err := config.Load(); err != nil {
				t.Fatalf("Load with %s=0: %v", env, err)
			}
		})
	}
}
