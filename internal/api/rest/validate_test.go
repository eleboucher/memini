package rest_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidateMemoryRoute(t *testing.T) {
	h := newServer(t)
	const id = "cafef00d-aaaa-4000-8000-000000000001"
	seedMemory(t, h, map[string]any{
		"id": id, "content": "the primary datastore is Postgres", "tier": "semantic",
		"citations": []map[string]any{{"path": "internal/store/postgres/store.go", "symbol": "Open"}},
	})
	post := func(body map[string]any) *httptest.ResponseRecorder {
		return do(t, h, http.MethodPost, "/v1/memories/"+id+"/validate", updateNS, apiKey, body)
	}
	var m map[string]any

	// The hooks search in concise format and need the citations there.
	rec := do(t, h, http.MethodPost, "/v1/search", updateNS, apiKey,
		map[string]any{"query": "primary datastore", "response_format": "concise"})
	var found struct {
		Results []struct {
			Memory map[string]any `json:"memory"`
		} `json:"results"`
	}
	mustJSON(t, rec, &found)
	if len(found.Results) != 1 {
		t.Fatalf("seeded memory not recalled: %s", rec.Body)
	}
	if cs, _ := found.Results[0].Memory["citations"].([]any); len(cs) != 1 {
		t.Errorf("concise search result has no citations: %v", found.Results[0].Memory)
	}

	rec = post(map[string]any{"verdict": "confirmed"})
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	mustJSON(t, rec, &m)
	if m["validation"] != "confirmed" || m["validated_at"] == nil {
		t.Errorf("confirm body: %v", m)
	}
	if cs, _ := m["citations"].([]any); len(cs) != 1 {
		t.Errorf("citations not returned: %v", m["citations"])
	}
	if strings.Contains(rec.Body.String(), "validated_hash") {
		t.Errorf("validated_hash must not be on the wire: %s", rec.Body)
	}
	confirmedAt := m["validated_at"]

	// Editing the content hides the date but keeps the state; the PATCH response says so too.
	rec = patchMemory(t, h, id, map[string]any{"content": "the primary datastore is MySQL"})
	m = map[string]any{}
	mustJSON(t, rec, &m)
	if _, shown := m["validated_at"]; shown || m["validation"] != "confirmed" {
		t.Errorf("PATCH response after edit: validation=%v validated_at shown=%v", m["validation"], shown)
	}
	rec = do(t, h, http.MethodGet, "/v1/memories/"+id, updateNS, apiKey, nil)
	m = map[string]any{}
	mustJSON(t, rec, &m)
	if _, shown := m["validated_at"]; shown || m["validation"] != "confirmed" {
		t.Errorf("after edit: validation=%v validated_at shown=%v", m["validation"], shown)
	}
	// Restoring the confirmed text shows the same date again.
	patchMemory(t, h, id, map[string]any{"content": "the primary datastore is Postgres"})
	rec = do(t, h, http.MethodGet, "/v1/memories/"+id, updateNS, apiKey, nil)
	m = map[string]any{}
	mustJSON(t, rec, &m)
	if m["validated_at"] != confirmedAt {
		t.Errorf("after restoring the text: validated_at=%v, want %v", m["validated_at"], confirmedAt)
	}
	if strings.Contains(rec.Body.String(), "validated_hash") {
		t.Errorf("validated_hash must not be on the wire: %s", rec.Body)
	}
	patchMemory(t, h, id, map[string]any{"content": "the primary datastore is MySQL"})

	// A unique 8-hex prefix addresses the memory; the response carries the full id.
	rec = do(t, h, http.MethodPost, "/v1/memories/cafef00d/validate", updateNS, apiKey, map[string]any{"verdict": "confirmed"})
	m = map[string]any{}
	mustJSON(t, rec, &m)
	if rec.Code != http.StatusOK || m["id"] != id {
		t.Errorf("prefix: %d id=%v", rec.Code, m["id"])
	}
	// An ambiguous prefix is a 409 and changes neither memory.
	seedMemory(t, h, map[string]any{"id": "deadbeef-1111-4000-8000-000000000001", "content": "the linter is golangci-lint", "tier": "semantic"})
	seedMemory(t, h, map[string]any{"id": "deadbeef-2222-4000-8000-000000000002", "content": "releases are tagged from the main branch", "tier": "semantic"})
	rec = do(t, h, http.MethodPost, "/v1/memories/deadbeef/validate", updateNS, apiKey, map[string]any{"verdict": "invalid", "reason": "refuted"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "deadbeef-2222-4000-8000-000000000002") {
		t.Errorf("ambiguous prefix: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, http.MethodGet, "/v1/memories/deadbeef-1111-4000-8000-000000000001", updateNS, apiKey, nil)
	m = map[string]any{}
	mustJSON(t, rec, &m)
	if m["validation"] != nil || m["valid_to"] != nil {
		t.Errorf("ambiguous prefix wrote a verdict: %v", m)
	}

	rec = post(map[string]any{"verdict": "invalid", "reason": "outdated", "evidence": "config.go reads MYSQL_DSN"})
	m = map[string]any{}
	mustJSON(t, rec, &m)
	if rec.Code != http.StatusOK || m["validation"] != "invalid" || m["valid_to"] == nil {
		t.Errorf("invalid: %d %v", rec.Code, m)
	}
	rec = do(t, h, http.MethodPost, "/v1/search", updateNS, apiKey, map[string]any{"query": "primary datastore"})
	found.Results = nil
	mustJSON(t, rec, &found)
	for _, r := range found.Results { // the two other seeded memories may match; the invalid one must not
		if r.Memory["id"] == id {
			t.Errorf("invalid memory still recalled")
		}
	}

	// A deliberate valid_to on the invalid row is refused; an edit that leaves valid_to alone is not.
	rec = do(t, h, http.MethodPost, "/v1/memories", updateNS, apiKey, map[string]any{
		"id": id, "content": "the primary datastore is MySQL", "tier": "semantic", "valid_to": "2030-01-01T00:00:00Z",
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "memory_validate") {
		t.Errorf("valid_to on an invalid memory: %d %s", rec.Code, rec.Body)
	}
	rec = patchMemory(t, h, id, map[string]any{"tags": []string{"reviewed"}})
	m = map[string]any{}
	mustJSON(t, rec, &m)
	if rec.Code != http.StatusOK || m["validation"] != "invalid" || m["valid_to"] == nil {
		t.Errorf("tags-only PATCH of an invalid memory: %d %v", rec.Code, m)
	}

	for name, body := range map[string]map[string]any{
		"missing reason":    {"verdict": "invalid"},
		"unknown verdict":   {"verdict": "maybe"},
		"reason on confirm": {"verdict": "confirmed", "reason": "refuted"},
	} {
		if rec := post(body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, rec.Code)
		}
	}
	if rec := do(t, h, http.MethodPost, "/v1/memories/nope/validate", updateNS, apiKey, map[string]any{"verdict": "confirmed"}); rec.Code != http.StatusNotFound {
		t.Errorf("missing id: %d", rec.Code)
	}
	if rec := do(t, h, http.MethodPost, "/v1/memories", updateNS, apiKey, map[string]any{
		"content": "a durable fact with a bad citation", "tier": "semantic",
		"citations": []map[string]any{{"path": "../x"}},
	}); rec.Code != http.StatusBadRequest {
		t.Errorf("bad citation: %d, want 400", rec.Code)
	}
}

// TestValidatedHashNeverOnTheWire: every REST surface that renders a Memory
// keeps the stored verdict hash to itself.
func TestValidatedHashNeverOnTheWire(t *testing.T) {
	h := newServer(t)
	const id = "feedface-aaaa-4000-8000-000000000001"
	seedMemory(t, h, map[string]any{"id": id, "content": "the cache is redis", "tier": "semantic"})
	if rec := do(t, h, http.MethodPost, "/v1/memories/"+id+"/validate", updateNS, apiKey,
		map[string]any{"verdict": "confirmed"}); rec.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"get":      do(t, h, http.MethodGet, "/v1/memories/"+id, updateNS, apiKey, nil),
		"list":     do(t, h, http.MethodGet, "/v1/memories", updateNS, apiKey, nil),
		"history":  do(t, h, http.MethodGet, "/v1/memories/"+id+"/history", updateNS, apiKey, nil),
		"search":   do(t, h, http.MethodPost, "/v1/search", updateNS, apiKey, map[string]any{"query": "cache"}),
		"briefing": do(t, h, http.MethodGet, "/v1/namespaces/briefing", updateNS, apiKey, nil),
		"patch":    patchMemory(t, h, id, map[string]any{"tags": []string{"infra"}}),
		"remember": do(t, h, http.MethodPost, "/v1/memories", updateNS, apiKey,
			map[string]any{"id": id, "content": "the cache is redis", "tier": "semantic"}),
	} {
		if rec.Code >= 300 {
			t.Errorf("%s: status %d %s", name, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "validated_hash") {
			t.Errorf("%s: validated_hash on the wire: %s", name, rec.Body)
		}
	}
}
