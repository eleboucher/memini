package bench

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/eleboucher/memini/internal/llm"
)

// Baseline arms for the QA harness. Both answer without memini: they hand the
// reader a context built straight from the corpus, so the QA table can say
// what the memory system buys over doing nothing clever.
const (
	// ArmMemini is the system under test: service.Answer over hybrid recall.
	ArmMemini = "memini"
	// ArmFullContext hands the reader every memory of the question's namespace
	// dated up to the question date. No retrieval at all.
	ArmFullContext = "full-context"
	// ArmBM25 keeps the corpus as one flat text file per namespace, a line per
	// memory, and hands the reader the top-k lines by BM25. No embeddings, no
	// tiers, no lifecycle: the flat-notes-file alternative to a memory service.
	ArmBM25 = "bm25"
)

// BaselineReaderSystem is the reader prompt the baseline arms use: a verbatim
// copy of service's unexported answerSystem, so the arms differ from memini
// by context only. TestBaselineReaderPromptMatchesProduction fails on drift.
const BaselineReaderSystem = `You answer the question using ONLY the provided memories.

IMPORTANT RULES:
1. Scan ALL provided memories before answering. Do a SECOND full scan after your
   initial read — items at later positions are commonly missed.
2. For conflicting values of the same fact, use the most recent memory. The latest
   value REPLACES all earlier ones — do not sum or average. Memories about different
   people/contexts are NOT conflicting.
3. Use the dates in [brackets] to resolve relative time references ('last year',
   'two months ago') to a specific date, month, or year. Answer with the absolute
   value — never repeat the relative phrase.
4. Memories tagged [may conflict with #N] disagree on the same claim. When their
   dates cannot order them, reply "conflicting memories" rather than silently
   picking one.
5. Connect facts across memories and infer the answer when it is implied rather
   than stated outright. Facts needed for an answer are often in unrelated
   conversations — search ALL memories for each fact independently.
6. For counting or listing questions, enumerate each item with its date before
   giving the total. Do not skip items found during reasoning.
7. Never invent a specific (name, date, number, place) that no memory states or
   implies. Finding related context is not the same as finding the answer.
8. If no memory is relevant, or the specific fact asked for is missing, reply
   "I don't know".

Before answering, reason step-by-step inside <mem_thinking> tags:
- List every relevant memory and its date.
- For temporal questions: identify all dates, compute intervals from the question date.
- For counting: enumerate each item with its date.
- For preference questions: scan ALL memories for what the user likes, dislikes,
  avoids, or prefers — even indirectly stated. Infer implicit preferences from
  their actions and choices, not just explicit "I prefer" statements.
- CONTEXT CHECK: Before using a memory's value, verify it applies to the SAME
  context as the question (same person, same topic, same time period).
After your reasoning, give the final answer on a new line after </mem_thinking>.
Reply with the fact(s) only, as briefly as the question allows: a name, date, number,
or short phrase for a single fact, or one short sentence when the question asks you
to combine several facts.`

// Baseline builds the reader context for one baseline arm.
type Baseline struct {
	arm   string
	items map[string][]Item     // by group, oldest first (full-context)
	index map[string]*bm25Index // by group (bm25)
	// corpusTokens is each group's total estimated tokens: the denominator of
	// token efficiency.
	corpusTokens map[string]int
}

// NewBaseline prepares arm (ArmFullContext or ArmBM25) over ds. The BM25 arm
// writes its flat files under dir and indexes them from disk.
func NewBaseline(arm string, ds *Dataset, dir string) (*Baseline, error) {
	b := &Baseline{arm: arm, items: map[string][]Item{}, corpusTokens: GroupTokens(ds.Items)}
	for _, it := range ds.Items {
		b.items[it.Group] = append(b.items[it.Group], it)
	}
	for _, items := range b.items {
		sort.SliceStable(items, func(i, j int) bool { return items[i].Time.Before(items[j].Time) })
	}
	switch arm {
	case ArmFullContext:
		return b, nil
	case ArmBM25:
		b.index = map[string]*bm25Index{}
		n := 0
		for group, items := range b.items {
			path := filepath.Join(dir, fmt.Sprintf("flat-%04d.txt", n))
			n++
			if err := writeFlatFile(path, items); err != nil {
				return nil, err
			}
			idx, err := indexFlatFile(path)
			if err != nil {
				return nil, err
			}
			b.index[group] = idx
		}
		return b, nil
	default:
		return nil, fmt.Errorf("bench: unknown baseline arm %q (want %s|%s)", arm, ArmFullContext, ArmBM25)
	}
}

// GroupTokens estimates each group's whole corpus in reader-context tokens: the
// denominator of token efficiency for every QA arm.
func GroupTokens(items []Item) map[string]int {
	out := map[string]int{}
	for _, it := range items {
		out[it.Group] += estimateTokens(contextLine(it))
	}
	return out
}

