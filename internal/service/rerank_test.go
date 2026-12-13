package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/rerank"
	"github.com/eleboucher/memini/internal/service"
)

// reverseReranker reorders candidates last-first; errReranker always fails.
type reverseReranker struct{ called bool }

func (r *reverseReranker) Rerank(_ context.Context, _ string, c []rerank.Candidate) ([]string, error) {
	r.called = true
	out := make([]string, len(c))
	for i := range c {
		out[len(c)-1-i] = c[i].ID
	}
	return out, nil
}

type errReranker struct{ called bool }

func (r *errReranker) Rerank(_ context.Context, _ string, _ []rerank.Candidate) ([]string, error) {
	r.called = true
	return nil, errors.New("boom")
}

// slowReranker blocks until its context is canceled, simulating a backend that
// is too slow to answer within the rerank timeout.
type slowReranker struct{ err error }

func (r *slowReranker) Rerank(ctx context.Context, _ string, _ []rerank.Candidate) ([]string, error) {
	<-ctx.Done()
	r.err = ctx.Err()
	return nil, ctx.Err()
}

// emptyReranker returns no IDs, simulating an LLM that answers "none" or a
// cross-encoder that scored every candidate below its cutoff.
type emptyReranker struct{ called bool }

func (r *emptyReranker) Rerank(_ context.Context, _ string, _ []rerank.Candidate) ([]string, error) {
	r.called = true
	return nil, nil
}

func ingestTwo(t *testing.T, svc *service.Service) {
	t.Helper()
	ctx := context.Background()
	for _, d := range []string{"alpha apple fruit", "beta banana fruit"} {
		if _, err := svc.Remember(ctx, service.RememberInput{Namespace: "alice", Content: d, Tier: memory.TierSemantic}); err != nil {
			t.Fatalf("remember: %v", err)
		}
	}
}

func recallIDs(t *testing.T, svc *service.Service) []string {
	t.Helper()
	res, err := svc.Recall(context.Background(), service.RecallInput{Namespace: "alice", Query: "fruit", Limit: 2})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	ids := make([]string, len(res))
	for i, r := range res {
		ids[i] = r.Memory.ID
	}
	return ids
}

func TestRecallPromptFastPathSkipsRerankerAndKeepsThreeEligibleResults(t *testing.T) {
	st := openTestStore(t)
	rr := &reverseReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(rr, "test"), service.WithPromptRerank(false))
	ingestFruit(t, svc, 3)

	got, err := svc.Recall(context.Background(), service.RecallInput{
		Namespace: "alice", Query: "fruit", Limit: 3, Source: "prompt",
	})
	if err != nil {
		t.Fatalf("prompt recall: %v", err)
	}
	if rr.called {
		t.Fatal("prompt fast path invoked reranker")
	}
	if len(got) != 3 {
		t.Fatalf("prompt fast path returned %d eligible results, want 3", len(got))
	}
}

func TestRecallPromptFastPathPreservesRecallFilters(t *testing.T) {
	st := openTestStore(t)
	rr := &reverseReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(rr, "test"), service.WithPromptRerank(false))
	ctx := context.Background()
	for _, m := range []service.RememberInput{
		{Namespace: "alice", Content: "fruit keep one", Tier: memory.TierSemantic, Metadata: map[string]any{"session_id": "other"}},
		{Namespace: "alice", Content: "fruit keep two", Tier: memory.TierSemantic, Metadata: map[string]any{"session_id": "other"}},
		{Namespace: "alice", Content: "fruit excluded session", Tier: memory.TierSemantic, Metadata: map[string]any{"session_id": "mine"}},
		{Namespace: "bob", Content: "fruit foreign namespace", Tier: memory.TierSemantic},
	} {
		if _, err := svc.Remember(ctx, m); err != nil {
			t.Fatalf("remember: %v", err)
		}
	}
	all, err := svc.Recall(ctx, service.RecallInput{Namespace: "alice", Query: "fruit", Limit: 10, Source: "prompt"})
	if err != nil || len(all) < 2 {
		t.Fatalf("baseline prompt recall: %v, got %d results", err, len(all))
	}
	// The two direct matches normalize to 1.0 while the third candidate is
	// weaker; use a literal floor so this remains independent of tie ordering.
	floor := 0.75

	var excludedID string
	for _, r := range all {
		if r.Memory.Metadata["session_id"] == "other" {
			excludedID = r.Memory.ID
			break
		}
	}
	if excludedID == "" {
		t.Fatal("baseline did not return an ID eligible for exclusion")
	}
	got, err := svc.Recall(ctx, service.RecallInput{
		Namespace: "alice", Query: "fruit", Limit: 10, Source: "prompt",
		ExcludeIDs: []string{excludedID}, ExcludeMetadata: map[string]string{"session_id": "mine"},
		MinRankScore: floor,
	})
	if err != nil {
		t.Fatalf("filtered prompt recall: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("filter assertion must exercise at least one retained result")
	}
	for _, r := range got {
		if r.Memory.ID == excludedID || r.Memory.Metadata["session_id"] == "mine" || r.Memory.Namespace != "alice" {
			t.Fatalf("prompt fast path ignored recall filters: %+v", r)
		}
		if r.Score < floor {
			t.Fatalf("prompt fast path ignored min_rank_score: %v < %v", r.Score, floor)
		}
	}
	if rr.called {
		t.Fatal("filtered prompt fast path invoked reranker")
	}

	var omitted int
	budgeted, err := svc.Recall(ctx, service.RecallInput{
		Namespace: "alice", Query: "fruit", Limit: 10, Source: "prompt", MaxTokens: 1, Omitted: &omitted,
	})
	if err != nil {
		t.Fatalf("token-budgeted prompt recall: %v", err)
	}
	if len(budgeted) != 1 || omitted == 0 {
		t.Fatalf("prompt fast path must retain token-floor behavior: results=%d omitted=%d", len(budgeted), omitted)
	}
}

