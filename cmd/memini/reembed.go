package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/extract"
	"github.com/eleboucher/memini/internal/logging"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/store"
)

var (
	reembedNamespace   string
	reembedYes         bool
	reembedBatch       int
	reembedDimsChanged bool
)

var reembedCmd = &cobra.Command{
	Use:   "reembed",
	Short: "Re-embed every memory under the currently configured embedding model",
	Long: "Recompute and rewrite the vector for every stored memory using the " +
		"model named by MEMINI_EMBED_MODEL, so the store can switch embedding models " +
		"without being rebuilt from an export. On success the store's recorded embedding " +
		"model is updated so the startup guard accepts the new model.\n\n" +
		"A change of embedding dimensionality (MEMINI_EMBED_DIMS) is a migration, not a " +
		"rename: pass --dims-changed (or set MEMINI_REEMBED_ON_DIMS_CHANGE=true) and the " +
		"command rebuilds the vector index at the new width, dropping every stored vector, " +
		"then re-embeds every memory.\n\n" +
		"With MEMINI_EMBED_KEEP_RETIRED set, the current vectors are kept instead, " +
		"MEMINI_EMBED_DIMS may change without --dims-changed, and switching back to a kept " +
		"model and width embeds only the memories whose content changed since.",
	RunE: runReembed,
}

func init() {
	reembedCmd.Flags().StringVar(&reembedNamespace, "namespace", "",
		"limit to a single namespace (default: every namespace)")
	reembedCmd.Flags().BoolVar(&reembedYes, "yes", false,
		"apply the re-embedding (default is a dry-run report)")
	reembedCmd.Flags().IntVar(&reembedBatch, "batch", 0,
		"memories embedded per request (0 = default)")
	reembedCmd.Flags().BoolVar(&reembedDimsChanged, "dims-changed", false,
		"the configured MEMINI_EMBED_DIMS differs from the store's width: rebuild the vector index "+
			"at the new width (dropping every stored vector) and re-embed every memory; "+
			"MEMINI_REEMBED_ON_DIMS_CHANGE=true has the same effect")
	rootCmd.AddCommand(reembedCmd)
}

func runReembed(cmd *cobra.Command, _ []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.EmbedBaseURL == "" {
		return fmt.Errorf("no embeddings endpoint configured; set MEMINI_EMBED_BASE_URL before re-embedding")
	}

	log := logging.New(cfg.LogLevel, cfg.LogFormat)
	out := cmd.OutOrStdout()

	// The re-embed runs SQLite transactions that need the temporary directory
	// to be writable; sqlite-vec masks a failure there as a generic
	// SQLITE_ERROR, so check before anything touches the store.
	if err := checkTempDirWritable(cfg); err != nil {
		return err
	}

	plan, done, err := prepareReembedDims(cmd, cfg, log)
	if err != nil || done {
		return err
	}

	// openStore (not buildStore) so the embed-model guard doesn't reject the very
	// model change this command exists to perform.
	st, err := openStore(cmd.Context(), cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	if from := recordedEmbedModel(cmd.Context(), st); from != "" && from != cfg.EmbedModel {
		fmt.Fprintf(out, "embedding model: %q -> %q\n", from, cfg.EmbedModel) //nolint:errcheck
	} else {
		fmt.Fprintf(out, "embedding model: %q\n", cfg.EmbedModel) //nolint:errcheck
	}
	if plan.Migrate || plan.Resume {
		suffix := ""
		if plan.Resume {
			suffix = " (resuming an interrupted migration)"
		}
		fmt.Fprintf(out, "embedding dims: %d -> %d%s\n", //nolint:errcheck
			plan.Stored, cfg.EmbedDims, suffix)
	}

	var namespaces []string
	if reembedNamespace != "" {
		namespaces = []string{reembedNamespace}
	}

	live, switching, err := needsVectorSwitch(cmd.Context(), st, cfg)
	if err != nil {
		return err
	}
	if switching && len(namespaces) > 0 {
		return fmt.Errorf("--namespace cannot be used to switch from %s to %s/%d: the switch covers every namespace",
			live, cfg.EmbedModel, cfg.EmbedDims)
	}
	if switching && !reembedYes {
		fmt.Fprintf(out, "dry-run: would keep the %s vectors and switch to %s/%d, "+ //nolint:errcheck
			"embedding every memory without a kept vector (re-run with --yes to apply)\n",
			live, cfg.EmbedModel, cfg.EmbedDims)
		return nil
	}

	if !reembedYes {
		n, err := countMemories(cmd.Context(), st, namespaces)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "dry-run: %d memories would be re-embedded (re-run with --yes to apply)\n", n) //nolint:errcheck
		return nil
	}

	embedder, err := buildEmbedder(cfg, log)
	if err != nil {
		return err
	}

	w := cmd.ErrOrStderr()
	var onProgress func(done, total int)
	if isTerminal(w) {
		onProgress = func(done, total int) {
			fmt.Fprintf(w, "\r\033[Kre-embedding... %d/%d", done, total) //nolint:errcheck
		}
	}
	var rep maintenance.ReembedReport
	if switching {
		rep, err = switchVectorSet(cmd.Context(), st, embedder, cfg, log, onProgress)
	} else {
		rep, err = maintenance.Reembed(cmd.Context(), st, embedder, namespaces, reembedBatch, reembedIndexText(cfg), onProgress)
	}
	if isTerminal(w) {
		fmt.Fprint(w, "\r\033[K") //nolint:errcheck
	}
	if err != nil {
		return err
	}

	// Record the new model only after every vector was rewritten, so an
	// interrupted run leaves the guard pointing at the old (still-majority)
	// model.
	if ems, ok := st.(store.EmbedModelStore); ok {
		if err := ems.SetEmbedModel(cmd.Context(), cfg.EmbedModel); err != nil {
			return fmt.Errorf("reembed completed but recording the model failed: %w", err)
		}
	}
	// The migration marker (if one was set by --dims-changed or resumed) clears
	// only now that every vector is at the target width.
	if plan.Migrate || plan.Resume {
		if err := clearDimsMarker(cmd.Context(), cfg); err != nil {
			return fmt.Errorf("reembed completed but clearing the dims migration marker failed: %w", err)
		}
	}

	fmt.Fprintf(out, "re-embedded %d memories across %d namespaces\n", //nolint:errcheck
		rep.Reembedded, rep.Namespaces)
	return nil
}

