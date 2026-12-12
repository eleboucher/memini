package service

// Server-enforced token budgets (PR-F). The server — not the client — decides
// how many results/briefing items fit a caller's token budget, and reports
// what it omitted, so filtering is authoritative and visible: the client's
// own fitByTokens trim survives only as an old-server fallback and a guard
// for the render skeleton the server cannot see.
//
// Estimation is the SHARED estimator (render.ApproxTokens — the client's
// approxTokens recipe replicated exactly) over the content the response will
// actually ship — the concise text when the response projection is concise —
// plus render.ItemOverheadTokens per item for the client's render skeleton.
// An estimate, deliberately: the budget bounds token spend approximately.
//
// The one dependency quirk: internal/api/render is the response-projection
// package, and estimating "what the response ships" IS a projection concern,
// so importing it here is the honest direction — the alternative (trimming in
// the REST layer) would log activity events for results that never shipped.

import (
	"github.com/eleboucher/memini/internal/api/render"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// budgetItemCost estimates one memory's shipped size: the concise projection
// (under conciseMax) when concise is set, else the full content, plus the
// per-item render overhead.
func budgetItemCost(m *memory.Memory, concise bool, conciseMax int) int {
	text := m.Content
	if concise {
		text, _ = render.Concise(m.Content, m.Summary, conciseMax)
	}
	return render.ApproxTokens(text) + render.ItemOverheadTokens
}

// applyRecallBudget trims ranked results to in.MaxTokens: items fill in final
// rank order until the next would exceed the budget, and the whole tail is
// dropped from there. The FIRST result always ships even when it alone
// exceeds the budget — a non-empty recall never becomes empty by budget.
// Returns the surviving prefix and the omitted count, also reporting the
// count through the in.Omitted out-param when wired (kept here, not at the
// call sites, so Recall pays one call instead of branch-per-site — it sits
// at its cyclomatic limit). MaxTokens <= 0 is unbounded (no trim, omitted 0).
//
// With budget packing on (WithBudgetPacking) an item that does not fit is not
// the end: see packRecallBudget.
func (s *Service) applyRecallBudget(in RecallInput, results []store.Scored) ([]store.Scored, int) {
	omitted := 0
	if s.budgetPacking && in.MaxTokens > 0 && len(results) > 0 {
		kept := packRecallBudget(in, results)
		results, omitted = kept, len(results)-len(kept)
	} else if in.MaxTokens > 0 && len(results) > 0 {
		used := 0
		kept := 0
		for i, r := range results {
			cost := budgetItemCost(r.Memory, in.EstimateConcise, render.SearchMax)
			if i > 0 && used+cost > in.MaxTokens {
				break
			}
			used += cost
			kept++
		}
		results, omitted = results[:kept], len(results)-kept
	}
	if in.Omitted != nil {
		*in.Omitted = omitted
	}
	return results, omitted
}

// packRecallBudget fills in.MaxTokens in rank order without stopping at the
// first item that overflows. An item that does not fit whole is tried in a
// shorter form (shorterForms) and ships as that, marked through Scored.Excerpt;
// if no form fits it is skipped and the items ranked after it still get their
// turn, so one long memory near the top no longer empties the rest of the
// budget. Kept items stay in rank order.
//
// A non-empty recall still never becomes empty: when nothing fits at all, the
// top result ships alone in its shortest form, over budget.
func packRecallBudget(in RecallInput, results []store.Scored) []store.Scored {
	kept := make([]store.Scored, 0, len(results))
	used := 0
	for _, r := range results {
		cost := budgetItemCost(r.Memory, in.EstimateConcise, render.SearchMax)
		if used+cost > in.MaxTokens {
			fits := false
			for _, text := range shorterForms(r, in.EstimateConcise) {
				if c := render.ApproxTokens(text) + render.ItemOverheadTokens; c < cost && used+c <= in.MaxTokens {
					r.Excerpt, cost, fits = text, c, true
					break
				}
			}
			if !fits {
				continue
			}
		}
		used += cost
		kept = append(kept, r)
	}
	if len(kept) == 0 {
		top := results[0]
		best := budgetItemCost(top.Memory, in.EstimateConcise, render.SearchMax)
		for _, text := range shorterForms(top, in.EstimateConcise) {
			if c := render.ApproxTokens(text) + render.ItemOverheadTokens; c < best {
				top.Excerpt, best = text, c
			}
		}
		kept = append(kept, top)
	}
	return kept
}

// shorterForms lists the texts a result can ship as when its priced form does
// not fit, in the order to try them: the concise projection (the summary, else
// a boundary cut) when the response would otherwise carry the full content,
// then the chunk that matched the query. With concise set the concise
// projection is what was already priced, so only the chunk, cut to the same
// cap, is left.
func shorterForms(r store.Scored, concise bool) []string {
	var forms []string
	if !concise {
		if text, _ := render.Concise(r.Memory.Content, r.Memory.Summary, render.SearchMax); text != r.Memory.Content {
			forms = append(forms, text)
		}
	}
	if r.MatchedChunk != "" {
		chunk := r.MatchedChunk
		if concise {
			chunk, _ = render.Concise(chunk, "", render.SearchMax)
		}
		forms = append(forms, chunk)
	}
	return forms
}

// applyBriefingBudget trims a built briefing to maxTokens, filling WHOLE
// items in section order pinned → facts → procedures → recent — fill order
// IS priority order, so pinned fills first and recent starves first — and
// never splitting an item. The first item overall always ships (the search
// budget's non-empty guarantee, applied to the briefing). Returns the total
// number of items dropped across sections. The child rollup is neither
// counted nor trimmed: the budget covers the briefing's own sections, and
// the rollup is already bounded by its own caps. maxTokens <= 0 is
// unbounded. Applied BEFORE logBriefingEvent so the activity log records
// what was actually served.
func applyBriefingBudget(b *Briefing, maxTokens int, concise bool) int {
	if maxTokens <= 0 {
		return 0
	}
	used := 0
	keptAny := false
	exhausted := false
	omitted := 0
	fill := func(sec []*memory.Memory) []*memory.Memory {
		if exhausted {
			omitted += len(sec)
			return nil
		}
		for i, m := range sec {
			cost := budgetItemCost(m, concise, render.BriefingMax)
			if keptAny && used+cost > maxTokens {
				exhausted = true
				omitted += len(sec) - i
				return sec[:i]
			}
			used += cost
			keptAny = true
		}
		return sec
	}
	// b.Handoffs is deliberately not filled: a pointer is one line naming an id
	// to fetch, and starving it would hide the existence of the prompt a
	// previous session wrote for this one — the one item whose absence a fresh
	// session cannot detect.
	b.Pinned = fill(b.Pinned)
	b.Facts = fill(b.Facts)
	b.Procedures = fill(b.Procedures)
	b.Recent = fill(b.Recent)
	return omitted
}
