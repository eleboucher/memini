//go:build bench

package bench_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// gateSweepValues are the MEMINI_CONSOLIDATE_MIN_SCORE values priced: the
// shipped default, the floor region, and the range the docs suggest trying.
var gateSweepValues = []float64{0.3, 0.4, 0.5, 0.55, 0.6, 0.65, 0.7}

// countingConsolidator counts consolidator calls and the decisions that came
// back. With no inner consolidator it answers "new", so the call rate can be
// measured with an embedder alone; the decision columns then mean nothing.
type countingConsolidator struct {
	inner llm.Consolidator

	mu        sync.Mutex
	calls     int
	decisions map[llm.Action]int
	errs      int
}

func (c *countingConsolidator) Consolidate(ctx context.Context, in llm.Input) (llm.Decision, error) {
	dec, err := llm.Decision{Action: llm.ActionNew}, error(nil)
	if c.inner != nil {
		dec, err = c.inner.Consolidate(ctx, in)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if err != nil {
		c.errs++
	} else {
		c.decisions[dec.Action]++
	}
	return dec, err
}

// TestConsolidateGateSweep prices the consolidation gate on the contradiction
// corpus. For each embedder and gate value it seeds the 36 base facts, then
// writes each probe class through the service in sync consolidation mode and
// reports how many writes reached the LLM and what it decided.
//
// What a good gate looks like: restatements and updates still reach the LLM
// (they are the merges and supersedes consolidation exists for) while distinct
// same-topic facts mostly do not. The LLM-call rate needs only an embedder;
// the decision columns need MEMINI_LLM_BASE_URL (and MEMINI_LLM_MODEL).
func TestConsolidateGateSweep(t *testing.T) {
	ctx := context.Background()
	embedders := sweepEmbedders(t, ctx)
	if len(embedders) == 0 {
		t.Skip("no sweep embedder reachable")
	}
	var inner llm.Consolidator
	if llmURL := os.Getenv("MEMINI_LLM_BASE_URL"); llmURL != "" {
		client, err := llm.NewOpenAI(llm.Config{
			BaseURL: llmURL, Model: os.Getenv("MEMINI_LLM_MODEL"), HTTPClient: httpClientWithHeaders(),
		})
		if err != nil {
			t.Fatalf("llm config: %v", err)
		}
		inner = client
		t.Logf("decisions from %s (%s)", llmURL, os.Getenv("MEMINI_LLM_MODEL"))
	} else {
		t.Logf("no MEMINI_LLM_BASE_URL: call rate only, every decision is a stubbed \"new\"")
	}
	for _, emb := range embedders {
		t.Run(emb.name, func(t *testing.T) { gateSweep(t, emb.e, emb.dims, inner, gateSweepValues) })
	}
}

// TestConsolidateGateSweepSmoke runs the sweep's code path on the offline fake
// embedder. Its numbers are not a measurement.
func TestConsolidateGateSweepSmoke(t *testing.T) {
	const dims = 64
	gateSweep(t, embedtest.New(dims), dims, nil, []float64{0.3, 0.6})
}

func gateSweep(t *testing.T, e embed.Embedder, dims int, inner llm.Consolidator, gates []float64) {
	t.Helper()
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0).UTC()
	classes := []struct {
		name string
		text func(contradictionQuad) string
	}{
		{"restatement", func(q contradictionQuad) string { return q.restatement }},
		{"update", func(q contradictionQuad) string { return q.update }},
		{"distinct", func(q contradictionQuad) string { return q.distinct }},
	}
	bases := make([]string, len(contradictionQuads))
	for i, q := range contradictionQuads {
		bases[i] = q.base
	}
	baseVecs, err := e.Embed(ctx, bases)
	if err != nil {
		t.Fatalf("embed bases: %v", err)
	}
	t.Logf("%-5s | %-11s | %-9s | %s", "gate", "class", "LLM calls", "new / update / supersede / error")
	for _, gate := range gates {
		for _, class := range classes {
			st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "gate.db"), dims)
			if err != nil {
				t.Fatalf("open store: %v", err)
			}
			for i, base := range bases {
				if err := st.Upsert(ctx, &memory.Memory{
					ID: "base-" + strconv.Itoa(i), Namespace: "gate", Tier: memory.TierSemantic, Content: base,
					CreatedAt: now, UpdatedAt: now, LastAccessedAt: now, Embedding: baseVecs[i],
				}); err != nil {
					t.Fatalf("seed base %d: %v", i, err)
				}
			}
			cc := &countingConsolidator{inner: inner, decisions: map[llm.Action]int{}}
			svc := service.New(st, e,
				service.WithConsolidator(cc),
				service.WithConsolidateMode(service.ConsolidateSync),
				service.WithConsolidateMinScore(gate),
				service.WithSyncReinforce())
			for _, q := range contradictionQuads {
				if _, err := svc.Remember(ctx, service.RememberInput{
					Namespace: "gate", Content: class.text(q), Tier: memory.TierSemantic,
				}); err != nil {
					t.Fatalf("remember %s: %v", class.name, err)
				}
			}
			svc.WaitBackground()
			_ = st.Close()
			t.Logf("%-5.2f | %-11s | %-9s | %d / %d / %d / %d",
				gate, class.name, fmt.Sprintf("%d/%d", cc.calls, len(contradictionQuads)),
				cc.decisions[llm.ActionNew], cc.decisions[llm.ActionUpdate],
				cc.decisions[llm.ActionSupersede], cc.errs)
		}
	}
}
