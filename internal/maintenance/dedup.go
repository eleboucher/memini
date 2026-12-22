package maintenance

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// Dedup knobs. Defaults are picked so a periodic pass is safe (low false-
// positive risk) but not toothless on a corpus full of restatements.
const (
	defaultDedupSimilarity       = 0.85
	defaultDedupMinClusterSize   = 2
	defaultDedupNeighboursAnchor = 20
	// dedupVectorBatch bounds how many stored vectors one store read returns.
	dedupVectorBatch = 500
)

// DedupOptions configures one dedup pass.
type DedupOptions struct {
	// Similarity is the minimum cosine-like score (the store's vector
	// distance-to-score mapping) for two memories to join a cluster.
	// 0 falls back to defaultDedupSimilarity. Negative disables dedup and
	// the call returns an empty report.
	Similarity float64
	// MinClusterSize is the smallest cluster acted on. A pair of near-
	// duplicates below this is left alone. 0 falls back to
	// defaultDedupMinClusterSize.
	MinClusterSize int
	// Tiers restricts the pass to these tiers; nil/empty means all tiers.
	Tiers []memory.Tier
	// Namespaces restricts the pass to these namespaces; nil/empty means every
	// namespace. Clusters never span namespaces, so scoping the pass to one
	// (the post-import case) is both cheaper and avoids touching other namespaces.
	Namespaces []string
	// NeighboursPerAnchor bounds the per-anchor vector-search fan-out. Larger
	// values tighten clusters at higher vector-search cost. 0 falls back to
	// defaultDedupNeighboursAnchor.
	NeighboursPerAnchor int
	// DryRun reports what would be done without tombstoning anything.
	DryRun bool
	// Now is the instant retention scoring and expiry filtering are evaluated
	// at. Zero means time.Now().UTC().
	Now time.Time
	// Log receives progress messages; nil falls back to slog.Default().
	Log *slog.Logger
	// Merger, when set, merges each cluster's content into a single
	// comprehensive memory before tombstoning the duplicates. When nil, the
	// representative keeps its original content (existing behavior).
	Merger llm.Merger
	// MaxMergeClusterSize bounds the cluster size sent to the LLM (larger
	// clusters would exceed token limits). Clusters larger than this are
	// merged in chunks or skipped. 0 defaults to 10.
	MaxMergeClusterSize int

	// watermark, set only by the periodic job, lets a pass search only from rows
	// it has not compared before. Nil searches from every row.
	watermark *dedupWatermark
}

// ClusterAction describes one near-duplicate cluster found by a pass and the
// representative selection the pass would commit.
type ClusterAction struct {
	RepresentativeID string   `json:"representative_id"`
	TombstonedIDs    []string `json:"tombstoned_ids"`
	Size             int      `json:"size"`
}

// DedupReport summarizes one dedup pass.
type DedupReport struct {
	Namespaces    int             `json:"namespaces"`
	MemoriesSeen  int             `json:"memories_seen"`
	ClustersFound int             `json:"clusters_found"`
	Tombstoned    int             `json:"tombstoned"`
	DryRun        bool            `json:"dry_run"`
	Actions       []ClusterAction `json:"actions,omitempty"`
}

