package bench

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// Result is one system's score on a dataset at a given K.
type Result struct {
	System    string  `json:"system"`
	Dataset   string  `json:"dataset"`
	K         int     `json:"k"`
	Questions int     `json:"questions"`
	RecallAtK float64 `json:"recall_at_k"`
	// RecallAllAtK is the strict companion to RecallAtK (any-hit): the fraction
	// of questions whose whole gold set (GoldAll when set, else Gold) is inside
	// the top K. Equal to RecallAtK on single-gold datasets.
	RecallAllAtK float64 `json:"recall_all_at_k"`
	MRR          float64 `json:"mrr"`
	P50Millis    float64 `json:"p50_ms"`
	P95Millis    float64 `json:"p95_ms"`
	IngestMs     float64 `json:"ingest_ms"`
	// TokensInjectedMean is the mean estimated token count of the top-K
	// retrieved contents per question — what recall would inject into a
	// consumer's context. TokenEfficiency divides it by the corpus's total
	// estimated tokens: the cost axis of answering from memory vs full context.
	TokensInjectedMean float64            `json:"tokens_injected_mean"`
	TokenEfficiency    float64            `json:"token_efficiency"`
	PerCategory        map[string]float64 `json:"per_category,omitempty"`
	// PerCategoryMRR is MRR at this K per question category (denominator: the
	// category's question count). SynthesisCoverage is, over synthesis
	// questions with a non-empty GoldAll (SynthesisQuestions of them), the mean
	// fraction of GoldAll present in the top K.
	PerCategoryMRR     map[string]float64 `json:"per_category_mrr,omitempty"`
	SynthesisCoverage  float64            `json:"synthesis_coverage,omitempty"`
	SynthesisQuestions int                `json:"synthesis_questions,omitempty"`
}

// Run is RunRanks without the per-question ranks.
func Run(ctx context.Context, sys System, ds *Dataset, ks []int) ([]Result, error) {
	rs, _, err := RunRanks(ctx, sys, ds, ks)
	return rs, err
}

// tally accumulates per-K sums over one retrieval pass.
type tally struct {
	hit, hitAll, injTok, rrSum, covSum map[int]float64
	catHit, catRR                      map[int]map[string]float64
	catTotal                           map[string]float64
	synthQuestions                     int
}

func newTally(ks []int) *tally {
	t := &tally{
		hit: map[int]float64{}, hitAll: map[int]float64{}, injTok: map[int]float64{}, rrSum: map[int]float64{}, covSum: map[int]float64{},
		catHit: map[int]map[string]float64{}, catRR: map[int]map[string]float64{},
		catTotal: map[string]float64{},
	}
	for _, k := range ks {
		t.catHit[k] = map[string]float64{}
		t.catRR[k] = map[string]float64{}
	}
	return t
}

// add scores one question's retrieval at every K.
func (t *tally) add(q Question, got []RecallHit, rank int, ks []int) {
	t.catTotal[q.Category]++
	synth := q.Category == "synthesis" && len(q.GoldAll) > 0
	if synth {
		t.synthQuestions++
	}
	for _, k := range ks {
		top := got[:min(k, len(got))]
		if rank >= 0 && rank < k {
			t.hit[k]++
			t.catHit[k][q.Category]++
			rr := 1.0 / float64(rank+1)
			t.rrSum[k] += rr
			t.catRR[k][q.Category] += rr
		}
		if allGoldIn(top, q) {
			t.hitAll[k]++
		}
		if synth {
			t.covSum[k] += goldCoverage(top, q.GoldAll)
		}
		for _, h := range top {
			t.injTok[k] += float64(estimateTokens(h.Content))
		}
	}
}

// goldCoverage is the fraction of gold ids present in hits.
func goldCoverage(hits []RecallHit, gold []string) float64 {
	var c int
	for _, g := range gold {
		for _, h := range hits {
			if slices.Contains(h.IDs, g) {
				c++
				break
			}
		}
	}
	return float64(c) / float64(len(gold))
}

