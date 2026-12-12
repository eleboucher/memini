package service_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

// Four ranking scenarios that share one cause: scores are min-max normalised
// per result list and then compared against absolute thresholds. Each has a
// test pinning today's behaviour and a skipped test asserting the behaviour
// the anchored ranking mode (IMPROVEMENT_PLAN 2.1) is meant to give; each
// skipped test fails today when its skip is removed.

func skipKnownRankingIssue(t *testing.T) {
	t.Helper()
	t.Skip("known issue, fixed by anchored ranking mode (IMPROVEMENT_PLAN 2.1)")
}

const rankingQuery = "zebra crossing rules"

// Cosine similarities to rankingQuery, and the raw vector score sqlite-vec
// reports for them (1/(1+L2 distance) on unit vectors).
const (
	cosStrong   = 0.95 // raw score ~0.76
	cosRelevant = 0.80 // raw score ~0.61
	cosMarginal = 0.35 // raw score ~0.467, just above the 0.46 semantic floor
)

// cosineEmbedder gives each known text a unit vector at a chosen cosine to the
// query, so a test controls raw vector scores exactly. No memory content shares
// a word with the query, so the keyword leg stays empty.
type cosineEmbedder struct{ cos map[string]float64 }

func (e cosineEmbedder) Dims() int { return dims }

func (e cosineEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, text := range texts {
		v := make([]float32, dims)
		if text == rankingQuery {
			v[0] = 1
		} else {
			c, axis := e.cos[text], 1
			for other := range e.cos {
				if other < text {
					axis++
				}
			}
			v[0] = float32(c)
			v[axis] = float32(math.Sqrt(1 - c*c))
		}
		out[i] = v
	}
	return out, nil
}

// rankingService is a service tuned like the production server: score fusion
// at 0.5, fused-score floor 0.1, raw semantic floor 0.46.
func rankingService(t *testing.T, st store.Store, cos map[string]float64) *service.Service {
	t.Helper()
	return service.New(st, cosineEmbedder{cos: cos}, service.WithSyncReinforce(),
		service.WithClock(func() time.Time { return time.Unix(1_700_000_000, 0).UTC() }),
		service.WithScoreFusion(0.5), service.WithRecallMinScore(0.1), service.WithRecallMinSemanticScore(0.46))
}

func rememberSemantic(t *testing.T, svc *service.Service, namespace, content string) {
	t.Helper()
	if _, err := svc.Remember(context.Background(), service.RememberInput{
		Namespace: namespace, Content: content, Tier: memory.TierSemantic,
	}); err != nil {
		t.Fatalf("remember %q: %v", content, err)
	}
}

func scoreOf(t *testing.T, res []store.Scored, content string) (float64, bool) {
	t.Helper()
	for _, r := range res {
		if r.Memory.Content == content {
			return r.Score, true
		}
	}
	return 0, false
}

// Scenario (a): the primary namespace holds a strong match, an ancestor holds
// one marginal memory. Alone in its list, the ancestor's hit normalises to the
// top score.
const (
	primaryBest      = "pedestrians have priority at marked walkways"
	primarySecond    = "drivers must stop when the beacon flashes"
	ancestorMarginal = "the office kitchen is cleaned on fridays"
)

func recallAcrossNamespaces(t *testing.T) []store.Scored {
	t.Helper()
	svc := rankingService(t, openTestStore(t), map[string]float64{
		primaryBest: cosStrong, primarySecond: cosRelevant, ancestorMarginal: cosMarginal,
	})
	rememberSemantic(t, svc, "acme/api", primaryBest)
	rememberSemantic(t, svc, "acme/api", primarySecond)
	rememberSemantic(t, svc, "acme", ancestorMarginal)
	res, err := svc.Recall(context.Background(), service.RecallInput{Namespace: "acme/api", Query: rankingQuery, Limit: 5})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	return res
}

func TestRankingTodayMarginalAncestorHitTiesPrimaryBest(t *testing.T) {
	res := recallAcrossNamespaces(t)
	best, okBest := scoreOf(t, res, primaryBest)
	marginal, okMarginal := scoreOf(t, res, ancestorMarginal)
	if !okBest || !okMarginal {
		t.Fatalf("want both the primary's best and the ancestor's marginal hit served, got %d results", len(res))
	}
	if math.Abs(best-marginal) > 1e-9 {
		t.Fatalf("primary best scored %v, marginal ancestor hit %v; today they tie", best, marginal)
	}
}

func TestRankingMarginalAncestorHitScoresBelowPrimaryBest(t *testing.T) {
	skipKnownRankingIssue(t)
	res := recallAcrossNamespaces(t)
	best, okBest := scoreOf(t, res, primaryBest)
	if !okBest {
		t.Fatal("the primary's best match was not served")
	}
	if marginal, ok := scoreOf(t, res, ancestorMarginal); ok && marginal >= best {
		t.Fatalf("marginal ancestor hit scored %v, not below the primary's best match %v", marginal, best)
	}
}

