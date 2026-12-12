package bench_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/eleboucher/memini/bench"
)

func TestRunHarnessReport(t *testing.T) {
	requireGate(t)
	ctx := context.Background()
	run := func(mode bench.IngestMode) *bench.Report {
		ds, meta, err := bench.LoadHarnessSuite("longcontent", "")
		if err != nil {
			t.Fatal(err)
		}
		r, err := bench.RunHarness(ctx, gateStore(t), bench.OfflineEmbedder(256), ds, meta,
			bench.HarnessOpts{Suite: "longcontent", Mode: mode, Embedder: "fake", EmbedFamily: "bag-of-words"})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, mode := range []bench.IngestMode{bench.IngestUpsert, bench.IngestWrite} {
		a, b := run(mode), run(mode)
		if d := bench.Compare(a, b, bench.GateTolerance); d.Failed() || len(d.Changes) != 0 {
			t.Fatalf("%s: two runs differ:\n%s", mode, d)
		}
		c := a.Config
		if a.Version != 1 || c.Suite != "longcontent" || c.Dataset != "longcontent_v1" || len(c.DatasetHash) != 64 ||
			c.IngestMode != string(mode) || !c.Dated || !reflect.DeepEqual(c.Ks, []int{1, 3, 5, 10}) ||
			c.Concurrency != 1 || c.FusionAlpha != 0.5 || c.EmbedDims != 256 {
			t.Fatalf("%s: config %+v", mode, c)
		}
		if len(a.Results) != 12 || a.Results[0].System != "memini-hybrid" || a.Results[0].K != 1 ||
			a.Plugin == nil || a.Plugin.Request != bench.DefaultPluginRequest() || a.Plugin.Questions != 16 ||
			len(a.Questions) != 16 || len(a.Questions[0].Ranks) != 3 || a.Questions[0].Plugin == nil || len(a.Stored) == 0 {
			t.Fatalf("%s: report shape", mode)
		}
		// Measured in both modes.
		if a.Plugin.RecallAtLimit != 1 || a.Results[1].K != 3 || a.Results[1].RecallAtK != 1 {
			t.Fatalf("%s: plugin recall %v, hybrid recall@3 %v, want 1 and 1", mode, a.Plugin.RecallAtLimit, a.Results[1].RecallAtK)
		}
	}
	if _, _, err := bench.LoadHarnessSuite("sample", ""); err == nil {
		t.Fatal("sample is not a harness suite")
	}
}

func TestBaselineName(t *testing.T) {
	if got := bench.BaselineName("codingagent", "fake", "bag-of-words", 256, bench.IngestUpsert); got != "codingagent-fake-upsert.json" {
		t.Fatal(got)
	}
	if got := bench.BaselineName("codingagent", "openai-compatible", "Example Embed_v2", 1024, bench.IngestWrite); got != "codingagent-real-example-embed-v2-1024-write.json" {
		t.Fatal(got)
	}
}
