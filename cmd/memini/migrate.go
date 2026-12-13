package main

import (
	"context"
	"fmt"
	"io"
	"sort"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/logging"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/store"
)

// migrateScopesYes gates whether `memini migrate scopes` applies its changes.
// Mirrors reembed's confirm pattern (dry-run report by default, --yes to
// apply) rather than namespace move's bare --dry-run flag: like reembed,
// this command both moves data AND tombstones records (the post-merge dedup
// pass), so it gets the stronger, opt-in-to-write default.
var migrateScopesYes bool

var migrateCmd = &cobra.Command{
	Use:   "migrate",
	Short: "One-shot data migrations",
}

// migrateFTSYes gates whether `memini migrate fts-namespace` rebuilds the index.
var migrateFTSYes bool

var migrateFTSNamespaceCmd = &cobra.Command{
	Use:   "fts-namespace",
	Short: "Rebuild the SQLite keyword index so a keyword search stops fetching other namespaces' rows",
	Long: "The SQLite keyword index holds no namespace, so a keyword search matches the query " +
		"against every namespace in the store and discards the other namespaces' rows afterwards. " +
		"This command rebuilds the index with the namespace in it, after which the index returns only " +
		"the rows of the namespace asked about. A search still slows as the whole store grows, but " +
		"much less than before. Search results are the same memories; " +
		"keyword scores shift slightly, because each indexed row is one token longer.\n\n" +
		"It is optional and one-way: a store that is not migrated keeps working as before. Back up " +
		"the database file first and stop the server while it runs (the rebuild is one transaction " +
		"and blocks writers). A release older than this one can still read and write a migrated " +
		"store, but the rows it writes or moves are invisible to keyword search until this release " +
		"opens the store again and repairs them. SQLite only; Postgres already filters by namespace.\n\n" +
		"Defaults to a dry-run report; pass --yes to apply. Re-running it on a migrated store does nothing.",
	RunE: runMigrateFTSNamespace,
}

// migrateVecYes gates whether `memini migrate vec-metadata` rebuilds the
// index; migrateVecUndo makes it rebuild the index without the columns.
var migrateVecYes, migrateVecUndo bool

var migrateVecMetadataCmd = &cobra.Command{
	Use:   "vec-metadata",
	Short: "Rebuild the SQLite vector index so a vector search skips tombstoned, expired and other-tier rows inside the scan",
	Long: "The SQLite vector index holds only the namespace and the vector, so a vector search takes the " +
		"nearest rows first and drops tombstoned, expired and other-tier memories afterwards. When those " +
		"crowd the nearest rows the search scans the namespace up to three times and can still miss live " +
		"memories. This command rebuilds the index with each memory's tier and liveness in it, after which " +
		"the scan skips those rows itself. Search results are the same memories, or more of them where " +
		"the old search ran out of room.\n\n" +
		"It is optional: a store that is not migrated keeps working as before. Back up the database file " +
		"first and stop the server while it runs (the rebuild is one transaction and blocks writers). " +
		"A release older than this one can read a migrated store but cannot store a vector in it: its " +
		"writes of memories with an embedding fail. Run this command with --undo --yes before going back " +
		"to an older release. SQLite only.\n\n" +
		"Defaults to a dry-run report; pass --yes to apply. Re-running it on a migrated store does nothing.",
	RunE: runMigrateVecMetadata,
}

var migrateScopesCmd = &cobra.Command{
	Use:   "scopes",
	Short: "Merge <tenant>/_shared namespaces into <tenant> (old shared-scope model -> ancestor cascade)",
	Long: "The old scope model merged a `<tenant>/_shared` namespace read-only into every " +
		"sibling under <tenant> (and, separately, a MEMINI_GLOBAL_NAMESPACE merged into every " +
		"namespace store-wide). The new model has interior namespaces AS the shared layer via " +
		"the ancestor cascade, so this command folds the old data forward: every namespace " +
		"literally named \"<prefix>/_shared\" is moved into \"<prefix>\" (link endpoints follow " +
		"along), then a dedup pass runs against the target to collapse any facts the merge just " +
		"duplicated. A bare \"_shared\" (no prefix) has no parent to merge into and is left " +
		"alone, reported as a note. Idempotent: once no \"<prefix>/_shared\" namespace holds any " +
		"memories, re-running finds nothing to do.\n\n" +
		"Defaults to a dry-run report; pass --yes to apply.",
	RunE: runMigrateScopes,
}