func TestRecallNonPromptSourcesStillRerankWithPromptFastPath(t *testing.T) {
	for _, source := range []string{"", "tool", "memory_search", "other", "Prompt"} {
		t.Run(source, func(t *testing.T) {
			st := openTestStore(t)
			rr := &reverseReranker{}
			svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
				service.WithReranker(rr, "test"), service.WithPromptRerank(false))
			ingestTwo(t, svc)
			if _, err := svc.Recall(context.Background(), service.RecallInput{
				Namespace: "alice", Query: "fruit", Limit: 2, Source: source,
			}); err != nil {
				t.Fatalf("non-prompt recall: %v", err)
			}
			if !rr.called {
				t.Fatal("non-prompt recall did not invoke reranker")
			}
		})
	}
}

func TestRecallPromptRerankDefaultsToExistingBehavior(t *testing.T) {
	st := openTestStore(t)
	rr := &reverseReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(), service.WithReranker(rr, "test"))
	ingestTwo(t, svc)
	if _, err := svc.Recall(context.Background(), service.RecallInput{
		Namespace: "alice", Query: "fruit", Limit: 2, Source: "prompt",
	}); err != nil {
		t.Fatalf("default prompt recall: %v", err)
	}
	if !rr.called {
		t.Fatal("default prompt recall did not preserve reranking")
	}
}

func TestRecallRerankerReordersByVerdict(t *testing.T) {
	st := openTestStore(t)
	base := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	ingestTwo(t, base)
	baseIDs := recallIDs(t, base)
	if len(baseIDs) != 2 {
		t.Fatalf("baseline returned %d, want 2", len(baseIDs))
	}

	rr := &reverseReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(), service.WithReranker(rr, "test"))
	got := recallIDs(t, svc)
	if !rr.called {
		t.Fatal("reranker not invoked")
	}
	if got[0] != baseIDs[1] || got[1] != baseIDs[0] {
		t.Fatalf("rerank did not reverse: base=%v got=%v", baseIDs, got)
	}
}

func TestRecallRerankerFallsBackOnError(t *testing.T) {
	st := openTestStore(t)
	base := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	ingestTwo(t, base)
	baseIDs := recallIDs(t, base)

	rr := &errReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(), service.WithReranker(rr, "test"))
	got := recallIDs(t, svc)
	if !rr.called {
		t.Fatal("reranker not invoked")
	}
	if len(got) != len(baseIDs) || got[0] != baseIDs[0] {
		t.Fatalf("failed rerank should keep composite order: base=%v got=%v", baseIDs, got)
	}
}

func TestRecallRerankerTimeoutFallsBackToComposite(t *testing.T) {
	st := openTestStore(t)
	base := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	ingestTwo(t, base)
	baseIDs := recallIDs(t, base)

	rr := &slowReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(rr, "test"), service.WithRerankTimeout(10*time.Millisecond))
	got := recallIDs(t, svc)
	if !errors.Is(rr.err, context.DeadlineExceeded) {
		t.Fatalf("reranker should be canceled by the rerank timeout, got %v", rr.err)
	}
	if len(got) != len(baseIDs) || got[0] != baseIDs[0] {
		t.Fatalf("timed-out rerank should keep composite order: base=%v got=%v", baseIDs, got)
	}
}

