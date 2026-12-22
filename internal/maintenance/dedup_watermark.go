package maintenance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// dedupWatermark lets the periodic pass search only from rows it has not
// already compared with the rest of their namespace. Each search costs a scan
// of the namespace, so searching from every row on every pass is quadratic.
//
// A row is recorded once a pass has searched from it and it ended up in no
// cluster, however small. No two recorded rows are therefore near-duplicates of
// each other, and any new pair has an unrecorded row the pass searches from.
// Members of a cluster are not recorded: the survivor is searched again.
//
// What is recorded is a hash of the row as the pass listed it, not a time or a
// counter kept by the write path. That is deliberate: Restore, Reassign and
// SetEmbeddingIfUnchanged leave updated_at alone, and a server on an older
// release sharing the database would not bump a counter it has never heard of.
// A hash of what is there needs no writer to cooperate.
type dedupWatermark struct {
	// Sig identifies the options and embedding model the record was made under;
	// one made under another is discarded.
	Sig string `json:"sig"`
	// Rows maps a namespace to its recorded rows' hashes, sorted and
	// concatenated: 8 bytes a row.
	Rows map[string][]byte `json:"rows"`

	// next collects the record this pass leaves. Namespaces that no longer hold
	// enough rows to cluster drop out.
	next map[string][]byte
}

// loadDedupWatermark reads the stored record, keeping it only when it was made
// under sig. It returns nil, which has every pass search from every row, when
// the store keeps no bookkeeping. An unreadable or foreign record starts empty.
func loadDedupWatermark(ctx context.Context, st store.Store, sig string) *dedupWatermark {
	ms, ok := st.(store.MetaStore)
	if !ok {
		return nil
	}
	w := &dedupWatermark{}
	if raw, err := ms.Meta(ctx, store.MetaDedupWatermark); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), w)
	}
	if w.Sig != sig {
		w.Sig, w.Rows = sig, nil
	}
	w.next = map[string][]byte{}
	return w
}

// pending returns the rows of mems the pass must search from: all of them on a
// nil watermark.
func (w *dedupWatermark) pending(ns string, mems []*memory.Memory) []*memory.Memory {
	if w == nil {
		return mems
	}
	recorded := w.Rows[ns]
	known := make(map[rowHash]struct{}, len(recorded)/len(rowHash{}))
	for h := range slices.Chunk(recorded, len(rowHash{})) {
		if len(h) == len(rowHash{}) {
			known[rowHash(h)] = struct{}{}
		}
	}
	var out []*memory.Memory
	for _, m := range mems {
		if _, ok := known[hashRow(m)]; !ok {
			out = append(out, m)
		}
	}
	return out
}

// keep carries the old record of ns over, for a pass that failed on it. No-op on
// a nil watermark.
func (w *dedupWatermark) keep(ns string) {
	if w != nil && w.Rows[ns] != nil {
		w.next[ns] = w.Rows[ns]
	}
}

// settle records rows as the ones of ns later passes need not search from.
// No-op on a nil watermark.
func (w *dedupWatermark) settle(ns string, rows []*memory.Memory) {
	if w == nil {
		return
	}
	hashes := make([]rowHash, len(rows))
	for i, m := range rows {
		hashes[i] = hashRow(m)
	}
	slices.SortFunc(hashes, func(a, b rowHash) int { return bytes.Compare(a[:], b[:]) })
	raw := make([]byte, 0, len(hashes)*len(rowHash{}))
	for _, h := range hashes {
		raw = append(raw, h[:]...)
	}
	w.next[ns] = raw
}

// save stores the record the pass leaves, when it differs from what was loaded.
// Best-effort: a failed write only has the next pass search from more rows.
func (w *dedupWatermark) save(ctx context.Context, st store.Store, log *slog.Logger) {
	ms, ok := st.(store.MetaStore)
	if !ok || maps.EqualFunc(w.Rows, w.next, bytes.Equal) {
		return
	}
	raw, err := json.Marshal(dedupWatermark{Sig: w.Sig, Rows: w.next})
	if err == nil {
		err = ms.SetMeta(ctx, store.MetaDedupWatermark, string(raw))
	}
	if err != nil {
		log.WarnContext(ctx, "dedup: storing the watermark failed", "error", err)
	}
}

// dedupSignature names everything outside a namespace's rows that decides what
// a pass finds: the clustering options and the embedding model and width.
func dedupSignature(ctx context.Context, st store.Store, emb embed.Embedder, opts DedupOptions) string {
	model := ""
	if es, ok := st.(store.EmbedModelStore); ok {
		model, _ = es.EmbedModel(ctx)
	}
	tiers := make([]string, len(opts.Tiers))
	for i, t := range opts.Tiers {
		tiers[i] = string(t)
	}
	sort.Strings(tiers)
	return fmt.Sprintf("v2 sim=%g min=%d k=%d tiers=%q dims=%d model=%q",
		opts.Similarity, opts.MinClusterSize, opts.NeighboursPerAnchor, tiers, emb.Dims(), model)
}

type rowHash [8]byte

// hashRow hashes everything about a row that decides which rows it clusters
// with: its id, tier, content, updated-at, repair state and authorship rank.
func hashRow(m *memory.Memory) rowHash {
	h := sha256.New()
	var n [8]byte
	num := func(v int64) {
		binary.BigEndian.PutUint64(n[:], uint64(v))
		h.Write(n[:])
	}
	str := func(s string) {
		num(int64(len(s)))
		h.Write([]byte(s))
	}
	str(m.ID)
	str(string(m.Tier))
	str(m.Content)
	num(m.UpdatedAt.UnixMilli())
	str(m.EmbedState)
	num(int64(m.EffectiveAuthorship().Rank()))
	return rowHash(h.Sum(nil)[:8])
}