// Context returns the lines handed to the reader for q: the whole namespace up
// to the question date (full-context, k ignored), or the top-k flat-file lines
// by BM25, restored to file order (which is chronological).
func (b *Baseline) Context(q Question, k int) []string {
	if b.arm == ArmBM25 {
		idx := b.index[q.Group]
		if idx == nil {
			return nil
		}
		return idx.top(q.Query, k)
	}
	var lines []string
	for _, it := range b.items[q.Group] {
		if !q.Now.IsZero() && it.Time.After(q.Now) {
			continue
		}
		lines = append(lines, contextLine(it))
	}
	return lines
}

// contextLine renders one memory the way the production reader sees it: a
// date bracket, then the content on a single line.
func contextLine(it Item) string {
	content := strings.Join(strings.Fields(it.Content), " ")
	if it.Time.IsZero() {
		return content
	}
	return "[" + it.Time.Format("2006-01-02") + "] " + content
}

func writeFlatFile(path string, items []Item) error {
	var b strings.Builder
	for _, it := range items {
		b.WriteString(contextLine(it))
		b.WriteByte('\n')
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// bm25Index is Okapi BM25 over the lines of one flat file.
type bm25Index struct {
	lines  []string
	tf     []map[string]int
	length []int
	df     map[string]int
	avgLen float64
}

const (
	bm25K1 = 1.2
	bm25B  = 0.75
)

func indexFlatFile(path string) (*bm25Index, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	idx := &bm25Index{df: map[string]int{}}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	total := 0
	for sc.Scan() {
		toks := bm25Tokens(sc.Text())
		tf := make(map[string]int, len(toks))
		for _, t := range toks {
			tf[t]++
		}
		for t := range tf {
			idx.df[t]++
		}
		idx.lines = append(idx.lines, sc.Text())
		idx.tf = append(idx.tf, tf)
		idx.length = append(idx.length, len(toks))
		total += len(toks)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(idx.lines) > 0 {
		idx.avgLen = float64(total) / float64(len(idx.lines))
	}
	return idx, nil
}

// bm25Tokens lowercases and splits on anything that is not a letter or digit.
func bm25Tokens(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// top returns up to k lines scoring above zero, best first by BM25, then put
// back in file order.
func (idx *bm25Index) top(query string, k int) []string {
	type scored struct {
		line  int
		score float64
	}
	n := float64(len(idx.lines))
	var hits []scored
	for i, tf := range idx.tf {
		var score float64
		for _, t := range bm25Tokens(query) {
			f := float64(tf[t])
			if f == 0 {
				continue
			}
			df := float64(idx.df[t])
			idf := math.Log(1 + (n-df+0.5)/(df+0.5))
			score += idf * f * (bm25K1 + 1) / (f + bm25K1*(1-bm25B+bm25B*float64(idx.length[i])/idx.avgLen))
		}
		if score > 0 {
			hits = append(hits, scored{i, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	hits = hits[:min(k, len(hits))]
	sort.Slice(hits, func(i, j int) bool { return hits[i].line < hits[j].line })
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = idx.lines[h.line]
	}
	return out
}

// QAOutcome is one graded answer plus what it cost in reader context.
// InjectedTokens estimates the memory text handed to the reader; CorpusTokens
// is the same estimate for the question's whole namespace, so their ratio is
// the token efficiency of answering from that arm instead of from everything.
type QAOutcome struct {
	Correct        bool
	Answer         string
	InjectedTokens int
	CorpusTokens   int
}

// BaselineAnswerAndJudge answers q from a baseline context with the
// production reader prompt and grades it with the same judge as
// AnswerAndJudge.
func BaselineAnswerAndJudge(
	ctx context.Context, b *Baseline, reader, judge llm.Completer, q Question, k int,
) (QAOutcome, error) {
	lines := b.Context(q, k)
	out := QAOutcome{CorpusTokens: b.corpusTokens[q.Group]}
	var mem strings.Builder
	for i, line := range lines {
		out.InjectedTokens += estimateTokens(line)
		fmt.Fprintf(&mem, "%d. %s\n", i+1, line)
	}
	user := "Memories:\n" + mem.String() + "\nQuestion: " + q.Query + "\nAnswer:"
	if !q.Now.IsZero() {
		user = "Today's date: " + q.Now.Format("2006-01-02") + "\n" + user
	}
	ans, err := reader.Complete(ctx, BaselineReaderSystem, user)
	if err != nil {
		return out, err
	}
	out.Answer = stripThinking(ans)
	out.Correct, err = judgeAnswer(ctx, judge, q, out.Answer)
	return out, err
}

// stripThinking drops the <mem_thinking> reasoning the reader prompt asks for,
// as service.Answer does before returning.
func stripThinking(s string) string {
	const open, closeTag = "<mem_thinking>", "</mem_thinking>"
	for {
		start := strings.Index(s, open)
		if start < 0 {
			return strings.TrimSpace(s)
		}
		end := strings.Index(s, closeTag)
		if end < start {
			return strings.TrimSpace(s[:start])
		}
		s = s[:start] + s[end+len(closeTag):]
	}
}
