package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/store"
)

// vectorKey names a vector set: the model that produced it and its width.
type vectorKey struct {
	model string
	dims  int
}

func (k vectorKey) String() string { return fmt.Sprintf("%s/%d", k.model, k.dims) }

// liveVectorKey reads which model and width the store's live vectors belong
// to. An unrecorded model reads as the configured one.
func liveVectorKey(ctx context.Context, st store.Store, cfg *config.Config) (vectorKey, error) {
	k := vectorKey{model: cfg.EmbedModel, dims: cfg.EmbedDims}
	if ems, ok := st.(store.EmbedModelStore); ok {
		m, err := ems.EmbedModel(ctx)
		if err != nil {
			return k, err
		}
		if m != "" {
			k.model = m
		}
	}
	if va, ok := st.(store.VectorArchiveStore); ok && cfg.EmbedKeepRetired {
		d, err := va.VectorDims(ctx)
		if err != nil {
			return k, err
		}
		k.dims = d
	}
	return k, nil
}

// switchMarker is the value of store.MetaVectorSwitch.
type switchMarker struct {
	Model string `json:"model"`
	Dims  int    `json:"dims"`
}

// switchUnderWay reports whether an earlier switch started and did not
// finish, so the live vectors are a mix.
func switchUnderWay(ctx context.Context, st store.Store) (bool, error) {
	ms, ok := st.(store.MetaStore)
	if !ok {
		return false, nil
	}
	v, err := ms.Meta(ctx, store.MetaVectorSwitch)
	return v != "", err
}

// needsVectorSwitch reports whether the configured model and width differ from
// the live vectors (or a switch is under way), with MEMINI_EMBED_KEEP_RETIRED
// set. It returns the live set for messages.
func needsVectorSwitch(ctx context.Context, st store.Store, cfg *config.Config) (vectorKey, bool, error) {
	live, err := liveVectorKey(ctx, st, cfg)
	if err != nil || !cfg.EmbedKeepRetired {
		return live, false, err
	}
	if _, ok := st.(store.VectorArchiveStore); !ok {
		return live, false, nil
	}
	busy, err := switchUnderWay(ctx, st)
	if err != nil {
		return live, false, err
	}
	return live, busy || live != (vectorKey{model: cfg.EmbedModel, dims: cfg.EmbedDims}), nil
}

// switchVectorSet moves the store from its live vectors to the configured
// model and width, keeping the outgoing vectors (MEMINI_EMBED_KEEP_RETIRED):
//
//  1. keep the live vectors as the set of their model and width, unless a
//     switch is already under way (then they are a mix, and the set kept when
//     it started is the one to keep);
//  2. mark the switch, resize the vector tables if the width changes;
//  3. restore the target's kept set, if any, for every memory whose content is
//     unchanged, and embed the rest;
//  4. record the model, delete the restored set, clear the mark.
//
// An interrupted switch resumes from step 2 on the next run, towards whatever
// model and width are configured then, so going back to the old model is a
// switch like any other.
func switchVectorSet(
	ctx context.Context, st store.Store, emb embed.Embedder, cfg *config.Config, log *slog.Logger,
	onProgress func(done, total int),
) (maintenance.ReembedReport, error) {
	var rep maintenance.ReembedReport
	va, ok := st.(store.VectorArchiveStore)
	ms, okMeta := st.(store.MetaStore)
	ems, okModel := st.(store.EmbedModelStore)
	if !ok || !okMeta || !okModel {
		return rep, errors.New("this store cannot keep retired vectors")
	}
	unlock, err := va.LockVectorSwitch(ctx)
	if err != nil {
		return rep, err
	}
	defer unlock()

	target := vectorKey{model: cfg.EmbedModel, dims: cfg.EmbedDims}
	live, err := liveVectorKey(ctx, st, cfg)
	if err != nil {
		return rep, err
	}
	busy, err := switchUnderWay(ctx, st)
	if err != nil {
		return rep, err
	}
	if !busy && live == target {
		return rep, nil // another process finished it while this one waited
	}
	if !busy {
		n, err := va.ArchiveVectors(ctx, live.model, live.dims)
		if err != nil {
			return rep, err
		}
		log.Info("kept the outgoing vectors", "set", live.String(), "memories", n)
	} else {
		log.Warn("resuming an embedding switch that did not finish", "to", target.String())
	}
	mark, err := json.Marshal(switchMarker{Model: target.model, Dims: target.dims})
	if err != nil {
		return rep, err
	}
	if err := ms.SetMeta(ctx, store.MetaVectorSwitch, string(mark)); err != nil {
		return rep, err
	}
	if live.dims != target.dims {
		if err := va.ResizeVectors(ctx, target.dims); err != nil {
			return rep, err
		}
	}
	refs, err := va.RestoreVectors(ctx, target.model, target.dims)
	if err != nil {
		return rep, err
	}
	if len(refs) > 0 {
		log.Info("restored kept vectors", "set", target.String(), "memories", len(refs))
	}
	skip := make(map[store.MemoryRef]bool, len(refs))
	for _, r := range refs {
		skip[r] = true
	}
	rep, err = maintenance.ReembedExcept(ctx, st, emb, nil, 0, reembedIndexText(cfg), onProgress, skip)
	if err != nil {
		return rep, err
	}
	if err := ems.SetEmbedModel(ctx, target.model); err != nil {
		return rep, err
	}
	if _, err := va.DropVectorSet(ctx, target.model, target.dims); err != nil {
		return rep, err
	}
	return rep, ms.SetMeta(ctx, store.MetaVectorSwitch, "")
}

