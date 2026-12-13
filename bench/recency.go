package bench

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// rerankFallbackTime grounds items whose source carried no timestamp, so the
// recency factor stays well-defined.
var rerankFallbackTime = time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)

// catAll is the synthetic category accumulating every question's score.
const catAll = "all"

// rerankAcc accumulates recall@1, recall@K, reciprocal rank, and count.
type rerankAcc struct{ r1, rk, rr, n float64 }

// RerankResult is one ranking strategy's score over a question set.
type RerankResult struct {
	System    string
	Category  string
	Questions int
	RecallAt1 float64
	RecallAtK float64
	MRR       float64
}

// ingestTimed upserts items using their source timestamp as created/last-accessed,
// embedding in windows. Single-writer upserts (sqlite).
func ingestTimed(ctx context.Context, st store.Store, e embed.Embedder, items []Item) error {
	for start := 0; start < len(items); start += ingestWindow {
		end := min(start+ingestWindow, len(items))
		window := items[start:end]
		dp := docPrefix()
		texts := make([]string, len(window))
		for i, it := range window {
			texts[i] = dp + it.Content
		}
		vecs, err := e.Embed(ctx, texts)
		if err != nil {
			return err
		}
		for i, it := range window {
			ts := it.Time
			if ts.IsZero() {
				ts = rerankFallbackTime
			}
			if err := st.Upsert(ctx, &memory.Memory{
				ID: it.ID, Namespace: nsOf(it.Group), Tier: memory.TierSemantic,
				Content: it.Content, CreatedAt: ts, UpdatedAt: ts, LastAccessedAt: ts,
				Embedding: vecs[i],
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func score(a *rerankAcc, ranked []store.Scored, gold []string, k int) {
	a.n++
	for i, r := range ranked {
		if slices.Contains(gold, r.Memory.ID) {
			if i == 0 {
				a.r1++
			}
			if i < k {
				a.rk++
			}
			a.rr += 1.0 / float64(i+1)
			return
		}
	}
}

func finalize(system, cat string, a *rerankAcc) RerankResult {
	if a.n == 0 {
		return RerankResult{System: system, Category: cat}
	}
	return RerankResult{
		System: system, Category: cat, Questions: int(a.n),
		RecallAt1: a.r1 / a.n, RecallAtK: a.rk / a.n, MRR: a.rr / a.n,
	}
}

func sortedKeys(m map[string]*rerankAcc) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// RerankMarkdown renders the RRF-vs-composite comparison, grouped by category.
func RerankMarkdown(results []RerankResult, k int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Recency-aware re-rank vs pure RRF (recall@1 / recall@%d / MRR)\n\n", k)
	b.WriteString("| Category | System | Q | R@1 | R@K | MRR |\n")
	b.WriteString("|---|---|--:|--:|--:|--:|\n")
	for _, r := range results {
		fmt.Fprintf(&b, "| %s | %s | %d | %.1f%% | %.1f%% | %.1f%% |\n",
			r.Category, r.System, r.Questions, r.RecallAt1*100, r.RecallAtK*100, r.MRR*100)
	}
	return b.String()
}