// Dedup clusters live memories per namespace by embedding similarity and
// tombstones the lower-scored members of each cluster, pointing them at the
// cluster's representative. The representative is the member with the highest
// RetentionScore (importance × access × recency), tie-broken by updated-at and
// then created-at so re-imports don't shadow the original.
//
// Tombstoning is reversible: SetSuperseded excludes the duplicates from
// default search results but keeps them in storage. To free space, follow up
// with a store-level GC (not implemented here). The action is symmetric with
// consolidation's supersede, so the read path needs no changes.
//
// Dedup is O(n · vector_search(n)) per namespace, where the periodic job counts
// only new and changed memories in the first n. Anchor vectors are read back
// from the store; only memories with no stored vector are embedded. For very
// large corpora, NeighboursPerAnchor bounds the union-find fan-out; the
// cluster of a memory can only ever be as wide as that fan-out allows.
//
// st is required; emb is required unless Similarity <= 0 (in which case the
// pass is a no-op). opts.Similarity <= 0 short-circuits to an empty report.
func Dedup(ctx context.Context, st store.Store, emb embed.Embedder, opts DedupOptions) (DedupReport, error) {
	var rep DedupReport
	if opts.Similarity < 0 {
		return rep, nil
	}
	opts = opts.withDefaults()
	if opts.Now.IsZero() {
		opts.Now = time.Now().UTC()
	}
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}

	namespaces := opts.Namespaces
	if len(namespaces) == 0 {
		var err error
		if namespaces, err = st.ListNamespaces(ctx); err != nil {
			return rep, err
		}
	}
	rep.DryRun = opts.DryRun

	// A single requested namespace (the one-shot API path) propagates its
	// error so the caller sees a 5xx. A store-wide pass over many namespaces is
	// best-effort instead: dedupNamespace calls the external embedder for
	// memories with no stored vector, so a namespace whose content trips it
	// would otherwise abort every later namespace on every tick, so it is
	// logged and skipped.
	scoped := len(namespaces) == 1
	for _, ns := range namespaces {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		nsRep, err := dedupNamespace(ctx, st, emb, ns, opts)
		if err != nil {
			if scoped || ctx.Err() != nil {
				return rep, err
			}
			log.WarnContext(ctx, "dedup namespace failed; skipping", "namespace", ns, "error", err)
			opts.watermark.keep(ns)
			continue
		}
		if nsRep.memoriesSeen == 0 {
			continue // too few memories to cluster; not a processed namespace
		}
		rep.Namespaces++
		rep.MemoriesSeen += nsRep.memoriesSeen
		rep.ClustersFound += nsRep.clustersFound
		rep.Tombstoned += nsRep.tombstoned
		rep.Actions = append(rep.Actions, nsRep.actions...)
	}
	if rep.Tombstoned > 0 {
		log.InfoContext(ctx, "dedup pass complete",
			"namespaces", rep.Namespaces,
			"memories_seen", rep.MemoriesSeen,
			"clusters", rep.ClustersFound,
			"tombstoned", rep.Tombstoned,
			"dry_run", rep.DryRun)
	}
	return rep, nil
}

// withDefaults fills the clustering knobs a caller left at zero.
func (o DedupOptions) withDefaults() DedupOptions {
	if o.Similarity == 0 {
		o.Similarity = defaultDedupSimilarity
	}
	if o.MinClusterSize < 2 {
		o.MinClusterSize = defaultDedupMinClusterSize
	}
	if o.NeighboursPerAnchor <= 0 {
		o.NeighboursPerAnchor = defaultDedupNeighboursAnchor
	}
	return o
}

// nsDedup is one namespace's contribution to a dedup pass. memoriesSeen is 0
// when the namespace held too few live memories to cluster.
type nsDedup struct {
	memoriesSeen  int
	clustersFound int
	tombstoned    int
	actions       []ClusterAction
}

// dedupNamespace clusters one namespace and tombstones the non-representative
// members of each cluster. It performs the embed + per-anchor vector-search
// fan-out, so it is the unit a store-wide pass isolates failures to.
func dedupNamespace(ctx context.Context, st store.Store, emb embed.Embedder, ns string, opts DedupOptions) (nsDedup, error) {
	var res nsDedup
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}
	f := store.Filter{Tiers: opts.Tiers, Now: opts.Now}
	mems, err := st.List(ctx, ns, f, 0)
	if err != nil {
		return res, err
	}
	// Drop expired entries the filter might have leaked (defensive: List
	// already excludes them by default, but we don't want to cluster them).
	live := mems[:0]
	for _, m := range mems {
		if !m.Expired(opts.Now) {
			live = append(live, m)
		}
	}
	mems = live
	if len(mems) < opts.MinClusterSize {
		return res, nil
	}
	res.memoriesSeen = len(mems)

	anchors := opts.watermark.pending(ns, mems)
	if len(anchors) == 0 {
		opts.watermark.settle(ns, mems)
		return res, nil
	}
	// unsettled holds the rows the watermark must not record: one without a
	// stored vector cannot be found as a neighbour, and a skipped anchor was not
	// compared with anything.
	vecs, unsettled, err := anchorVectors(ctx, st, emb, ns, anchors)
	if err != nil {
		return res, err
	}

	u, err := linkNeighbours(ctx, log, st, emb, ns, f, mems, anchors, vecs, unsettled, opts)
	if err != nil {
		return res, err
	}

	components := map[string][]*memory.Memory{}
	for _, m := range mems {
		root := u.find(m.ID)
		components[root] = append(components[root], m)
	}

	var settled []*memory.Memory
	for _, comp := range components {
		if _, skip := unsettled[comp[0].ID]; len(comp) == 1 && !skip {
			settled = append(settled, comp[0])
		}
		if len(comp) < opts.MinClusterSize {
			continue
		}
		comp, err = rereadLive(ctx, st, ns, comp, opts.Now)
		if err != nil {
			return res, err
		}
		if len(comp) < opts.MinClusterSize {
			continue
		}
		// Highest-retention memory is the cluster representative.
		sort.SliceStable(comp, func(i, j int) bool {
			return betterRepresentative(comp[i], comp[j], opts.Now)
		})
		keep := comp[0]
		rest := comp[1:]

		// LLM merge: if a merger is available, merge the cluster's content
		// into a single comprehensive memory and update the representative.
		// A representative closed during the merge call ends the cluster.
		if !mergeCluster(ctx, log, st, emb, ns, keep, comp, opts) {
			continue
		}
		res.actions = append(res.actions, ClusterAction{
			RepresentativeID: keep.ID,
			TombstonedIDs:    idsOf(rest),
			Size:             len(comp),
		})
		res.clustersFound++

		if opts.DryRun {
			res.tombstoned += len(rest)
			continue
		}
		for _, m := range rest {
			if err := st.SetSuperseded(ctx, ns, m.ID, keep.ID); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					continue // raced with a concurrent write/delete
				}
				return res, err
			}
			res.tombstoned++
		}
	}
	opts.watermark.settle(ns, settled)
	return res, nil
}