var vectorsCmd = &cobra.Command{
	Use:   "vectors",
	Short: "List or delete the vector sets kept for retired embedding models",
	Long: "With MEMINI_EMBED_KEEP_RETIRED set, a change of embedding model or width keeps the " +
		"outgoing vectors so that switching back re-embeds only what changed. These commands " +
		"show those kept sets and delete the ones you no longer need.",
}

var vectorsLsCmd = &cobra.Command{
	Use:   "ls",
	Short: "List the kept vector sets and the live one",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, st, va, err := openVectorStore(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		live, err := liveVectorKey(cmd.Context(), st, cfg)
		if err != nil {
			return err
		}
		sets, err := va.ListVectorSets(cmd.Context())
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "MODEL\tDIMS\tMEMORIES\tSTATE")            //nolint:errcheck
		fmt.Fprintf(w, "%s\t%d\t-\tlive\n", live.model, live.dims) //nolint:errcheck
		for _, s := range sets {
			fmt.Fprintf(w, "%s\t%d\t%d\tkept %s\n", s.Model, s.Dims, s.Rows, //nolint:errcheck
				s.ArchivedAt.Format("2006-01-02 15:04"))
		}
		return w.Flush()
	},
}

var (
	vectorsDropModel string
	vectorsDropDims  int
)

var vectorsDropCmd = &cobra.Command{
	Use:   "drop",
	Short: "Delete a kept vector set",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		if vectorsDropModel == "" || vectorsDropDims <= 0 {
			return errors.New("--model and --dims are required")
		}
		_, st, va, err := openVectorStore(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		n, err := va.DropVectorSet(cmd.Context(), vectorsDropModel, vectorsDropDims)
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "deleted %d kept vectors of %s/%d\n", n, vectorsDropModel, vectorsDropDims) //nolint:errcheck
		return nil
	},
}

// openVectorStore opens the store without the model guard: listing or
// dropping kept sets is safe whatever the configured model.
func openVectorStore(ctx context.Context) (*config.Config, store.Store, store.VectorArchiveStore, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, nil, err
	}
	st, err := openStore(ctx, cfg)
	if err != nil {
		return nil, nil, nil, err
	}
	va, ok := st.(store.VectorArchiveStore)
	if !ok {
		_ = st.Close()
		return nil, nil, nil, errors.New("this store cannot keep retired vectors")
	}
	return cfg, st, va, nil
}

func init() {
	vectorsDropCmd.Flags().StringVar(&vectorsDropModel, "model", "", "model of the set to delete")
	vectorsDropCmd.Flags().IntVar(&vectorsDropDims, "dims", 0, "width of the set to delete")
	vectorsCmd.AddCommand(vectorsLsCmd, vectorsDropCmd)
	rootCmd.AddCommand(vectorsCmd)
}