func init() {
	migrateScopesCmd.Flags().BoolVar(&migrateScopesYes, "yes", false,
		"apply the migration, including the post-merge dedup pass (default is a dry-run report)")
	migrateCmd.AddCommand(migrateScopesCmd)
	migrateFTSNamespaceCmd.Flags().BoolVar(&migrateFTSYes, "yes", false,
		"rebuild the keyword index (default is a dry-run report)")
	migrateCmd.AddCommand(migrateFTSNamespaceCmd)
	migrateVecMetadataCmd.Flags().BoolVar(&migrateVecYes, "yes", false,
		"rebuild the vector index (default is a dry-run report)")
	migrateVecMetadataCmd.Flags().BoolVar(&migrateVecUndo, "undo", false,
		"rebuild the vector index without the columns, as an older release needs it")
	migrateCmd.AddCommand(migrateVecMetadataCmd)
	rootCmd.AddCommand(migrateCmd)
}

func runMigrateScopes(cmd *cobra.Command, _ []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	dryRun := !migrateScopesYes
	// The post-merge dedup pass (gap G14) is mandatory whenever data actually
	// moves, so an apply run needs a working embedder up front: fail before
	// touching anything rather than moving data and then erroring mid-dedup.
	if !dryRun && cfg.EmbedBaseURL == "" {
		return fmt.Errorf("no embeddings endpoint configured; set MEMINI_EMBED_BASE_URL before running " +
			"migrate scopes with --yes (the post-merge dedup pass needs it)")
	}

	log := logging.New(cfg.LogLevel, cfg.LogFormat)

	return withLocalStore(cmd.Context(), func(st store.Store) error {
		opts := maintenance.ScopesOptions{DryRun: dryRun}
		if !dryRun {
			embedder, err := buildEmbedder(cfg, log)
			if err != nil {
				return err
			}
			opts.Embedder = embedder
		}
		return migrateScopesOn(cmd.Context(), cmd.OutOrStdout(), st, opts)
	})
}

// migrateScopesOn runs MigrateScopes against st and prints the report. On a
// mid-migration error the partial report still prints first — merges already
// committed by then must reach the operator (an aborted 3rd of 5 merges would
// otherwise leave no record of the 2 that completed) — then the error is
// returned for the usual non-zero exit.
func migrateScopesOn(ctx context.Context, out io.Writer, st store.Store, opts maintenance.ScopesOptions) error {
	rep, err := maintenance.MigrateScopes(ctx, st, opts)
	if err != nil {
		if len(rep.Merges) > 0 || len(rep.BareShared) > 0 || rep.GlobalNamespaceEnv != "" {
			printScopesReport(out, rep)
		}
		fmt.Fprintf(out, "migration stopped early: the merges above (if any) have committed; "+ //nolint:errcheck
			"fix the error and re-run to continue (the command is idempotent)\n")
		return err
	}
	printScopesReport(out, rep)
	return nil
}

func printScopesReport(out io.Writer, rep maintenance.ScopesReport) {
	if rep.GlobalNamespaceEnv != "" {
		fmt.Fprintf(out, "MEMINI_GLOBAL_NAMESPACE=%q is set; it is a dead knob under the ancestor/home/link "+ //nolint:errcheck
			"cascade and this command does NOT rewrite it. Adopt manually:\n", rep.GlobalNamespaceEnv)
		fmt.Fprintf(out, "  single-operator: set MEMINI_HOME=%q on clients that read this global\n", //nolint:errcheck
			rep.GlobalNamespaceEnv)
		fmt.Fprintf(out, "  team-wide: for each consumer namespace <ns>, run: "+ //nolint:errcheck
			"memini link add <ns> %q\n\n", rep.GlobalNamespaceEnv)
	}

	if len(rep.Merges) == 0 && len(rep.BareShared) == 0 {
		fmt.Fprintln(out, "nothing to do: no <tenant>/_shared namespaces found") //nolint:errcheck
		return
	}

	verb := "migrate scopes"
	if rep.DryRun {
		verb += " (dry-run)"
	}
	fmt.Fprintf(out, "%s: %d merge(s)\n", verb, len(rep.Merges)) //nolint:errcheck
	if len(rep.Merges) > 0 {
		tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "  FROM\tTO\tMOVED\tDEDUP CLUSTERS\tDEDUP TOMBSTONED") //nolint:errcheck
		for _, m := range rep.Merges {
			fmt.Fprintf(tw, "  %s\t%s\t%d\t%d\t%d\n", //nolint:errcheck
				m.From, m.To, m.Moved, m.DedupClusters, m.DedupTombstoned)
		}
		_ = tw.Flush()
	}

	if len(rep.BareShared) > 0 {
		sort.Strings(rep.BareShared)
		for _, ns := range rep.BareShared {
			fmt.Fprintf(out, "note: namespace %q has no parent to merge into; left untouched "+ //nolint:errcheck
				"(it's likely meant to be someone's home namespace, or a link source/target).\n", ns)
		}
	}
}