// linkNeighbours searches from every anchor and joins the memories of mems that
// are near-duplicates. An anchor it could not search from is added to unsettled.
func linkNeighbours(
	ctx context.Context, log *slog.Logger, st store.Store, emb embed.Embedder, ns string, f store.Filter,
	mems, anchors []*memory.Memory, vecs [][]float32, unsettled map[string]struct{}, opts DedupOptions,
) (*unionFind, error) {
	// Union-find over the similarity graph: two memories with cosine score >=
	// opts.Similarity share a root. Processing order doesn't matter — the
	// closure is computed transitively, then components are resolved once.
	u := newUnionFind(idsOf(mems))
	for i, anchor := range anchors {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if i >= len(vecs) || len(vecs[i]) == 0 || len(vecs[i]) != emb.Dims() {
			log.WarnContext(ctx, "dedup: skipping anchor with invalid embedding", "namespace", ns, "id", anchor.ID)
			unsettled[anchor.ID] = struct{}{}
			continue
		}
		cands, err := st.VectorSearch(ctx, ns, vecs[i], f, opts.NeighboursPerAnchor)
		if err != nil {
			return nil, err
		}
		for _, c := range cands {
			if c.Memory.ID == anchor.ID {
				continue
			}
			if c.Score < opts.Similarity {
				break // best-first; further results are lower-scored
			}
			if _, ok := u.parent[c.Memory.ID]; !ok {
				// Result not in our current namespace snapshot (e.g. another
				// tier dropped by the filter). Skip rather than corrupt the
				// DSU with an unknown id.
				continue
			}
			if anchor.EffectiveAuthorship().Rank() != c.Memory.EffectiveAuthorship().Rank() {
				// A merge keeps one row's text and tombstones the rest, so a
				// cluster never spans two authorship ranks: a captured or
				// imported row neither replaces nor is folded into a more
				// trusted one.
				continue
			}
			u.union(anchor.ID, c.Memory.ID)
		}
	}
	return u, nil
}

// anchorVectors returns one vector per memory, index-aligned with mems. It
// reads the vectors the store already holds (written by the same embedder from
// the same content) and embeds only the memories that have none, so a pass over
// an unchanged store makes no embedder calls. The set holds the ids it embedded.
func anchorVectors(
	ctx context.Context, st store.Store, emb embed.Embedder, ns string, mems []*memory.Memory,
) ([][]float32, map[string]struct{}, error) {
	vecs := make([][]float32, len(mems))
	ids := idsOf(mems)
	var missing []int
	for start := 0; start < len(mems); start += dedupVectorBatch {
		end := min(start+dedupVectorBatch, len(mems))
		stored, err := st.GetEmbeddings(ctx, ns, ids[start:end])
		if err != nil {
			return nil, nil, err
		}
		for i := start; i < end; i++ {
			if v, ok := stored[ids[i]]; ok {
				vecs[i] = v
			} else {
				missing = append(missing, i)
			}
		}
	}
	embeddedIDs := make(map[string]struct{}, len(missing))
	if len(missing) == 0 {
		return vecs, embeddedIDs, nil
	}
	texts := make([]string, len(missing))
	for j, i := range missing {
		texts[j] = mems[i].Content
	}
	embedded, err := emb.Embed(embed.WithBackground(ctx), texts)
	if err != nil {
		return nil, nil, err
	}
	for j, i := range missing {
		embeddedIDs[ids[i]] = struct{}{}
		if j < len(embedded) {
			vecs[i] = embedded[j]
		}
	}
	return vecs, embeddedIDs, nil
}

