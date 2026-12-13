package bench_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/eleboucher/memini/bench"
)

func gateBaseReport() *bench.Report {
	return &bench.Report{
		Version: bench.ReportVersion,
		Config: bench.ReportConfig{Suite: "codingagent", Dataset: "t", DatasetHash: "h1", IngestMode: "upsert",
			Dated: true, Ks: []int{3}, Concurrency: 1, FusionAlpha: 0.5, Embedder: "fake", EmbedFamily: "bag-of-words",
			EmbedDims: 256, GitCommit: "aaaaaaa", EmbedBaseURL: "http://embedder.invalid/v1", EmbedModel: "local-name"},
		Results: []bench.Result{{System: "memini-hybrid", Dataset: "t", K: 3, Questions: 4, RecallAtK: 0.75, RecallAllAtK: 0.5, MRR: 0.5,
			P50Millis: 1, P95Millis: 2, IngestMs: 3}},
		Plugin: &bench.PluginResult{Request: bench.DefaultPluginRequest(), Questions: 4, RecallAtLimit: 0.75,
			TokensInjectedMean: 100, HitsReturned: 8, StaleQuestions: 2},
		Questions: []bench.QuestionOutcome{
			{Query: "q1", Answerable: true, Ranks: map[string]int{"memini-hybrid": 0}, Plugin: &bench.PluginOutcome{IDs: []string{"a"}, Tokens: 100, Hit: true}},
			{Query: "q2", Answerable: true, Ranks: map[string]int{"memini-hybrid": 2}, Plugin: &bench.PluginOutcome{IDs: []string{"b"}, Tokens: 100, Hit: true}},
			{Query: "q3", Answerable: true, Ranks: map[string]int{"memini-hybrid": 1}, Plugin: &bench.PluginOutcome{IDs: []string{"c"}, Tokens: 100, Hit: true}},
			{Query: "q4", Answerable: false, Ranks: map[string]int{"memini-hybrid": -1}, Plugin: &bench.PluginOutcome{IDs: []string{"d"}, Tokens: 100}},
		},
	}
}

func gateRoundTrip(t *testing.T, r *bench.Report) *bench.Report {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sub", "r.json")
	if err := bench.WriteReport(path, r); err != nil {
		t.Fatal(err)
	}
	got, err := bench.ReadReport(path)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCompare(t *testing.T) {
	find := func(d bench.Diff, metric string) *bench.Change {
		for i := range d.Changes {
			if d.Changes[i].Metric == metric {
				return &d.Changes[i]
			}
		}
		return nil
	}
	cases := []struct {
		name     string
		mutate   func(r *bench.Report)
		tol      bench.Tolerance
		failed   bool
		metric   string // "" = expect no Change at all
		regress  bool
		question []string
		mismatch []string
	}{
		{name: "latency, ingest time and commit are ignored", tol: bench.GateTolerance,
			mutate: func(r *bench.Report) {
				r.Results[0].P50Millis, r.Results[0].P95Millis, r.Results[0].IngestMs = 9, 9, 9
				r.Config.GitCommit, r.Config.Concurrency = "bbbbbbb", 8
			}},
		{name: "any recall drop fails and names the question", tol: bench.GateTolerance, failed: true,
			metric: "recall_at_k", regress: true, question: []string{"q2"},
			mutate: func(r *bench.Report) { r.Results[0].RecallAtK = 0.5; r.Questions[1].Ranks["memini-hybrid"] = -1 }},
		{name: "recall rise is reported, not failed", tol: bench.GateTolerance, metric: "recall_at_k",
			mutate: func(r *bench.Report) { r.Results[0].RecallAtK = 1 }},
		{name: "any recall-all drop fails", tol: bench.GateTolerance, failed: true, metric: "recall_all_at_k", regress: true,
			mutate: func(r *bench.Report) { r.Results[0].RecallAllAtK = 0.25 }},
		{name: "recall-all rise is reported, not failed", tol: bench.GateTolerance, metric: "recall_all_at_k",
			mutate: func(r *bench.Report) { r.Results[0].RecallAllAtK = 0.75 }},
		{name: "real-embedder recall-all may drop 0.02", tol: bench.RealTolerance, metric: "recall_all_at_k",
			mutate: func(r *bench.Report) { r.Results[0].RecallAllAtK = 0.49 }},
		{name: "mrr may drop 0.005", tol: bench.GateTolerance, metric: "mrr",
			mutate: func(r *bench.Report) { r.Results[0].MRR = 0.496 }},
		{name: "mrr drop of 0.006 fails", tol: bench.GateTolerance, failed: true, metric: "mrr", regress: true, question: []string{"q3"},
			mutate: func(r *bench.Report) { r.Results[0].MRR = 0.494; r.Questions[2].Ranks["memini-hybrid"] = 2 }},
		{name: "tokens may rise 10 percent", tol: bench.GateTolerance, metric: "plugin.tokens_injected_mean",
			mutate: func(r *bench.Report) { r.Plugin.TokensInjectedMean = 110 }},
		{name: "tokens above 10 percent fail", tol: bench.GateTolerance, failed: true, metric: "plugin.tokens_injected_mean",
			regress: true, question: []string{"q1"},
			mutate: func(r *bench.Report) { r.Plugin.TokensInjectedMean = 110.5; r.Questions[0].Plugin.Tokens = 142 }},
		{name: "harm may not rise", tol: bench.GateTolerance, failed: true, metric: "plugin.stale_questions", regress: true, question: []string{"q1"},
			mutate: func(r *bench.Report) { r.Plugin.StaleQuestions = 3; r.Questions[0].Plugin.Stale = true }},
		{name: "real-embedder tolerance allows two", tol: bench.RealTolerance, metric: "plugin.stale_questions",
			mutate: func(r *bench.Report) { r.Plugin.StaleQuestions = 4 }},
		{name: "abstention hits name the question", tol: bench.GateTolerance, failed: true, metric: "plugin.abstention_hits", regress: true, question: []string{"q4"},
			mutate: func(r *bench.Report) { r.Plugin.AbstentionHits = 1; r.Questions[3].Plugin.IDs = []string{"d", "e"} }},
		{name: "a different dataset is a mismatch", tol: bench.GateTolerance, failed: true, mismatch: []string{"dataset_hash"},
			mutate: func(r *bench.Report) { r.Config.DatasetHash = "h2" }},
		{name: "a different plugin request is a mismatch", tol: bench.GateTolerance, failed: true, mismatch: []string{"plugin.request"},
			mutate: func(r *bench.Report) { r.Plugin.Request.MinRankScore = 0 }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base, cur := gateRoundTrip(t, gateBaseReport()), gateBaseReport()
			c.mutate(cur)
			d := bench.Compare(base, gateRoundTrip(t, cur), c.tol)
			if d.Failed() != c.failed || !reflect.DeepEqual(d.ConfigMismatch, c.mismatch) {
				t.Fatalf("failed=%v mismatch=%v\n%s", d.Failed(), d.ConfigMismatch, d)
			}
			if c.metric == "" {
				if len(d.Changes) != 0 {
					t.Fatalf("unexpected changes:\n%s", d)
				}
				return
			}
			ch := find(d, c.metric)
			if ch == nil || ch.Regressed != c.regress || !reflect.DeepEqual(ch.Questions, c.question) {
				t.Fatalf("change %+v\n%s", ch, d)
			}
			if c.regress && !strings.Contains(d.String(), "REGRESSED") {
				t.Fatalf("no REGRESSED line:\n%s", d)
			}
		})
	}
}