// ftsNamespaceMigrator is the SQLite store's keyword-index migration.
type ftsNamespaceMigrator interface {
	HasFTSNamespace() bool
	MigrateFTSNamespace(ctx context.Context, progress func(done, total int64)) (int64, error)
}

func runMigrateFTSNamespace(cmd *cobra.Command, _ []string) error {
	return withLocalStore(cmd.Context(), func(st store.Store) error {
		return migrateFTSNamespaceOn(cmd.Context(), cmd.OutOrStdout(), st, migrateFTSYes)
	})
}

func migrateFTSNamespaceOn(ctx context.Context, out io.Writer, st store.Store, apply bool) error {
	m, ok := st.(ftsNamespaceMigrator)
	if !ok {
		fmt.Fprintln(out, "nothing to do: this applies to the SQLite backend only") //nolint:errcheck
		return nil
	}
	if m.HasFTSNamespace() {
		fmt.Fprintln(out, "nothing to do: the keyword index already holds the namespace") //nolint:errcheck
		return nil
	}
	if !apply {
		fmt.Fprintln(out, "migrate fts-namespace (dry-run): the keyword index holds no namespace and would be rebuilt.") //nolint:errcheck
		fmt.Fprintln(out, "Back up the database file and stop the server, then re-run with --yes.")                      //nolint:errcheck
		return nil
	}
	start := time.Now()
	n, err := m.MigrateFTSNamespace(ctx, func(done, total int64) {
		fmt.Fprintf(out, "  copied %d of %d\n", done, total) //nolint:errcheck
	})
	if err != nil {
		return fmt.Errorf("the keyword index was left as it was: %w", err)
	}
	fmt.Fprintf(out, "migrate fts-namespace: rebuilt the keyword index for %d memories in %s\n", //nolint:errcheck
		n, time.Since(start).Round(time.Millisecond))
	return nil
}

// vecMetadataMigrator is the SQLite store's vector-index migration.
type vecMetadataMigrator interface {
	HasVecMetadata() bool
	MigrateVecMetadata(ctx context.Context, withMeta bool, progress func(done, total int64)) (int64, error)
}

func runMigrateVecMetadata(cmd *cobra.Command, _ []string) error {
	return withLocalStore(cmd.Context(), func(st store.Store) error {
		return migrateVecMetadataOn(cmd.Context(), cmd.OutOrStdout(), st, migrateVecYes, migrateVecUndo)
	})
}

func migrateVecMetadataOn(ctx context.Context, out io.Writer, st store.Store, apply, undo bool) error {
	m, ok := st.(vecMetadataMigrator)
	if !ok {
		fmt.Fprintln(out, "nothing to do: this applies to the SQLite backend only") //nolint:errcheck
		return nil
	}
	if m.HasVecMetadata() != undo {
		if undo {
			fmt.Fprintln(out, "nothing to do: the vector index has no tier and liveness columns") //nolint:errcheck
		} else {
			fmt.Fprintln(out, "nothing to do: the vector index already holds the tier and liveness") //nolint:errcheck
		}
		return nil
	}
	what := "add the tier and liveness columns to"
	if undo {
		what = "remove the tier and liveness columns from"
	}
	if !apply {
		fmt.Fprintf(out, "migrate vec-metadata (dry-run): would rebuild the vector index to %s it.\n", what) //nolint:errcheck
		fmt.Fprintln(out, "Back up the database file and stop the server, then re-run with --yes.")          //nolint:errcheck
		return nil
	}
	start := time.Now()
	n, err := m.MigrateVecMetadata(ctx, !undo, func(done, total int64) {
		fmt.Fprintf(out, "  copied %d of at most %d\n", done, total) //nolint:errcheck
	})
	if err != nil {
		return fmt.Errorf("the vector index was left as it was: %w", err)
	}
	fmt.Fprintf(out, "migrate vec-metadata: rebuilt the vector index for %d vectors in %s to %s it\n", //nolint:errcheck
		n, time.Since(start).Round(time.Millisecond), what)
	return nil
}
