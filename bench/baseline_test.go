//go:build bench

package bench_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eleboucher/memini/bench"
)

var baselineT0 = time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)

func baselineDataset() *bench.Dataset {
	day := 24 * time.Hour
	return &bench.Dataset{
		Name: "baseline-sample",
		Items: []bench.Item{
			{ID: "new", Group: "g", Time: baselineT0.Add(2 * day), Content: "The rerank timeout default is now 10s."},
			{ID: "old", Group: "g", Time: baselineT0, Content: "The rerank timeout default is 3s."},
			{ID: "cache", Group: "g", Time: baselineT0.Add(day), Content: "The cache TTL is ten minutes and the cache is in-process."},
			{ID: "future", Group: "g", Time: baselineT0.Add(9 * day), Content: "The rerank timeout default moved to 30s."},
			{ID: "other", Group: "elsewhere", Time: baselineT0, Content: "The rerank timeout default is 99s."},
		},
	}
}

func TestFullContextBaseline(t *testing.T) {
	b, err := bench.NewBaseline(bench.ArmFullContext, baselineDataset(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q := bench.Question{Query: "what is the rerank timeout default", Group: "g", Now: baselineT0.Add(5 * 24 * time.Hour)}
	got := b.Context(q, 1)
	want := []string{
		"[2026-07-01] The rerank timeout default is 3s.",
		"[2026-07-02] The cache TTL is ten minutes and the cache is in-process.",
		"[2026-07-03] The rerank timeout default is now 10s.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("full context = %q, want every item of the group up to the question date, oldest first: %q", got, want)
	}
}

func TestBM25FlatFileBaseline(t *testing.T) {
	b, err := bench.NewBaseline(bench.ArmBM25, baselineDataset(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q := bench.Question{Query: "how long is the cache TTL?", Group: "g", Now: baselineT0.Add(5 * 24 * time.Hour)}
	got := b.Context(q, 1)
	if len(got) != 1 || !strings.Contains(got[0], "cache TTL is ten minutes") {
		t.Fatalf("bm25 top-1 = %q, want the cache line", got)
	}
	// k larger than the matching lines returns only lines that share a term.
	if got := b.Context(bench.Question{Query: "cache", Group: "g"}, 10); len(got) != 1 {
		t.Fatalf("bm25 returned %d lines for a one-line match, want 1: %q", len(got), got)
	}
	if got := b.Context(bench.Question{Query: "rerank timeout", Group: "elsewhere"}, 10); len(got) != 1 || !strings.Contains(got[0], "99s") {
		t.Fatalf("bm25 crossed groups: %q", got)
	}
}

// scriptedChat answers the reader call with a fixed reply and grades CORRECT
// when the candidate carries want.
type scriptedChat struct {
	reply, want string
	readerUser  string
}

func (c *scriptedChat) Complete(_ context.Context, system, user string) (string, error) {
	if strings.HasPrefix(system, "You grade answers") {
		if strings.Contains(user, "Candidate: "+c.want) {
			return "CORRECT", nil
		}
		return "INCORRECT", nil
	}
	c.readerUser = user
	return c.reply, nil
}

func TestBaselineAnswerAndJudge(t *testing.T) {
	b, err := bench.NewBaseline(bench.ArmFullContext, baselineDataset(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q := bench.Question{
		Query: "what is the rerank timeout default", Answer: "10s", Group: "g",
		Now: baselineT0.Add(5 * 24 * time.Hour),
	}
	chat := &scriptedChat{reply: "<mem_thinking>3s then 10s</mem_thinking>\n10s", want: "10s"}
	out, err := bench.BaselineAnswerAndJudge(context.Background(), b, chat, chat, q, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Correct || out.Answer != "10s" {
		t.Fatalf("outcome = %+v, want a correct answer of 10s with the reasoning stripped", out)
	}
	if !strings.Contains(chat.readerUser, "Today's date: 2026-07-06") || !strings.Contains(chat.readerUser, "3. [2026-07-03]") {
		t.Fatalf("reader prompt lacks the question date or numbered context:\n%s", chat.readerUser)
	}
	// Three context lines of 45, 69 and 51 bytes: 12 + 18 + 13 tokens at 4 bytes/token.
	if out.InjectedTokens != 43 {
		t.Fatalf("injected tokens = %d, want 43", out.InjectedTokens)
	}
	if out.CorpusTokens <= out.InjectedTokens {
		t.Fatalf("corpus tokens %d should exceed the injected %d (one item is dated after the question)", out.CorpusTokens, out.InjectedTokens)
	}
}

// TestBaselineReaderPromptMatchesProduction keeps the baselines honest: they
// must be read by the same prompt as service.Answer, or the arms differ by
// prompt as well as by retrieval. The production prompt is unexported, so the
// bench carries a copy and this test fails when the two drift.
func TestBaselineReaderPromptMatchesProduction(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "../internal/service/answer.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var prod string
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok || len(vs.Names) != 1 || vs.Names[0].Name != "answerSystem" || len(vs.Values) != 1 {
			return true
		}
		if lit, ok := vs.Values[0].(*ast.BasicLit); ok {
			prod, _ = strconv.Unquote(lit.Value)
		}
		return false
	})
	if prod == "" {
		t.Fatal("answerSystem not found in internal/service/answer.go")
	}
	if prod != bench.BaselineReaderSystem {
		t.Fatal("bench.BaselineReaderSystem has drifted from service's answerSystem; copy the prompt across again")
	}
}