// RunRanks ingests the dataset into a system once, then scores recall_any@K,
// recall_all@K, MRR (a reciprocal rank counts at K only when the first gold hit is within
// the top K), per-category recall and MRR, and synthesis coverage for every K
// in ks from a single retrieval pass (retrieving max(ks) per question).
// Returns one Result per K and, per question, the 0-based rank of the first
// gold hit within max(ks) (-1 when absent).
func RunRanks(ctx context.Context, sys System, ds *Dataset, ks []int) ([]Result, []int, error) {
	start := time.Now()
	if err := sys.Ingest(ctx, ds.Items); err != nil {
		return nil, nil, fmt.Errorf("bench: ingest %s: %w", sys.Name(), err)
	}
	ingestMs := float64(time.Since(start).Microseconds()) / 1000

	maxK := slices.Max(ks)
	tl := newTally(ks)
	ranks := make([]int, 0, len(ds.Questions))
	latencies := make([]float64, 0, len(ds.Questions))
	var corpusTokens float64
	for _, it := range ds.Items {
		corpusTokens += float64(estimateTokens(it.Content))
	}

	for _, q := range ds.Questions {
		t0 := time.Now()
		got, err := sys.Recall(ctx, q.Group, q.Query, maxK)
		if err != nil {
			return nil, nil, fmt.Errorf("bench: recall %s: %w", sys.Name(), err)
		}
		latencies = append(latencies, float64(time.Since(t0).Microseconds())/1000)
		rank := firstGoldRankHits(got, q.Gold)
		ranks = append(ranks, rank)
		tl.add(q, got, rank, ks)
	}

	n := float64(len(ds.Questions))
	p50, p95 := percentile(latencies, 50), percentile(latencies, 95)
	results := make([]Result, 0, len(ks))
	for _, k := range ks {
		perCat := map[string]float64{}
		perCatMRR := map[string]float64{}
		for cat, tot := range tl.catTotal {
			if cat != "" && tot > 0 {
				perCat[cat] = tl.catHit[k][cat] / tot
				perCatMRR[cat] = tl.catRR[k][cat] / tot
			}
		}
		if len(perCat) == 0 {
			perCat, perCatMRR = nil, nil
		}
		injMean := tl.injTok[k] / n
		var tokEff float64
		if corpusTokens > 0 {
			tokEff = injMean / corpusTokens
		}
		var cov float64
		if tl.synthQuestions > 0 {
			cov = tl.covSum[k] / float64(tl.synthQuestions)
		}
		results = append(results, Result{
			System: sys.Name(), Dataset: ds.Name, K: k, Questions: len(ds.Questions),
			RecallAtK: tl.hit[k] / n, RecallAllAtK: tl.hitAll[k] / n, MRR: tl.rrSum[k] / n,
			P50Millis: p50, P95Millis: p95, IngestMs: ingestMs,
			TokensInjectedMean: injMean, TokenEfficiency: tokEff, PerCategory: perCat,
			PerCategoryMRR: perCatMRR, SynthesisCoverage: cov, SynthesisQuestions: tl.synthQuestions,
		})
	}
	return results, ranks, nil
}

// firstGoldRank returns the 0-based rank of the first retrieved id that is in
// gold, or -1 if none are.
func firstGoldRank(got, gold []string) int {
	for i, id := range got {
		if slices.Contains(gold, id) {
			return i
		}
	}
	return -1
}

// firstGoldRankHits is firstGoldRank over RecallHits: a hit matches when any
// of its item IDs is gold (write-mode dedup can land several items on one
// stored memory).
func firstGoldRankHits(hits []RecallHit, gold []string) int {
	for i, h := range hits {
		for _, id := range h.IDs {
			if slices.Contains(gold, id) {
				return i
			}
		}
	}
	return -1
}

// allGoldIn reports whether every gold id of q (GoldAll when set, else Gold) is
// carried by some hit. A question with no gold is never a hit, as in any-hit.
func allGoldIn(hits []RecallHit, q Question) bool {
	gold := q.GoldAll
	if len(gold) == 0 {
		gold = q.Gold
	}
	if len(gold) == 0 {
		return false
	}
	for _, id := range gold {
		if !slices.ContainsFunc(hits, func(h RecallHit) bool { return slices.Contains(h.IDs, id) }) {
			return false
		}
	}
	return true
}

// estimateTokens approximates the token count of s (~4 bytes/token, the usual
// English-text heuristic); exact tokenizer choice washes out of the
// injected/corpus ratio.
func estimateTokens(s string) int { return (len(s) + 3) / 4 }

func percentile(xs []float64, p int) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := slices.Clone(xs)
	sort.Float64s(s)
	idx := (p * (len(s) - 1)) / 100
	return s[idx]
}

// Markdown renders results that share a K as a comparison table, best first.
func Markdown(results []Result) string {
	sorted := slices.Clone(results)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].RecallAtK > sorted[j].RecallAtK })

	var b strings.Builder
	if len(sorted) > 0 {
		fmt.Fprintf(&b, "## %s — %d questions, recall_any@%d\n\n", sorted[0].Dataset, sorted[0].Questions, sorted[0].K)
	}
	b.WriteString("| System | Recall@K | Recall-all@K | MRR | inj tok | tok-eff | p50 (ms) | p95 (ms) | ingest (ms) |\n")
	b.WriteString("|--------|---------:|-------------:|----:|--------:|--------:|---------:|---------:|------------:|\n")
	for _, r := range sorted {
		fmt.Fprintf(&b, "| %s | %.1f%% | %.1f%% | %.1f%% | %.0f | %.3f%% | %.2f | %.2f | %.1f |\n",
			r.System, r.RecallAtK*100, r.RecallAllAtK*100, r.MRR*100, r.TokensInjectedMean, r.TokenEfficiency*100,
			r.P50Millis, r.P95Millis, r.IngestMs)
	}
	return b.String()
}