func TestRecallRerankerFallsBackOnEmptyVerdict(t *testing.T) {
	st := openTestStore(t)
	base := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	ingestTwo(t, base)
	baseIDs := recallIDs(t, base)

	rr := &emptyReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(), service.WithReranker(rr, "test"))
	got := recallIDs(t, svc)
	if !rr.called {
		t.Fatal("reranker not invoked")
	}
	if len(got) != len(baseIDs) || got[0] != baseIDs[0] {
		t.Fatalf("empty rerank verdict should keep composite order: base=%v got=%v", baseIDs, got)
	}
}

// poolReranker records the candidate pool it was handed and moves the last
// candidate to the front, so a memory the composite ranker left outside the
// caller's limit surfaces in the results iff it reached the reranker at all.
type poolReranker struct{ seen int }

func (r *poolReranker) Rerank(_ context.Context, _ string, c []rerank.Candidate) ([]string, error) {
	r.seen = len(c)
	out := make([]string, 0, len(c))
	if len(c) > 0 {
		out = append(out, c[len(c)-1].ID)
	}
	for _, cand := range c[:max(len(c)-1, 0)] {
		out = append(out, cand.ID)
	}
	return out, nil
}

// ingestFruit stores n distinct memories that all match the query "fruit", so
// the retrieval legs return them all and composite ranking has to order them.
func ingestFruit(t *testing.T, svc *service.Service, n int) {
	t.Helper()
	ctx := context.Background()
	for i := range n {
		content := fmt.Sprintf("fruit number %d is tasty", i)
		if _, err := svc.Remember(ctx, service.RememberInput{
			Namespace: "alice", Content: content, Tier: memory.TierSemantic,
		}); err != nil {
			t.Fatalf("remember %d: %v", i, err)
		}
	}
}

// The reranker's whole value is rescuing candidates the composite ranker left
// just outside the limit. Before WithRerankPool it only ever saw the final k,
// so a cross-encoder could reorder the top k but never promote rank k+1.
func TestRecallRerankPoolExceedsLimit(t *testing.T) {
	const total, limit = 12, 3

	st := openTestStore(t)
	seed := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	ingestFruit(t, seed, total)

	rr := &poolReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(rr, "test"), service.WithRerankPool(total))

	res, err := svc.Recall(context.Background(), service.RecallInput{
		Namespace: "alice", Query: "fruit", Limit: limit,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if rr.seen <= limit {
		t.Fatalf("reranker saw %d candidates, want more than the limit of %d — "+
			"it cannot rescue a memory ranked outside the top k", rr.seen, limit)
	}
	if len(res) != limit {
		t.Fatalf("recall returned %d results, want it truncated to the limit of %d", len(res), limit)
	}
}

// The pool is a ceiling on what the reranker sees, not on what recall returns.
func TestRecallRerankPoolCapsCandidates(t *testing.T) {
	const total, limit, pool = 12, 2, 5

	st := openTestStore(t)
	seed := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	ingestFruit(t, seed, total)

	rr := &poolReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(rr, "test"), service.WithRerankPool(pool))

	res, err := svc.Recall(context.Background(), service.RecallInput{
		Namespace: "alice", Query: "fruit", Limit: limit,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if rr.seen != pool {
		t.Fatalf("reranker saw %d candidates, want exactly the pool size %d", rr.seen, pool)
	}
	if len(res) != limit {
		t.Fatalf("recall returned %d results, want %d", len(res), limit)
	}
}

// An unset pool must not silently deepen an existing deployment's rerank calls.
func TestRecallRerankPoolDefaultsToLimit(t *testing.T) {
	const total, limit = 12, 3

	st := openTestStore(t)
	seed := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	ingestFruit(t, seed, total)

	rr := &poolReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(rr, "test"))

	if _, err := svc.Recall(context.Background(), service.RecallInput{
		Namespace: "alice", Query: "fruit", Limit: limit,
	}); err != nil {
		t.Fatalf("recall: %v", err)
	}
	if rr.seen != limit {
		t.Fatalf("reranker saw %d candidates with no pool configured, want the limit %d", rr.seen, limit)
	}
}

func TestRecallRerankEmptyVerdictReturnsEmpty(t *testing.T) {
	// With a rerank-score gate configured (WithRerankEmptyVerdict), an empty
	// rerank result is the gate's verdict — "nothing in the pool is relevant" —
	// and must NOT fall back to the ungated composite order, which would undo
	// the gate exactly on the queries it exists for.
	st := openTestStore(t)
	rr := &emptyReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(rr, "test"), service.WithRerankEmptyVerdict())
	ingestTwo(t, svc)
	got := recallIDs(t, svc)
	if !rr.called {
		t.Fatal("reranker not invoked")
	}
	if len(got) != 0 {
		t.Fatalf("gated-empty verdict must return no results, got %v", got)
	}
}

