// Validates docs/examples/correcting-a-memory.md.
//
// One fact through the correction tools over the REST API, with no LLM: it is
// saved with a code citation, edited (the old text becomes revision 1),
// reverted (the revert is itself a revision), marked invalid with a reason
// (kept, closed, hidden from recall), confirmed again (back in recall, with a
// confirmation date), edited again (the date no longer shows) and reverted to
// the confirmed text (the date shows again), and the first revert is itself
// reverted. The refusals the doc names are pinned too. Every response field the doc quotes is asserted here.
package rest_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestExampleCorrectingAMemory(t *testing.T) {
	h := newServer(t)
	const ns = "acme/phoenix"
	const original = "The queue backend is Postgres with SKIP LOCKED, not Redis."
	const edited = "The queue backend is Postgres with SKIP LOCKED, not Redis. Decided 2026-03."
	const reedited = "The queue backend is Postgres with SKIP LOCKED. Redis was dropped in 2026-03."
	const query = "queue backend Postgres"

	// State shared across the ordered stages.
	var id string
	var confirmedAt string

	type citation struct {
		Path      string `json:"path"`
		LineStart int    `json:"line_start"`
		LineEnd   int    `json:"line_end"`
		Symbol    string `json:"symbol"`
		Quote     string `json:"quote"`
	}
	type revision struct {
		Seq     int64  `json:"seq"`
		Content string `json:"content"`
		Cause   string `json:"cause"`
	}

	// memoryFields decodes a memory body twice: once into the fields the doc
	// quotes, once into a raw map so an absent key can be told from an empty
	// one.
	type memoryView struct {
		ID          string     `json:"id"`
		Content     string     `json:"content"`
		Authorship  string     `json:"authorship"`
		Citations   []citation `json:"citations"`
		Validation  string     `json:"validation"`
		ValidatedAt string     `json:"validated_at"`
		ValidTo     string     `json:"valid_to"`
	}
	decodeMemory := func(t *testing.T, body []byte) (memoryView, map[string]json.RawMessage) {
		t.Helper()
		var m memoryView
		if err := json.Unmarshal(body, &m); err != nil {
			t.Fatalf("decode memory: %v (%s)", err, body)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(body, &raw); err != nil {
			t.Fatalf("decode memory keys: %v (%s)", err, body)
		}
		return m, raw
	}
	get := func(t *testing.T) (memoryView, map[string]json.RawMessage) {
		t.Helper()
		rec := do(t, h, http.MethodGet, "/v1/memories/"+id, ns, apiKey, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("get: want 200, got %d (%s)", rec.Code, rec.Body)
		}
		return decodeMemory(t, rec.Body.Bytes())
	}
	history := func(t *testing.T) []revision {
		t.Helper()
		rec := do(t, h, http.MethodGet, "/v1/memories/"+id+"/history", ns, apiKey, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("history: want 200, got %d (%s)", rec.Code, rec.Body)
		}
		var hist struct {
			Revisions []revision `json:"revisions"`
		}
		mustJSON(t, rec, &hist)
		return hist.Revisions
	}
	recalled := func(t *testing.T) bool {
		t.Helper()
		rec := do(t, h, http.MethodPost, "/v1/search", ns, apiKey, map[string]any{"query": query})
		if rec.Code != http.StatusOK {
			t.Fatalf("search: want 200, got %d (%s)", rec.Code, rec.Body)
		}
		var found struct {
			Results []struct {
				Memory struct {
					ID string `json:"id"`
				} `json:"memory"`
			} `json:"results"`
		}
		mustJSON(t, rec, &found)
		for _, r := range found.Results {
			if r.Memory.ID == id {
				return true
			}
		}
		return false
	}

	t.Run("1 save a fact with a citation", func(t *testing.T) {
		rec := do(t, h, http.MethodPost, "/v1/memories", ns, apiKey, map[string]any{
			"content": original,
			"tier":    "semantic",
			"citations": []map[string]any{{
				"path": "internal/queue/queue.go", "line_start": 41, "line_end": 58,
				"symbol": "Claim", "quote": "FOR UPDATE SKIP LOCKED",
			}},
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("remember: want 201, got %d (%s)", rec.Code, rec.Body)
		}
		m, raw := decodeMemory(t, rec.Body.Bytes())
		if m.ID == "" {
			t.Fatal("201 response must carry the new memory's id")
		}
		id = m.ID
		if m.Authorship != "agent" {
			t.Fatalf("authorship = %q, want %q", m.Authorship, "agent")
		}
		if m.Content != original {
			t.Fatalf("content = %q, want the original", m.Content)
		}
		want := citation{Path: "internal/queue/queue.go", LineStart: 41, LineEnd: 58, Symbol: "Claim", Quote: "FOR UPDATE SKIP LOCKED"}
		if len(m.Citations) != 1 || m.Citations[0] != want {
			t.Fatalf("citations = %+v, want [%+v]", m.Citations, want)
		}
		for _, k := range []string{"validation", "validated_at"} {
			if _, ok := raw[k]; ok {
				t.Fatalf("a never-validated memory must omit %q: %s", k, rec.Body)
			}
		}
	})

	t.Run("2 a citation path with .. is refused", func(t *testing.T) {
		rec := do(t, h, http.MethodPost, "/v1/memories", ns, apiKey, map[string]any{
			"content":   original,
			"tier":      "semantic",
			"citations": []map[string]any{{"path": "../etc/passwd"}},
		})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("citation with ..: want 400, got %d (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("3 edit it, and see the revision", func(t *testing.T) {
		rec := do(t, h, http.MethodPatch, "/v1/memories/"+id, ns, apiKey, map[string]any{"content": edited})
		if rec.Code != http.StatusOK {
			t.Fatalf("update: want 200, got %d (%s)", rec.Code, rec.Body)
		}
		if m, _ := decodeMemory(t, rec.Body.Bytes()); m.Content != edited {
			t.Fatalf("update content = %q, want the edited text", m.Content)
		}
		revs := history(t)
		if len(revs) != 1 {
			t.Fatalf("revisions = %+v, want 1", revs)
		}
		if revs[0].Seq != 1 || revs[0].Content != original || revs[0].Cause != "update" {
			t.Fatalf("revisions[0] = %+v, want seq 1, the original text, cause update", revs[0])
		}
	})

	t.Run("4 revert the edit", func(t *testing.T) {
		rec := do(t, h, http.MethodPost, "/v1/memories/"+id+"/revert", ns, apiKey, map[string]any{"revision": 1})
		if rec.Code != http.StatusOK {
			t.Fatalf("revert: want 200, got %d (%s)", rec.Code, rec.Body)
		}
		m, raw := decodeMemory(t, rec.Body.Bytes())
		if m.Content != original {
			t.Fatalf("revert content = %q, want the original", m.Content)
		}
		for _, k := range []string{"validation", "validated_at"} {
			if _, ok := raw[k]; ok {
				t.Fatalf("a revert gives no verdict, so %q stays absent: %s", k, rec.Body)
			}
		}
		if g, _ := get(t); g.Content != original {
			t.Fatalf("get after revert: content = %q, want the original", g.Content)
		}
		revs := history(t)
		if len(revs) != 2 {
			t.Fatalf("revisions = %+v, want 2", revs)
		}
		if revs[0].Seq != 2 || revs[0].Content != edited || revs[0].Cause != "revert" {
			t.Fatalf("revisions[0] = %+v, want seq 2, the edited text, cause revert", revs[0])
		}
		if revs[1].Seq != 1 || revs[1].Content != original || revs[1].Cause != "update" {
			t.Fatalf("revisions[1] = %+v, want seq 1 unchanged", revs[1])
		}
	})

	t.Run("5 mark it invalid", func(t *testing.T) {
		rec := do(t, h, http.MethodPost, "/v1/memories/"+id+"/validate", ns, apiKey, map[string]any{
			"verdict": "invalid", "reason": "outdated",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("validate invalid: want 200, got %d (%s)", rec.Code, rec.Body)
		}
		m, raw := decodeMemory(t, rec.Body.Bytes())
		if m.Validation != "invalid" {
			t.Fatalf("validation = %q, want invalid", m.Validation)
		}
		if _, ok := raw["valid_to"]; !ok {
			t.Fatalf("an invalid memory must carry valid_to: %s", rec.Body)
		}
		if recalled(t) {
			t.Fatal("an invalid memory must not be recalled")
		}
		// Kept, not deleted.
		if g, _ := get(t); g.ID != id || g.Validation != "invalid" {
			t.Fatalf("get after invalid = %+v, want the memory, still invalid", g)
		}
	})

	t.Run("6 a verdict needs the right reason", func(t *testing.T) {
		for _, body := range []map[string]any{
			{"verdict": "invalid", "reason": "because"},
			{"verdict": "invalid"},
			{"verdict": "confirmed", "reason": "refuted"},
		} {
			rec := do(t, h, http.MethodPost, "/v1/memories/"+id+"/validate", ns, apiKey, body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("validate %v: want 400, got %d (%s)", body, rec.Code, rec.Body)
			}
		}
		if g, _ := get(t); g.Validation != "invalid" {
			t.Fatalf("validation after refusals = %q, want invalid", g.Validation)
		}
	})

	t.Run("7 confirm it again", func(t *testing.T) {
		rec := do(t, h, http.MethodPost, "/v1/memories/"+id+"/validate", ns, apiKey, map[string]any{
			"verdict": "confirmed",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("validate confirmed: want 200, got %d (%s)", rec.Code, rec.Body)
		}
		m, raw := decodeMemory(t, rec.Body.Bytes())
		if m.Validation != "confirmed" {
			t.Fatalf("validation = %q, want confirmed", m.Validation)
		}
		if m.ValidatedAt == "" {
			t.Fatalf("a confirmed memory must carry validated_at: %s", rec.Body)
		}
		confirmedAt = m.ValidatedAt
		if _, ok := raw["valid_to"]; ok {
			t.Fatalf("a confirmed memory must not carry valid_to: %s", rec.Body)
		}
		g, graw := get(t)
		if g.Validation != "confirmed" || g.ValidatedAt != confirmedAt {
			t.Fatalf("get after confirm = %+v, want confirmed at %s", g, confirmedAt)
		}
		if _, ok := graw["valid_to"]; ok {
			t.Fatalf("get after confirm must not carry valid_to: %v", g)
		}
		if !recalled(t) {
			t.Fatal("a confirmed memory must be recalled again")
		}
	})

	t.Run("8 edit again: the confirmation no longer shows", func(t *testing.T) {
		rec := do(t, h, http.MethodPatch, "/v1/memories/"+id, ns, apiKey, map[string]any{"content": reedited})
		if rec.Code != http.StatusOK {
			t.Fatalf("update: want 200, got %d (%s)", rec.Code, rec.Body)
		}
		g, raw := get(t)
		if g.Content != reedited {
			t.Fatalf("content = %q, want the re-edited text", g.Content)
		}
		if g.Validation != "confirmed" {
			t.Fatalf("validation = %q, want confirmed (the verdict is kept)", g.Validation)
		}
		if _, ok := raw["validated_at"]; ok {
			t.Fatalf("validated_at must be absent once the confirmed text changed: %v", g)
		}
		revs := history(t)
		if len(revs) != 3 {
			t.Fatalf("revisions = %+v, want 3", revs)
		}
		if revs[0].Seq != 3 || revs[0].Content != original || revs[0].Cause != "update" {
			t.Fatalf("revisions[0] = %+v, want seq 3, the original text, cause update", revs[0])
		}
	})

	t.Run("9 revert to the confirmed text: the confirmation shows again", func(t *testing.T) {
		rec := do(t, h, http.MethodPost, "/v1/memories/"+id+"/revert", ns, apiKey, map[string]any{"revision": 3})
		if rec.Code != http.StatusOK {
			t.Fatalf("revert: want 200, got %d (%s)", rec.Code, rec.Body)
		}
		m, _ := decodeMemory(t, rec.Body.Bytes())
		if m.Content != original || m.Validation != "confirmed" || m.ValidatedAt != confirmedAt {
			t.Fatalf("revert body = %+v, want the original text, confirmed at %s", m, confirmedAt)
		}
		g, _ := get(t)
		if g.Content != original {
			t.Fatalf("content = %q, want the original", g.Content)
		}
		if g.ValidatedAt != confirmedAt {
			t.Fatalf("validated_at = %q, want the original confirmation %q", g.ValidatedAt, confirmedAt)
		}
	})

	t.Run("10 a revert can itself be reverted", func(t *testing.T) {
		// Revision 2 holds the text the first revert replaced.
		rec := do(t, h, http.MethodPost, "/v1/memories/"+id+"/revert", ns, apiKey, map[string]any{"revision": 2})
		if rec.Code != http.StatusOK {
			t.Fatalf("revert the revert: want 200, got %d (%s)", rec.Code, rec.Body)
		}
		if g, _ := get(t); g.Content != edited {
			t.Fatalf("content after reverting the revert = %q, want %q", g.Content, edited)
		}
	})

	t.Run("11 unknown ids and revisions are 404", func(t *testing.T) {
		for _, c := range []struct {
			path string
			body map[string]any
		}{
			{"/v1/memories/nope/validate", map[string]any{"verdict": "confirmed"}},
			{"/v1/memories/nope/revert", map[string]any{"revision": 1}},
			{"/v1/memories/" + id + "/revert", map[string]any{"revision": 99}},
		} {
			rec := do(t, h, http.MethodPost, c.path, ns, apiKey, c.body)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("POST %s %v: want 404, got %d (%s)", c.path, c.body, rec.Code, rec.Body)
			}
		}
	})
}