// rereadLive re-reads each cluster member and keeps the ones still live: a row
// deleted, superseded, invalidated or past its valid_to since the pass listed
// the namespace is dropped, so a closed row neither absorbs live members as
// the representative nor has merged text written onto it. The fresh copies
// also keep a merge from writing back a stale snapshot.
func rereadLive(ctx context.Context, st store.Store, ns string, comp []*memory.Memory, now time.Time) ([]*memory.Memory, error) {
	live := make([]*memory.Memory, 0, len(comp))
	for _, m := range comp {
		cur, err := st.Get(ctx, ns, m.ID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if cur.SupersededBy != nil || cur.Expired(now) || closedOrInvalid(cur, now) {
			continue
		}
		live = append(live, cur)
	}
	return live, nil
}

// closedOrInvalid reports whether m carries an invalid verdict or a validity
// window that has ended by now. The verdict is checked on its own because a
// verdict given after the pass took now stamps a valid_to later than it.
func closedOrInvalid(m *memory.Memory, now time.Time) bool {
	return m.Validation == memory.ValidationInvalid || (m.ValidTo != nil && !m.ValidTo.After(now))
}

// mergeCluster merges a cluster's content into the representative via LLM when
// a merger is configured. A dry run skips it: the merge result is never
// reported, so calling the LLM would only spend tokens. Best-effort: LLM or
// embed errors fall through to the existing behavior (representative keeps its
// original content). It returns false when the representative was deleted,
// superseded, invalidated or closed while the merge ran: the caller then leaves
// the whole cluster alone, so a forgotten row is not written back and live rows
// are not folded into a closed one.
func mergeCluster(
	ctx context.Context, log *slog.Logger, st store.Store, emb embed.Embedder,
	ns string, keep *memory.Memory, comp []*memory.Memory, opts DedupOptions,
) bool {
	if opts.Merger == nil || len(comp) < 2 || opts.DryRun {
		return true
	}
	maxCluster := opts.MaxMergeClusterSize
	if maxCluster <= 0 {
		maxCluster = 10
	}
	mergeContents := make([]string, 0, len(comp))
	for _, m := range comp {
		if len(mergeContents) >= maxCluster {
			break
		}
		mergeContents = append(mergeContents, m.Content)
	}
	merged, err := opts.Merger.MergeMemories(ctx, mergeContents)
	if err != nil {
		log.WarnContext(ctx, "dedup: LLM merge failed, keeping representative as-is",
			"namespace", ns, "cluster_size", len(comp), "err", err)
		return liveKeep(ctx, log, st, ns, keep.ID, opts.Now) != nil
	}
	if merged == "" || merged == keep.Content {
		return liveKeep(ctx, log, st, ns, keep.ID, opts.Now) != nil
	}
	vec, err := embed.EmbedOne(embed.WithBackground(ctx), emb, merged)
	if err != nil {
		log.WarnContext(ctx, "dedup: re-embed merged content failed", "err", err)
		return liveKeep(ctx, log, st, ns, keep.ID, opts.Now) != nil
	}
	// Write the merge onto the fresh row, so a change made during the call
	// (tags, metadata) is kept rather than overwritten by the pass's copy.
	cur := liveKeep(ctx, log, st, ns, keep.ID, opts.Now)
	if cur == nil {
		return false
	}
	keep = cur
	keep.Content = merged
	keep.Embedding = vec
	keep.UpdatedAt = opts.Now
	wctx := store.WithRevisionCause(ctx, store.RevisionCause{
		Cause: store.RevisionDedupMerge, ActorKind: "system", At: opts.Now,
	})
	if err := st.Upsert(wctx, keep); err != nil {
		log.WarnContext(ctx, "dedup: update representative with merged content failed", "err", err)
	}
	return true
}

// liveKeep re-reads a cluster representative after the merge call and returns
// it when it is still present, not superseded and not invalidated or closed,
// else nil. A read error counts as not live: the cluster is left for a later
// pass.
func liveKeep(ctx context.Context, log *slog.Logger, st store.Store, ns, id string, now time.Time) *memory.Memory {
	cur, err := st.Get(ctx, ns, id)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			log.WarnContext(ctx, "dedup: re-read representative after merge failed", "namespace", ns, "id", id, "err", err)
		}
		return nil
	}
	if cur.SupersededBy != nil || cur.Expired(now) || closedOrInvalid(cur, now) {
		log.InfoContext(ctx, "dedup: representative closed during the merge; leaving the cluster", "namespace", ns, "id", id)
		return nil
	}
	return cur
}