func TestRecallRerankEmptyVerdictErrorReturnsEmpty(t *testing.T) {
	// A configured score gate is a relevance requirement. If its backend is
	// unavailable, returning the ungated composite order would inject exactly
	// the candidates the operator configured the gate to reject.
	st := openTestStore(t)
	base := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	ingestTwo(t, base)
	baseIDs := recallIDs(t, base)

	rr := &errReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(rr, "test"), service.WithRerankEmptyVerdict())
	got := recallIDs(t, svc)
	if !rr.called {
		t.Fatal("reranker not invoked")
	}
	if len(baseIDs) == 0 {
		t.Fatal("test setup needs an otherwise-recallable composite result")
	}
	if len(got) != 0 {
		t.Fatalf("a gated rerank error must fail closed: got=%v", got)
	}
}

func TestRecallRerankEmptyVerdictTimeoutReturnsEmpty(t *testing.T) {
	st := openTestStore(t)
	seed := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	ingestTwo(t, seed)

	rr := &slowReranker{}
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(rr, "test"), service.WithRerankEmptyVerdict(),
		service.WithRerankTimeout(10*time.Millisecond))
	got := recallIDs(t, svc)
	if !errors.Is(rr.err, context.DeadlineExceeded) {
		t.Fatalf("reranker should be canceled by the timeout, got %v", rr.err)
	}
	if len(got) != 0 {
		t.Fatalf("a gated rerank timeout must fail closed: got=%v", got)
	}
}

func TestRecallFlagsRerankTruncatedHits(t *testing.T) {
	st := openTestStore(t)
	trunc := func(s string) bool { return len(s) > 17 }
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithReranker(&reverseReranker{}, "test"), service.WithRerankTruncation(trunc))
	ingestTwo(t, svc) // "alpha apple fruit", "beta banana fruit": 17 bytes each
	if _, err := svc.Remember(context.Background(), service.RememberInput{
		Namespace: "alice", Content: "gamma grapefruit fruit salad", Tier: memory.TierSemantic,
	}); err != nil {
		t.Fatalf("remember: %v", err)
	}
	res, err := svc.Recall(context.Background(), service.RecallInput{Namespace: "alice", Query: "fruit", Limit: 3})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if len(res) != 3 {
		t.Fatalf("want 3 hits, got %d", len(res))
	}
	for _, r := range res {
		want := r.Memory.Content == "gamma grapefruit fruit salad"
		if r.RerankTruncated != want {
			t.Errorf("%q: RerankTruncated = %v, want %v", r.Memory.Content, r.RerankTruncated, want)
		}
	}
}

func TestRecallDoesNotFlagWhenRerankDidNotRun(t *testing.T) {
	always := func(string) bool { return true }
	cases := []struct {
		name   string
		opts   []service.Option
		source string
	}{
		{name: "no reranker", opts: []service.Option{service.WithRerankTruncation(always)}},
		{name: "rerank error falls back", opts: []service.Option{
			service.WithReranker(&errReranker{}, "test"), service.WithRerankTruncation(always)}},
		{name: "truncation never wired", opts: []service.Option{service.WithReranker(&reverseReranker{}, "test")}},
		{name: "prompt recall skips rerank", source: "prompt", opts: []service.Option{
			service.WithReranker(&reverseReranker{}, "test"), service.WithPromptRerank(false),
			service.WithRerankTruncation(always)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := openTestStore(t)
			svc := service.New(st, embedtest.New(dims), append([]service.Option{service.WithSyncReinforce()}, tc.opts...)...)
			ingestTwo(t, svc)
			res, err := svc.Recall(context.Background(), service.RecallInput{
				Namespace: "alice", Query: "fruit", Limit: 2, Source: tc.source,
			})
			if err != nil {
				t.Fatalf("recall: %v", err)
			}
			if len(res) == 0 {
				t.Fatal("no hits")
			}
			for _, r := range res {
				if r.RerankTruncated {
					t.Errorf("%q flagged though the reranker did not judge it", r.Memory.Content)
				}
			}
		})
	}
}
