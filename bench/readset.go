package bench

import (
	"context"
	"fmt"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

// The read-set arms spread a question's candidates over the three namespaces a
// default recall reads: the request namespace, its path ancestor, and the
// caller's home. Published suites keep every candidate in one namespace, so
// they never exercise the cross-namespace merge.
const (
	legPrimary = iota
	legAncestor
	legHome
	readSetLegs
)

var legCategory = [readSetLegs]string{"gold-primary", "gold-ancestor", "gold-home"}

// legNamespace names leg's namespace under base: base is the ancestor,
// base/agent the request namespace, base-home the home. The flat control
// collapses every leg onto the request namespace.
func legNamespace(base string, leg int, flat bool) string {
	switch {
	case flat || leg == legPrimary:
		return base + "/agent"
	case leg == legAncestor:
		return base
	default:
		return base + "-home"
	}
}

// readSetHome maps a request namespace built by legNamespace to its home.
func readSetHome(primary string) string {
	return primary[:len(primary)-len("/agent")] + "-home"
}

// ReadSetDataset rewrites ds so each group's items rotate over the primary,
// ancestor, and home namespaces, and every question asks the primary. Each
// question's category becomes the leg holding its gold (gold-split when the
// gold set spans legs), so results break recall down by where the answer
// lives. With flat set, the same items all land in the primary namespace: the
// single-namespace control for the same corpus.
//
// The ancestor and home legs only contribute durable tiers, so the arm needs
// upsert ingest (which stores semantic memories).
func ReadSetDataset(ds *Dataset, flat bool) *Dataset {
	out := &Dataset{Name: ds.Name}
	next := map[string]int{}
	leg := make(map[string]int, len(ds.Items))
	for _, it := range ds.Items {
		base := nsOf(it.Group)
		leg[it.ID] = next[base] % readSetLegs
		next[base]++
		it.Group = legNamespace(base, leg[it.ID], flat)
		out.Items = append(out.Items, it)
	}
	for _, q := range ds.Questions {
		if len(q.Gold) == 0 {
			continue
		}
		q.Category = legCategory[leg[q.Gold[0]]]
		for _, id := range q.Gold[1:] {
			if leg[id] != leg[q.Gold[0]] {
				q.Category = "gold-split"
			}
		}
		q.Group = legNamespace(nsOf(q.Group), legPrimary, flat)
		out.Questions = append(out.Questions, q)
	}
	return out
}

// SmallPoolDataset rewrites ds so every question gets private namespaces of
// 2-5 candidates each: the gold plus distractors drawn from the question's own
// group. Production recall often runs over a handful of memories per
// namespace, where per-list score normalisation has nothing to normalise
// against; the published suites only measure pools of dozens to hundreds.
//
// legs is 1 (one namespace per question; category pool-N) or 3 (a primary,
// ancestor, and home namespace per question, gold in one and distractors in
// the others; category is the gold's leg). With flat set, the same candidates
// all land in the question's primary namespace. Questions without gold are
// dropped.
func SmallPoolDataset(ds *Dataset, legs int, flat bool) *Dataset {
	byGroup := map[string][]Item{}
	for _, it := range ds.Items {
		byGroup[it.Group] = append(byGroup[it.Group], it)
	}
	out := &Dataset{Name: ds.Name}
	for qi, q := range ds.Questions {
		if len(q.Gold) == 0 {
			continue
		}
		var gold, distractors []Item
		isGold := map[string]bool{}
		for _, id := range q.Gold {
			isGold[id] = true
		}
		for _, id := range q.GoldAll {
			isGold[id] = true
		}
		for _, it := range byGroup[q.Group] {
			if isGold[it.ID] {
				gold = append(gold, it)
			} else {
				distractors = append(distractors, it)
			}
		}
		// Rotate the distractor window per question so pools differ.
		if n := len(distractors); n > 0 {
			off := (qi * 7) % n
			distractors = append(distractors[off:n:n], distractors[:off]...)
		}

		base := fmt.Sprintf("pool-%05d", qi)
		goldLeg := qi % legs
		rename := func(id string) string { return base + "/" + id }
		for leg := range legs {
			size := 2 + (qi+leg)%4
			var pool []Item
			if leg == goldLeg {
				pool = gold
			}
			for len(pool) < size && len(distractors) > 0 {
				pool = append(pool, distractors[0])
				distractors = distractors[1:]
			}
			for _, it := range pool {
				it.ID = rename(it.ID)
				it.Group = legNamespace(base, leg, flat || legs == 1)
				out.Items = append(out.Items, it)
			}
			if leg == goldLeg {
				q.Category = fmt.Sprintf("pool-%d", len(pool))
			}
		}
		if legs > 1 {
			q.Category = legCategory[goldLeg]
		}
		q.Gold = renameAll(q.Gold, rename)
		q.GoldAll = renameAll(q.GoldAll, rename)
		q.Group = legNamespace(base, legPrimary, true)
		out.Questions = append(out.Questions, q)
	}
	return out
}

func renameAll(ids []string, rename func(string) string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = rename(id)
	}
	return out
}

// ReadSetSystem is the hybrid production path recalling through the default
// read set of a dataset built by ReadSetDataset or SmallPoolDataset: the
// request namespace, its ancestor, and the home namespace.
func ReadSetSystem(st store.Store, e embed.Embedder, o SystemOpts) System {
	return &readSetSystem{newMeminiBackend(st, e, o)}
}

type readSetSystem struct{ b *meminiBackend }

func (s *readSetSystem) Name() string                                { return "memini-hybrid-readset" }
func (s *readSetSystem) Ingest(ctx context.Context, it []Item) error { return s.b.ingest(ctx, it) }
func (s *readSetSystem) Recall(ctx context.Context, group, q string, k int) ([]RecallHit, error) {
	res, err := s.b.svc.Recall(ctx, service.RecallInput{
		Namespace: group, Home: readSetHome(group), Query: q, Limit: k,
	})
	if err != nil {
		return nil, err
	}
	return s.b.hits(res), nil
}

// FlatControlSystem is the plain hybrid path, for the flat variant of a
// read-set dataset: the same candidates in one namespace, so the gap to
// ReadSetSystem is what the cross-namespace merge costs.
func FlatControlSystem(st store.Store, e embed.Embedder, o SystemOpts) System {
	return &flatControlSystem{hybridSystem{newMeminiBackend(st, e, o)}}
}

type flatControlSystem struct{ hybridSystem }

func (s *flatControlSystem) Name() string { return "memini-hybrid-flat" }
