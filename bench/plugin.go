package bench

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/eleboucher/memini/internal/store"
)

// PluginRequest is the shape of the recall the Claude Code plugin sends on
// every prompt: a result limit, a token budget over the concise projection,
// and a floor on the final ranked score.
type PluginRequest struct {
	Limit        int     `json:"limit"`
	MaxTokens    int     `json:"max_tokens"`
	MinRankScore float64 `json:"min_rank_score"`
}

// DefaultPluginRequest is the plugin's shipped prompt recall, read from the
// default client settings (recall_limit, inject_recall_max_tok,
// inject_recall_min_score). The 0.5 rank floor is kept because on the offline
// bag-of-words embedder it leaves every answerable question with results while
// still trimming what is returned, so measuring with it carries signal.
func DefaultPluginRequest() PluginRequest {
	s := store.DefaultClientSettings()
	return PluginRequest{
		Limit:        *s.RecallLimit,
		MaxTokens:    *s.InjectRecallMaxTok,
		MinRankScore: *s.InjectRecallMinScore,
	}
}

// PluginRecaller is a system that can answer a recall shaped like the
// plugin's prompt injection.
type PluginRecaller interface {
	RecallPlugin(ctx context.Context, group, query string, req PluginRequest) ([]RecallHit, error)
}

// PluginOutcome is what one question's plugin recall returned.
type PluginOutcome struct {
	IDs    []string `json:"ids,omitempty"` // one entry per returned hit, in rank order; a hit's item IDs joined with "+"
	Tokens int      `json:"tokens"`
	Hit    bool     `json:"hit"`
	Stale  bool     `json:"stale"`
}

// PluginResult aggregates a plugin-request pass over a dataset: recall at the
// plugin's limit, the tokens it would inject, and the harm it does (stale
// superseded items, results returned for questions with no correct answer).
type PluginResult struct {
	Request             PluginRequest `json:"request"`
	Questions           int           `json:"questions"`
	RecallAtLimit       float64       `json:"recall_at_limit"`
	TokensInjectedMean  float64       `json:"tokens_injected_mean"`
	HitsReturned        int           `json:"hits_returned"`
	EmptyAnswerable     int           `json:"empty_answerable"`
	StaleQuestions      int           `json:"stale_questions"`
	AbstentionQuestions int           `json:"abstention_questions"`
	AbstentionReturned  int           `json:"abstention_returned"`
	AbstentionHits      int           `json:"abstention_hits"`
}

// RunPlugin asks every question once with req and scores the result. The
// system must already be ingested. superseded maps an item ID to the item that
// replaced it; a returned superseded item counts as stale unless the question
// names it as gold. A question is answerable when its Gold is non-empty.
// Rates divide by all questions, as Run does.
func RunPlugin(
	ctx context.Context, sys PluginRecaller, ds *Dataset, superseded map[string]string, req PluginRequest,
) (*PluginResult, []PluginOutcome, error) {
	res := &PluginResult{Request: req, Questions: len(ds.Questions)}
	per := make([]PluginOutcome, len(ds.Questions))
	var hits, tokens int
	for qi, q := range ds.Questions {
		got, err := sys.RecallPlugin(ctx, q.Group, q.Query, req)
		if err != nil {
			return nil, nil, fmt.Errorf("bench: plugin recall %q: %w", q.Query, err)
		}
		out := PluginOutcome{Hit: firstGoldRankHits(got, q.Gold) >= 0}
		for _, h := range got {
			out.IDs = append(out.IDs, strings.Join(h.IDs, "+"))
			out.Tokens += h.BudgetTokens
			if !out.Stale && staleHit(h, q, superseded) {
				out.Stale = true
			}
		}
		per[qi] = out

		res.HitsReturned += len(got)
		tokens += out.Tokens
		if out.Hit {
			hits++
		}
		if out.Stale {
			res.StaleQuestions++
		}
		if len(q.Gold) == 0 {
			res.AbstentionQuestions++
			res.AbstentionHits += len(got)
			if len(got) > 0 {
				res.AbstentionReturned++
			}
		} else if len(got) == 0 {
			res.EmptyAnswerable++
		}
	}
	if n := float64(len(ds.Questions)); n > 0 {
		res.RecallAtLimit = float64(hits) / n
		res.TokensInjectedMean = float64(tokens) / n
	}
	return res, per, nil
}

// staleHit reports whether h carries a superseded item the question does not
// itself ask about.
func staleHit(h RecallHit, q Question, superseded map[string]string) bool {
	for _, id := range h.IDs {
		if _, ok := superseded[id]; ok && !slices.Contains(q.Gold, id) && !slices.Contains(q.GoldAll, id) {
			return true
		}
	}
	return false
}
