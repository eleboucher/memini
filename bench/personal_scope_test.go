//go:build bench

package bench_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/eleboucher/memini/internal/llm"
)

// personalScopeSet is bench/data/personal_scope_v1.json.
type personalScopeSet struct {
	Name  string `json:"name"`
	Turns []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
		Text  string `json:"text"`
	} `json:"turns"`
}

func loadPersonalScope(t *testing.T) personalScopeSet {
	t.Helper()
	b, err := os.ReadFile("data/personal_scope_v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var set personalScopeSet
	if err := json.Unmarshal(b, &set); err != nil {
		t.Fatal(err)
	}
	return set
}

// TestPersonalScopeSetShape keeps the labeled set well formed; it needs no LLM.
func TestPersonalScopeSetShape(t *testing.T) {
	set := loadPersonalScope(t)
	seen := map[string]bool{}
	n := map[string]int{}
	for _, tr := range set.Turns {
		if seen[tr.ID] {
			t.Errorf("duplicate id %s", tr.ID)
		}
		seen[tr.ID] = true
		if tr.Label != "personal" && tr.Label != "project" {
			t.Errorf("%s: label %q", tr.ID, tr.Label)
		}
		if !strings.HasPrefix(tr.Text, "user: ") {
			t.Errorf("%s: not a captured turn", tr.ID)
		}
		n[tr.Label]++
	}
	if n["personal"] == 0 || n["project"] == 0 {
		t.Fatalf("labels: %v", n)
	}
}

// TestPersonalScopeSweep measures what MEMINI_DISTILL_PERSONAL_TO_HOME would
// copy: each turn is distilled alone with the scope instruction, and a turn
// counts as copied when the model returns a preference marked personal. A
// copied project turn is a fact that would reach every project of the user.
//
//	MEMINI_LLM_BASE_URL=http://127.0.0.1:11500/v1 MEMINI_LLM_MODEL=<model> \
//	  go test -tags bench ./bench/ -run 'TestPersonalScopeSweep$' -v -timeout 4h
func TestPersonalScopeSweep(t *testing.T) {
	base := os.Getenv("MEMINI_LLM_BASE_URL")
	if base == "" {
		t.Skip("set MEMINI_LLM_BASE_URL and MEMINI_LLM_MODEL")
	}
	// A local model on CPU can take minutes on the distill prompt.
	client, err := llm.NewOpenAI(llm.Config{
		BaseURL: base, Model: os.Getenv("MEMINI_LLM_MODEL"), HTTPClient: httpClientWithHeaders(),
		Timeout: 10 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	set := loadPersonalScope(t)
	ctx := context.Background()
	copied := map[string]int{}
	total := map[string]int{}
	failed := 0
	// Turns are independent, so distill them concurrently; the results are
	// read back in dataset order.
	type outcome struct {
		facts []llm.Fact
		err   error
	}
	outs := make([]outcome, len(set.Turns))
	var g errgroup.Group
	g.SetLimit(8)
	for i, tr := range set.Turns {
		g.Go(func() error {
			facts, err := client.Distill(ctx, llm.DistillInput{
				Episodes:      []llm.Episode{{Content: tr.Text, Date: "2026-12-13"}},
				Now:           "2026-12-13",
				PersonalScope: true,
			})
			outs[i] = outcome{facts, err}
			return nil
		})
	}
	_ = g.Wait()
	for i, tr := range set.Turns {
		total[tr.Label]++
		facts, err := outs[i].facts, outs[i].err
		if err != nil {
			failed++
			t.Logf("%s: distill failed: %v", tr.ID, err)
			continue
		}
		var hits []string
		for _, f := range facts {
			if strings.EqualFold(f.Scope, "personal") && strings.EqualFold(f.Category, "preference") {
				hits = append(hits, f.Content)
			}
		}
		if len(hits) > 0 {
			copied[tr.Label]++
		}
		if (len(hits) > 0) != (tr.Label == "personal") {
			t.Logf("%s (%s): copied=%v %q", tr.ID, tr.Label, len(hits) > 0, hits)
		}
	}
	t.Logf("model %s on %s: personal turns copied %d/%d, project turns copied %d/%d, distill failures %d",
		os.Getenv("MEMINI_LLM_MODEL"), set.Name, copied["personal"], total["personal"],
		copied["project"], total["project"], failed)
}