// betterRepresentative reports whether a is a better cluster representative
// than b: higher RetentionScore first, then more-recent UpdatedAt, then
// more-recent CreatedAt. The stable sort keeps the relative order of ties so
// the result is deterministic.
func betterRepresentative(a, b *memory.Memory, now time.Time) bool {
	ra, rb := a.RetentionScore(now), b.RetentionScore(now)
	if ra != rb {
		return ra > rb
	}
	if !a.UpdatedAt.Equal(b.UpdatedAt) {
		return a.UpdatedAt.After(b.UpdatedAt)
	}
	return a.CreatedAt.After(b.CreatedAt)
}

func idsOf(mems []*memory.Memory) []string {
	out := make([]string, len(mems))
	for i, m := range mems {
		out[i] = m.ID
	}
	return out
}

// unionFind is a path-compressing disjoint-set over memory IDs.
type unionFind struct {
	parent map[string]string
}

func newUnionFind(ids []string) *unionFind {
	p := make(map[string]string, len(ids))
	for _, id := range ids {
		p[id] = id
	}
	return &unionFind{parent: p}
}

func (u *unionFind) find(x string) string {
	if u.parent[x] != x {
		u.parent[x] = u.find(u.parent[x])
	}
	return u.parent[x]
}

func (u *unionFind) union(x, y string) {
	rx, ry := u.find(x), u.find(y)
	if rx != ry {
		u.parent[rx] = ry
	}
}

// DedupJob is a periodic vector-cluster dedup pass. With interval <= 0, Run
// is a no-op (the function returns immediately).
type DedupJob struct {
	store    store.Store
	embedder embed.Embedder
	metrics  store.Metrics
	log      *slog.Logger
	interval time.Duration
	opts     DedupOptions
}

// NewDedupJob builds a DedupJob that calls Dedup(opts) every interval.
// interval <= 0 disables the job.
func NewDedupJob(st store.Store, emb embed.Embedder, m store.Metrics, log *slog.Logger,
	interval time.Duration, opts DedupOptions) *DedupJob {
	return &DedupJob{
		store:    st,
		embedder: emb,
		metrics:  m,
		log:      log,
		interval: interval,
		opts:     opts,
	}
}

// dedupStartDelay is how long after start the periodic job waits before its
// first pass, so the store-wide scan does not compete with boot (migrations,
// backfill, the first requests). An interval shorter than this caps it.
const dedupStartDelay = 10 * time.Minute

// Run loops on a ticker until ctx is cancelled. It runs the first pass after
// dedupStartDelay (or one interval, when that is shorter) and then again on
// every tick. It is a no-op if the job was built with interval <= 0.
func (d *DedupJob) Run(ctx context.Context) {
	if d.interval <= 0 || d.opts.Similarity < 0 {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(min(dedupStartDelay, d.interval)):
	}
	d.pass(ctx)
	t := time.NewTicker(d.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.pass(ctx)
		}
	}
}

func (d *DedupJob) pass(ctx context.Context) {
	opts := d.opts
	opts.Log = d.log
	opts.Now = time.Now().UTC()
	// The signature is taken with defaults filled in, so a release that changes
	// a default does not inherit marks made under the old one.
	opts.watermark = loadDedupWatermark(ctx, d.store, dedupSignature(ctx, d.store, d.embedder, opts.withDefaults()))
	rep, err := Dedup(ctx, d.store, d.embedder, opts)
	if err != nil {
		d.log.WarnContext(ctx, "dedup pass failed", "error", err)
		return
	}
	if opts.watermark != nil {
		opts.watermark.save(ctx, d.store, d.log)
	}
	if rep.Tombstoned > 0 {
		d.metrics.DedupTombstoned(rep.Tombstoned)
	}
	// Heal any supersession chain this pass created (a former representative
	// re-superseded into a newer one leaves its dependents pointing at a
	// tombstone), so no cluster is left without a recallable head.
	if rrep, err := RepairSupersession(ctx, d.store, d.opts.Namespaces, false, d.log); err != nil {
		d.log.WarnContext(ctx, "supersession repair failed", "error", err)
	} else if rrep.Restored > 0 {
		d.log.InfoContext(ctx, "repaired stranded memories", "restored", rrep.Restored, "namespaces", rrep.Namespaces)
	}
}
