package bench_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/eleboucher/memini/bench"
)

var gateBaselines = []struct {
	suite, data string
	mode        bench.IngestMode
}{
	{"codingagent", "data/codingagent_v1.json", bench.IngestUpsert},
	{"codingagent", "data/codingagent_v1.json", bench.IngestWrite},
	{"longcontent", "", bench.IngestUpsert},
	{"longcontent", "", bench.IngestWrite},
}

// requireGate skips the heavy offline tests unless MEMINI_BENCH_GATE is set. Together they
// exceed the 15 second budget under the race detector, so CI and `mise run bench-gate` run
// them in their own step instead of in every `go test ./...`.
func requireGate(t *testing.T) {
	t.Helper()
	if os.Getenv("MEMINI_BENCH_GATE") == "" {
		t.Skip("set MEMINI_BENCH_GATE=1 or run: mise run bench-gate")
	}
}

// TestBenchGate is the retrieval regression gate: any drop in recall fails, MRR may
// drop 0.005, tokens injected may rise 10%, harm counts may not rise. It runs offline
// on the bag-of-words embedder, so it sees ranking, fusion, budget and staleness
// regressions and cannot see embedding-quality effects.
func TestBenchGate(t *testing.T) {
	requireGate(t)
	for _, b := range gateBaselines {
		name := bench.BaselineName(b.suite, "fake", "bag-of-words", 256, b.mode)
		t.Run(name, func(t *testing.T) {
			base, err := bench.ReadReport(filepath.Join("baselines", name))
			if err != nil {
				t.Fatalf("%v (regenerate with: mise run bench-baseline)", err)
			}
			ds, meta, err := bench.LoadHarnessSuite(b.suite, b.data)
			if err != nil {
				t.Fatal(err)
			}
			cur, err := bench.RunHarness(context.Background(), gateStore(t), bench.OfflineEmbedder(256), ds, meta,
				bench.HarnessOpts{Suite: b.suite, Mode: b.mode, Embedder: "fake", EmbedFamily: "bag-of-words"})
			if err != nil {
				t.Fatal(err)
			}
			d := bench.Compare(base, cur, bench.GateTolerance)
			if d.Failed() {
				t.Fatalf("retrieval gate failed against baselines/%s:\n%s\nIf the change is intended, run `mise run bench-baseline` and commit the diff.", name, d)
			}
			if len(d.Changes) > 0 {
				t.Logf("within tolerance, baseline is stale:\n%s", d)
			}
		})
	}
}

func TestBaselinesArePublic(t *testing.T) {
	files, _ := filepath.Glob("baselines/*.json")
	if len(files) < len(gateBaselines) {
		t.Fatalf("%d baseline files, want at least %d", len(files), len(gateBaselines))
	}
	for _, f := range files {
		r, err := bench.ReadReport(f)
		if err != nil {
			t.Fatal(err)
		}
		c := r.Config
		if c.EmbedBaseURL != "" || c.EmbedModel != "" || c.GitCommit != "" || c.Embedder == "" || c.EmbedFamily == "" || c.DatasetHash == "" {
			t.Errorf("%s: config %+v", f, c)
		}
		for _, res := range r.Results { // timing is never committed, so regeneration is a zero diff
			if res.P50Millis != 0 || res.P95Millis != 0 || res.IngestMs != 0 {
				t.Errorf("%s: %s k=%d carries timing; write baselines with -update-baseline", f, res.System, res.K)
			}
		}
		if want := bench.BaselineName(c.Suite, c.Embedder, c.EmbedFamily, c.EmbedDims, bench.IngestMode(c.IngestMode)); filepath.Base(f) != want {
			t.Errorf("%s should be named %s", f, want)
		}
		cfg, _ := json.Marshal(c)
		for _, s := range []string{"://", "localhost", ".svc", ".local", ".lan"} {
			if bytes.Contains(cfg, []byte(s)) {
				t.Errorf("%s: config contains %q", f, s)
			}
		}
	}
}