func TestCompareNoChanges(t *testing.T) {
	d := bench.Compare(gateBaseReport(), gateBaseReport(), bench.GateTolerance)
	if d.Failed() || d.String() != "no changes" {
		t.Fatalf("identical reports: %s", d)
	}
}

func TestCompareMissingResult(t *testing.T) {
	cur := gateBaseReport()
	cur.Results[0].K = 5
	d := bench.Compare(gateBaseReport(), cur, bench.GateTolerance)
	if !d.Failed() || !reflect.DeepEqual(d.ConfigMismatch, []string{"results"}) {
		t.Fatalf("mismatch=%v", d.ConfigMismatch)
	}
}

func TestReportFile(t *testing.T) {
	r := gateBaseReport()
	r.Version = 2
	path := filepath.Join(t.TempDir(), "r.json")
	if err := bench.WriteReport(path, r); err != nil {
		t.Fatal(err)
	}
	if _, err := bench.ReadReport(path); err == nil || !strings.Contains(err.Error(), "version 2") {
		t.Fatalf("want a version error, got %v", err)
	}
	red := gateBaseReport().Redacted()
	if err := bench.WriteReport(path, red); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	for _, s := range []string{"embed_base_url", "embed_model", "embedder.invalid", "local-name"} {
		if bytes.Contains(raw, []byte(s)) {
			t.Fatalf("redacted report contains %q", s)
		}
	}
	if !bytes.HasSuffix(raw, []byte("}\n")) || bench.ToleranceFor(red) != bench.GateTolerance {
		t.Fatal("trailing newline or tolerance selection")
	}
	orig := gateBaseReport()
	orig.Redacted()
	if g := red.Results[0]; red.Config.GitCommit != "" || g.P50Millis != 0 || g.P95Millis != 0 || g.IngestMs != 0 ||
		g.RecallAtK != 0.75 || !reflect.DeepEqual(orig, gateBaseReport()) {
		t.Fatalf("redaction must clear commit and timing only, on a copy: %+v", red)
	}
	red.Config.Embedder = "openai-compatible"
	if bench.ToleranceFor(red) != bench.RealTolerance {
		t.Fatal("real embedder must select RealTolerance")
	}
}

func TestDatasetHash(t *testing.T) {
	mk := func() *bench.Dataset {
		return &bench.Dataset{
			Items:     []bench.Item{{ID: "a", Content: "alpha", Group: "g"}},
			Questions: []bench.Question{{Query: "q", Group: "g"}},
		}
	}
	h := bench.DatasetHash(mk(), map[string]string{"a": "b"})
	if len(h) != 64 || h != bench.DatasetHash(mk(), map[string]string{"a": "b"}) {
		t.Fatal("hash not stable")
	}
	empty := mk()
	empty.Questions[0].Gold = []string{}
	if bench.DatasetHash(empty, map[string]string{"a": "b"}) != h {
		t.Fatal("nil and empty gold must hash the same")
	}
	content := mk()
	content.Items[0].Content = "alphb"
	if bench.DatasetHash(content, map[string]string{"a": "b"}) == h || bench.DatasetHash(mk(), map[string]string{"a": "c"}) == h {
		t.Fatal("content and supersession links must change the hash")
	}
}
