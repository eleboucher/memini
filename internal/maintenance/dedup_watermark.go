package maintenance

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"sort"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// dedupWatermark lets the periodic pass skip the clustering of a namespace it
// has already clustered in exactly its present state and found nothing in.
//
// The mark is a digest of the namespace's rows as the pass lists them, not a
// time or a counter kept by the write path. That is deliberate: Restore,
// Reassign, SetSuperseded and SetEmbeddingIfUnchanged leave updated_at alone,
// and a server on an older release sharing the database would not bump a
// counter it has never heard of. A digest of what is there needs no writer to
// cooperate. The price is that a skipped namespace is still listed once.
//
// A namespace is marked only when its pass found no cluster, every live row
// had a stored vector and no anchor was skipped. Such a pass wrote nothing, so
// a later pass over the same rows finds nothing either. A pass that tombstoned
// something changed the rows and is therefore followed by a full one, as today.
type dedupWatermark struct {
	// Sig identifies the options and embedding model the marks were made under;
	// marks made under another are discarded.
	Sig string `json:"sig"`
	// Clean maps a namespace to the digest it was found clean at.
	Clean map[string]string `json:"clean"`

	// next collects the marks still true after this pass: the ones it confirmed
	// and the ones it made. Namespaces the pass did not reach drop out.
	next map[string]string
}

// loadDedupWatermark reads the stored marks, keeping them only when they were
// made under sig. It returns nil, which disables skipping, when the store keeps
// no bookkeeping. An unreadable or foreign record starts empty.
func loadDedupWatermark(ctx context.Context, st store.Store, sig string) *dedupWatermark {
	ms, ok := st.(store.MetaStore)
	if !ok {
		return nil
	}
	w := &dedupWatermark{}
	if raw, err := ms.Meta(ctx, store.MetaDedupWatermark); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), w)
	}
	if w.Sig != sig || w.Clean == nil {
		w.Sig, w.Clean = sig, map[string]string{}
	}
	w.next = map[string]string{}
	return w
}

// check digests ns as the pass listed it and reports whether the pass may skip
// it: it was found clean at that digest. The mark is kept. A nil watermark
// never skips.
func (w *dedupWatermark) check(
	ctx context.Context, st store.Store, ns string, mems []*memory.Memory,
) (digest string, skip bool, err error) {
	if w == nil {
		return "", false, nil
	}
	if digest, err = namespaceDigest(ctx, st, ns, mems); err != nil {
		return "", false, err
	}
	if w.Clean[ns] != digest {
		return digest, false, nil
	}
	w.next[ns] = digest
	return digest, true, nil
}

// settle marks ns clean at digest when its pass was conclusive, found no
// cluster and was not a dry run. No-op on a nil watermark.
func (w *dedupWatermark) settle(ns, digest string, conclusive bool, clusters int, dryRun bool) {
	if w == nil || !conclusive || clusters != 0 || dryRun {
		return
	}
	w.next[ns] = digest
}

// save stores the marks that survived the pass, when they differ from what was
// loaded. Best-effort: a failed write only costs the next pass its skips.
func (w *dedupWatermark) save(ctx context.Context, st store.Store, log *slog.Logger) {
	ms, ok := st.(store.MetaStore)
	if !ok || maps.Equal(w.Clean, w.next) {
		return
	}
	raw, err := json.Marshal(dedupWatermark{Sig: w.Sig, Clean: w.next})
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
	return fmt.Sprintf("v1 sim=%g min=%d k=%d tiers=%q dims=%d model=%q",
		opts.Similarity, opts.MinClusterSize, opts.NeighboursPerAnchor, tiers, emb.Dims(), model)
}

// namespaceDigest hashes what a pass over ns would work from: every live row's
// id, tier, content, updated-at and repair state, and the number of rows in the
// namespace including tombstoned and expired ones (those cannot join a cluster
// but do occupy the vector search window). mems is the pass's own listing.
func namespaceDigest(ctx context.Context, st store.Store, ns string, mems []*memory.Memory) (string, error) {
	total, err := st.Count(ctx, ns, store.Filter{IncludeSuperseded: true, IncludeExpired: true})
	if err != nil {
		return "", err
	}
	sorted := append([]*memory.Memory(nil), mems...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })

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
	num(int64(total))
	for _, m := range sorted {
		str(m.ID)
		str(string(m.Tier))
		str(m.Content)
		num(m.UpdatedAt.UnixMilli())
		str(m.EmbedState)
	}
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}
