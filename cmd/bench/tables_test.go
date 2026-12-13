//go:build bench

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eleboucher/memini/bench"
)

const tablesReadme = `# title

intro

<!-- bench:full-results:start -->

| Strategy | hand written |
| -------- | ------------ |
| vector   | 1 / 2 / 3    |

<!-- bench:full-results:end -->

outro
`

// writeResult stores a result file the way writeReport does. The scores are
// arbitrary test values, not measurements.
func writeResult(t *testing.T, dir, name, model string, base float64) {
	t.Helper()
	rs := make([]bench.Result, 0, 6)
	for i, sys := range []string{"memini-hybrid", "memini-vector", "memini-keyword"} {
		for _, k := range []int{5, 10} {
			// MRR is cut at K, so the K=5 value is lower; the table reads K=10.
			mrr := base / 2
			if k == 5 {
				mrr -= 0.1
			}
			rs = append(rs, bench.Result{
				System: sys, Dataset: name, K: k, Questions: 4,
				RecallAtK: base + float64(i)/10 + float64(k)/1000, MRR: mrr,
				P50Millis: float64(i) + 0.25,
			})
		}
	}
	if err := writeReport(dir, name, runConfig{Suite: name, Dataset: name, EmbedModel: model, EmbedDims: 384, GitCommit: "abc1234"}, rs); err != nil {
		t.Fatal(err)
	}
}

func setupReadme(t *testing.T) (readme, results string) {
	t.Helper()
	dir := t.TempDir()
	readme = filepath.Join(dir, "README.md")
	if err := os.WriteFile(readme, []byte(tablesReadme), 0o644); err != nil {
		t.Fatal(err)
	}
	return readme, filepath.Join(dir, "results")
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRenderTablesLeavesReadmeUntouchedWithoutResults(t *testing.T) {
	readme, results := setupReadme(t)
	if err := renderTables(readme, results); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, readme); got != tablesReadme {
		t.Fatalf("README changed with no result JSON present:\n%s", got)
	}

	// A fake-embedder run is not a measurement and must not reach the table.
	writeResult(t, results, suiteLongMemEval, "embedtest", 0.5)
	if err := renderTables(readme, results); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, readme); got != tablesReadme {
		t.Fatalf("README changed from a fake-embedder result:\n%s", got)
	}
}

func TestRenderTablesFromResults(t *testing.T) {
	readme, results := setupReadme(t)
	writeResult(t, results, suiteLongMemEval, "minilm", 0.5)
	writeResult(t, results, "locomo-sessions", "minilm", 0.25)

	if err := renderTables(readme, results); err != nil {
		t.Fatal(err)
	}
	got := readFile(t, readme)

	if !strings.HasPrefix(got, "# title\n\nintro\n\n<!-- bench:full-results:start -->\n") ||
		!strings.HasSuffix(got, "<!-- bench:full-results:end -->\n\noutro\n") {
		t.Fatalf("text outside the markers changed:\n%s", got)
	}
	if strings.Contains(got, "hand written") {
		t.Fatalf("hand-written table survived:\n%s", got)
	}
	for _, want := range []string{
		// hybrid: recall 0.505 @5, 0.510 @10, MRR@10 0.25; locomo turn-level has no file.
		"| **hybrid** (default, production path) | 50.5 / 51.0 / 25.0",
		"| pending ",
		// keyword on locomo-sessions: 0.25+0.2+0.005, 0.25+0.2+0.010, MRR@10 0.125.
		"45.5 / 46.0 / 12.5",
		"`minilm` (384-d)",
		"abc1234",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered table lacks %q:\n%s", want, got)
		}
	}

	if err := renderTables(readme, results); err != nil {
		t.Fatal(err)
	}
	if again := readFile(t, readme); again != got {
		t.Fatalf("second render is not byte-identical:\n%s\n---\n%s", got, again)
	}
}

func TestRenderTablesNeedsMarkers(t *testing.T) {
	readme, results := setupReadme(t)
	if err := os.WriteFile(readme, []byte("# no markers\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeResult(t, results, suiteLongMemEval, "minilm", 0.5)
	if err := renderTables(readme, results); err == nil {
		t.Fatal("want an error when the README has no table markers")
	}
}

func TestResultFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	writeResult(t, dir, "locomo", "minilm", 0.5)
	var r resultFile
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(dir, "locomo.json"))), &r); err != nil {
		t.Fatal(err)
	}
	if r.Config.EmbedModel != "minilm" || len(r.Results) != 6 {
		t.Fatalf("round trip lost data: %+v", r.Config)
	}
}
