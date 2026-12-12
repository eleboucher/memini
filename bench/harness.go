package bench

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/store"
)

// HarnessKs are the retrieval cutoffs a harness run reports by default.
var HarnessKs = []int{1, 3, 5, 10}

const (
	suiteCodingAgent = "codingagent"
	suiteLongContent = "longcontent"
	// EmbedderFake names the offline bag-of-words embedder in a report's config.
	EmbedderFake = "fake"
)

// harnessFusionAlpha is the hybrid fusion weight every harness run uses; the
// gate compares reports, so it is fixed rather than a flag.
const harnessFusionAlpha = 0.5

// IsHarnessSuite reports whether suite is one RunHarness measures.
func IsHarnessSuite(suite string) bool { return suite == suiteCodingAgent || suite == suiteLongContent }

// LoadHarnessSuite loads a harness suite's dataset and supersession metadata.
// The coding-agent suite reads dataPath; the long-content suite is generated
// and ignores it.
func LoadHarnessSuite(suite, dataPath string) (*Dataset, *CodingAgentMeta, error) {
	switch suite {
	case suiteCodingAgent:
		return LoadCodingAgent(dataPath)
	case suiteLongContent:
		ds, meta := LongContent()
		return ds, meta, nil
	default:
		return nil, nil, fmt.Errorf("bench: %q is not a harness suite (want codingagent|longcontent)", suite)
	}
}

// HarnessOpts configures RunHarness.
type HarnessOpts struct {
	Suite       string
	Mode        IngestMode    // "" = IngestUpsert
	Ks          []int         // nil = HarnessKs
	Plugin      PluginRequest // zero Limit = DefaultPluginRequest()
	Embedder    string        // "fake" or "openai-compatible"
	EmbedFamily string        // "bag-of-words" for fake
	QueryPrefix string
}

// RunHarness measures the hybrid, vector and keyword systems over ds on one
// shared store and returns the full report. Pass order is fixed: ingest, the
// plugin-request pass, the rank passes, then stored-tier counts. The plugin
// pass precedes the rank passes because a recall reinforces the rows it
// returns, which would change what the plugin pass sees.
func RunHarness(
	ctx context.Context, st store.Store, e embed.Embedder, ds *Dataset, meta *CodingAgentMeta, o HarnessOpts,
) (*Report, error) {
	if o.Mode == "" {
		o.Mode = IngestUpsert
	}
	if o.Ks == nil {
		o.Ks = HarnessKs
	}
	if o.Plugin.Limit == 0 {
		o.Plugin = DefaultPluginRequest()
	}
	var superseded map[string]string
	if meta != nil {
		superseded = meta.SupersededBy
	}

	systems := MeminiSystemsOpts(st, e, SystemOpts{
		QueryPrefix: o.QueryPrefix, FusionAlpha: harnessFusionAlpha, Mode: o.Mode,
		Dated: true, RecallNow: LatestNow(ds), Deterministic: true,
	})
	hybrid := systems[0]
	start := time.Now()
	if err := hybrid.Ingest(ctx, ds.Items); err != nil {
		return nil, fmt.Errorf("bench: ingest: %w", err)
	}

	ingestMs := float64(time.Since(start).Microseconds()) / 1000

	rep := &Report{Version: ReportVersion}
	pr, ok := hybrid.(PluginRecaller)
	if !ok {
		return nil, fmt.Errorf("bench: %s cannot answer plugin requests", hybrid.Name())
	}
	plugin, outcomes, err := RunPlugin(ctx, pr, ds, superseded, o.Plugin)
	if err != nil {
		return nil, err
	}
	rep.Plugin = plugin

	rep.Questions = make([]QuestionOutcome, len(ds.Questions))
	for i, q := range ds.Questions {
		rep.Questions[i] = QuestionOutcome{
			Query: q.Query, Category: q.Category, Answerable: len(q.Gold) > 0,
			Ranks: map[string]int{}, Plugin: &outcomes[i],
		}
	}
	for _, sys := range systems {
		rs, ranks, err := RunRanks(ctx, sys, ds, o.Ks)
		if err != nil {
			return nil, err
		}
		for i := range rs {
			rs[i].IngestMs = ingestMs // RunRanks sees the shared store already ingested
		}
		rep.Results = append(rep.Results, rs...)
		for i, r := range ranks {
			rep.Questions[i].Ranks[sys.Name()] = r
		}
	}

	tc, ok := hybrid.(TierCounter)
	if !ok {
		return nil, fmt.Errorf("bench: %s cannot count stored tiers", hybrid.Name())
	}
	if rep.Stored, err = tc.TierCounts(ctx, ds); err != nil {
		return nil, fmt.Errorf("bench: count stored tiers: %w", err)
	}

	var docPfx string
	if o.Mode == IngestUpsert {
		docPfx = os.Getenv("MEMINI_EMBED_DOC_PREFIX")
	}
	rep.Config = ReportConfig{
		Suite: o.Suite, Dataset: ds.Name, DatasetHash: DatasetHash(ds, superseded),
		IngestMode: string(o.Mode), Dated: true, Ks: o.Ks, Concurrency: 1, FusionAlpha: harnessFusionAlpha,
		Embedder: o.Embedder, EmbedFamily: o.EmbedFamily, EmbedDims: e.Dims(),
		QueryPrefix: o.QueryPrefix, DocPrefix: docPfx,
	}
	return rep, nil
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// BaselineName is the file name a baseline for this run is stored under.
func BaselineName(suite, embedder, family string, dims int, mode IngestMode) string {
	if embedder == EmbedderFake {
		return fmt.Sprintf("%s-fake-%s.json", suite, mode)
	}
	slug := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(family), "-"), "-")
	return fmt.Sprintf("%s-real-%s-%d-%s.json", suite, slug, dims, mode)
}
