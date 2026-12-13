package maintenance

import (
	"context"
	"fmt"
	"slices"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// ReembedReport summarizes a re-embedding pass.
type ReembedReport struct {
	Namespaces int `json:"namespaces"`
	Total      int `json:"total"`
	Reembedded int `json:"reembedded"`
}

// Reembed recomputes and rewrites every memory's vector with emb, migrating a
// store to a new embedding model in place. It embeds indexText(content), the
// text the write path embeds (nil means the content itself), including expired
// and superseded rows so the vector index stays consistent. Dims can't change here (the store rejects mismatched
// widths). namespaces restricts the pass when non-empty. Callers that changed
// the model should record it with store.SetEmbedModel afterwards.
func Reembed(
	ctx context.Context, st store.Store, emb embed.Embedder,
	namespaces []string, batchSize int, indexText func(string) string, onProgress func(done, total int),
) (ReembedReport, error) {
	return ReembedExcept(ctx, st, emb, namespaces, batchSize, indexText, onProgress, nil)
}

// ReembedExcept is Reembed leaving out the memories in skip, which already
// hold a vector of the current model (restored from a kept set, see
// store.VectorArchiveStore). They count in Total but not in Reembedded.
func ReembedExcept(
	ctx context.Context, st store.Store, emb embed.Embedder,
	namespaces []string, batchSize int, indexText func(string) string, onProgress func(done, total int),
	skip map[store.MemoryRef]bool,
) (ReembedReport, error) {
	if batchSize <= 0 {
		batchSize = 128
	}
	var rep ReembedReport

	if len(namespaces) == 0 {
		all, err := st.ListNamespaces(ctx)
		if err != nil {
			return rep, err
		}
		namespaces = all
	}

	// Include expired/superseded rows: their vectors are in the index too, so
	// skipping them would leave the store half-migrated.
	f := store.Filter{IncludeExpired: true, IncludeSuperseded: true}

	for _, ns := range namespaces {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		mems, err := st.List(ctx, ns, f, 0)
		if err != nil {
			return rep, fmt.Errorf("reembed: list %q: %w", ns, err)
		}
		if len(mems) == 0 {
			continue
		}
		rep.Namespaces++
		rep.Total += len(mems)
		if len(skip) > 0 {
			mems = slices.DeleteFunc(mems, func(m *memory.Memory) bool {
				return skip[store.MemoryRef{Namespace: ns, ID: m.ID}]
			})
		}

		for start := 0; start < len(mems); start += batchSize {
			end := min(start+batchSize, len(mems))
			if err := reembedBatch(ctx, st, emb, ns, mems[start:end], indexText, &rep, onProgress); err != nil {
				return rep, err
			}
		}
	}
	return rep, nil
}

// reembedBatch embeds one batch of a namespace's listing and writes each vector
// onto the current row. The row is read again just before the write: an Upsert
// of a deleted id would re-insert it, and writing the listed copy back would
// undo any change made since the listing. A row deleted or moved meanwhile is
// skipped. A row whose content changed is embedded again from its current
// content, and read again after that embed, until the content it embedded is
// the content stored.
func reembedBatch(
	ctx context.Context, st store.Store, emb embed.Embedder, ns string, batch []*memory.Memory,
	indexText func(string) string, rep *ReembedReport, onProgress func(done, total int),
) error {
	ectx := embed.WithBackground(ctx)
	text := func(content string) string {
		if indexText != nil {
			return indexText(content)
		}
		return content
	}
	texts := make([]string, len(batch))
	for i, m := range batch {
		texts[i] = text(m.Content)
	}
	vecs, err := emb.Embed(ectx, texts)
	if err != nil {
		return fmt.Errorf("reembed: embed %q: %w", ns, err)
	}
	for i, m := range batch {
		cur, err := recheck(ctx, st, ns, m.ID)
		if err != nil {
			return fmt.Errorf("reembed: get %q/%s: %w", ns, m.ID, err)
		}
		vec, embedded := vecs[i], m.Content
		for cur != nil && cur.Content != embedded {
			again, err := emb.Embed(ectx, []string{text(cur.Content)})
			if err != nil {
				return fmt.Errorf("reembed: embed %q: %w", ns, err)
			}
			vec, embedded = again[0], cur.Content
			// The row may have been deleted or edited again during that
			// call: decide on its state after it, so a delete is not undone.
			if cur, err = recheck(ctx, st, ns, m.ID); err != nil {
				return fmt.Errorf("reembed: get %q/%s: %w", ns, m.ID, err)
			}
		}
		if cur == nil {
			continue
		}
		cur.Embedding = vec
		// The explicit empty slice is Memory.Chunks' clear-them signal,
		// and this is the one caller that needs it: nil would preserve
		// the rows (the content is unchanged), but the model just
		// changed, so the old chunk vectors live in a space
		// incomparable to the new document vector — keeping them would
		// leave a chunk index silently mixing two models. Dropping
		// them costs nothing lasting: BackfillChunks finds any long
		// memory without chunks by query and rebuilds them under the
		// new model, while the document vector written here keeps
		// recall working throughout.
		cur.Chunks = []memory.Chunk{}
		if err := st.Upsert(ctx, cur); err != nil {
			return fmt.Errorf("reembed: upsert %q/%s: %w", ns, m.ID, err)
		}
		rep.Reembedded++
		if onProgress != nil {
			onProgress(rep.Reembedded, rep.Total)
		}
	}
	return nil
}