// Scenario (b): a small pool with two relevant vector-only memories. The lower
// one is the list minimum, so it normalises to 0 and the 0.1 fused-score floor
// drops it.
func recallTwoRelevant(t *testing.T) []store.Scored {
	t.Helper()
	svc := rankingService(t, openTestStore(t), map[string]float64{
		primaryBest: cosStrong, primarySecond: cosRelevant,
	})
	rememberSemantic(t, svc, "acme/api", primaryBest)
	rememberSemantic(t, svc, "acme/api", primarySecond)
	res, err := svc.Recall(context.Background(), service.RecallInput{Namespace: "acme/api", Query: rankingQuery, Limit: 5})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	return res
}

func TestRankingTodaySecondRelevantMemoryIsDropped(t *testing.T) {
	res := recallTwoRelevant(t)
	if len(res) != 1 || res[0].Memory.Content != primaryBest {
		t.Fatalf("got %d results; today only the best of two relevant memories survives", len(res))
	}
}

func TestRankingSecondRelevantMemoryIsServed(t *testing.T) {
	skipKnownRankingIssue(t)
	res := recallTwoRelevant(t)
	if _, ok := scoreOf(t, res, primarySecond); !ok {
		t.Fatalf("the second relevant memory (raw vector score ~0.61) was dropped; got %d results", len(res))
	}
}

// Scenario (c): the only hit is marginal. As the top of its list its relevance
// normalises to 1, so its composite cannot fall below the relevance weight
// (0.8) and a min_rank_score of 0.5 never rejects it.
func recallMarginalOnly(t *testing.T) []store.Scored {
	t.Helper()
	svc := rankingService(t, openTestStore(t), map[string]float64{ancestorMarginal: cosMarginal})
	rememberSemantic(t, svc, "acme/api", ancestorMarginal)
	res, err := svc.Recall(context.Background(), service.RecallInput{
		Namespace: "acme/api", Query: rankingQuery, Limit: 5, MinRankScore: 0.5,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	return res
}

func TestRankingTodayTopHitAlwaysPassesRankFloor(t *testing.T) {
	res := recallMarginalOnly(t)
	if len(res) != 1 || res[0].Score < 0.8 {
		t.Fatalf("got %d results; today a marginal top hit scores at least 0.8 and passes min_rank_score 0.5", len(res))
	}
}

func TestRankingMarginalTopHitFailsRankFloor(t *testing.T) {
	skipKnownRankingIssue(t)
	if res := recallMarginalOnly(t); len(res) != 0 {
		t.Fatalf("a marginal hit (raw vector score ~0.467) passed min_rank_score 0.5 with score %v", res[0].Score)
	}
}

// Scenario (d): keyword-only recall (the query embed failed). One incidental
// shared word is enough: the hit tops its list, normalises to 1, and no
// absolute gate applies.
func recallKeywordOnly(t *testing.T) ([]store.Scored, string) {
	t.Helper()
	st := openTestStore(t)
	rememberSemantic(t, rankingService(t, st, map[string]float64{ancestorMarginal: cosMarginal}), "acme/api", ancestorMarginal)
	svc := service.New(st, errEmbedder{dims: dims}, service.WithSyncReinforce(),
		service.WithScoreFusion(0.5), service.WithRecallMinScore(0.1), service.WithRecallMinSemanticScore(0.46),
		service.WithRecallEmbedTimeout(time.Second))
	var degraded string
	res, err := svc.Recall(context.Background(), service.RecallInput{
		Namespace: "acme/api", Query: "which office handles zebra crossing permits in town", Limit: 5,
		MinRankScore: 0.5, Degraded: &degraded,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	return res, degraded
}

func TestRankingTodayKeywordOnlyRecallHasNoAbsoluteGate(t *testing.T) {
	res, degraded := recallKeywordOnly(t)
	if degraded == "" {
		t.Fatal("test setup: the recall should be keyword-only")
	}
	if len(res) != 1 || res[0].Score < 0.8 {
		t.Fatalf("got %d results; today one shared word passes every floor in keyword-only mode", len(res))
	}
}

func TestRankingKeywordOnlyRecallRejectsIncidentalMatch(t *testing.T) {
	skipKnownRankingIssue(t)
	if res, _ := recallKeywordOnly(t); len(res) != 0 {
		t.Fatalf("keyword-only recall served a memory sharing one word with the query, score %v", res[0].Score)
	}
}

// Every hit the vector leg returned carries the store's own similarity score,
// whatever fusion and re-ranking did to Score; a keyword-only hit carries none.
func TestRecallReportsRawVectorScore(t *testing.T) {
	res := recallAcrossNamespaces(t)
	want := map[string]float64{primaryBest: 0.76, primarySecond: 0.61, ancestorMarginal: 0.467}
	for _, r := range res {
		if w, ok := want[r.Memory.Content]; ok && math.Abs(r.RawScore-w) > 0.01 {
			t.Errorf("%q: raw score %v, want ~%v", r.Memory.Content, r.RawScore, w)
		}
	}
	if len(res) == 0 {
		t.Fatal("no results")
	}

	kw, _ := recallKeywordOnly(t)
	if len(kw) != 1 || kw[0].RawScore != 0 {
		t.Fatalf("keyword-only hit should carry no raw score, got %+v", kw)
	}
}