// recordedEmbedModel returns the store's recorded model, or "" (best-effort, for display).
func recordedEmbedModel(ctx context.Context, st store.Store) string {
	ems, ok := st.(store.EmbedModelStore)
	if !ok {
		return ""
	}
	model, err := ems.EmbedModel(ctx)
	if err != nil {
		return ""
	}
	return model
}

// countMemories totals the rows the re-embed pass would touch, for the dry-run report.
func countMemories(ctx context.Context, st store.Store, namespaces []string) (int, error) {
	if len(namespaces) == 0 {
		all, err := st.ListNamespaces(ctx)
		if err != nil {
			return 0, err
		}
		namespaces = all
	}
	f := store.Filter{IncludeExpired: true, IncludeSuperseded: true}
	var n int
	for _, ns := range namespaces {
		mems, err := st.List(ctx, ns, f, 0)
		if err != nil {
			return 0, err
		}
		n += len(mems)
	}
	return n, nil
}

// reembedIndexText is the text a re-embed builds each vector from, matching
// the server's write path: content plus extracted facts with
// MEMINI_EMBED_FACT_KEYS on, else nil (the content itself).
func reembedIndexText(cfg *config.Config) func(string) string {
	if !cfg.EmbedFactKeys {
		return nil
	}
	return func(content string) string { return extract.IndexText(content, cfg.ExtractStrict) }
}

// prepareReembedDims runs the dims-migration steps that come before the store
// can be opened: a store whose vectors were built at another width cannot open
// at all until the index has been rebuilt. Either --dims-changed or
// MEMINI_REEMBED_ON_DIMS_CHANGE authorizes the migration; without one the guard
// errors out with the escape hatches. done is true when the command has
// finished (a dry run).
func prepareReembedDims(cmd *cobra.Command, cfg *config.Config, log *slog.Logger) (dimsPlan, bool, error) {
	out := cmd.OutOrStdout()
	plan, err := planEmbedDims(cmd.Context(), cfg)
	if err != nil {
		return plan, false, err
	}
	if err := guardEmbedDims(plan, cfg, reembedDimsChanged || cfg.ReembedOnDimsChange); err != nil {
		return plan, false, err
	}
	if (plan.Migrate || plan.Resume) && reembedNamespace != "" {
		return plan, false, fmt.Errorf("--namespace cannot limit a dims migration: the vector index is store-wide, " +
			"so dropping every stored vector means the re-embed must cover every namespace too " +
			"(drop --namespace to migrate)")
	}
	if !plan.Migrate {
		return plan, false, nil
	}
	if !reembedYes {
		// The store cannot be opened at the old width to count the memories
		// it holds, so report the plan.
		_, _ = fmt.Fprintf(out, "embedding dims: %d -> %d\n", plan.Stored, cfg.EmbedDims)
		_, _ = fmt.Fprintf(out, "dry-run: the vector index would be rebuilt at %d dims (dropping every stored "+
			"vector), every memory re-embedded, and the embedding model recorded; "+
			"re-run with --yes to apply\n", cfg.EmbedDims)
		return plan, true, nil
	}
	log.Warn("embedding dims changed; rebuilding the vector index — every stored vector is dropped "+
		"and every memory re-embedded", "from", plan.Stored, "to", plan.Configured)
	if err := beginDimsMigration(cmd.Context(), cfg, plan.Configured); err != nil {
		// A concurrent migration may have completed between the probe and
		// here. Re-plan once: a converged store (width at the target, no
		// marker) needs no rebuild, and the run continues as an ordinary
		// re-embed; any other state keeps the error.
		if plan2, err2 := planEmbedDims(cmd.Context(), cfg); err2 == nil && !plan2.Migrate && !plan2.Resume {
			_, _ = fmt.Fprintln(out, "embedding-dims migration already converged (concurrent run); "+
				"continuing as an ordinary re-embed")
			return plan2, false, nil
		}
		return plan, false, err
	}
	return plan, false, nil
}
