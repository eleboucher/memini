package rest_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestRememberReportsNotices pins that a character cap acting on a write is
// reported in the POST /v1/memories response, and that nothing is reported
// when no cap acted or the write was dropped.
func TestRememberReportsNotices(t *testing.T) {
	h := newServer(t)
	post := func(body map[string]any) (int, map[string]any) {
		t.Helper()
		rec := do(t, h, http.MethodPost, "/v1/memories", "alice", apiKey, body)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %q: %v", rec.Body.String(), err)
		}
		return rec.Code, out
	}

	// Over the auto-classify limit with no tier: filed as working, with a notice.
	code, out := post(map[string]any{"content": strings.Repeat("a", 401)})
	if code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", code)
	}
	if out["tier"] != "working" {
		t.Fatalf("tier = %v, want working", out["tier"])
	}
	notices, _ := out["notices"].([]any)
	if len(notices) != 1 {
		t.Fatalf("notices = %v, want exactly one", out["notices"])
	}
	n, _ := notices[0].(map[string]any)
	if n["code"] != "unclassified_working" {
		t.Fatalf("notice code = %v, want unclassified_working", n["code"])
	}
	if msg, _ := n["message"].(string); !strings.Contains(msg, "over the 400-character auto-classify limit") {
		t.Fatalf("notice message = %q", msg)
	}

	// An explicit tier needs no classification: no notices key.
	code, out = post(map[string]any{"content": strings.Repeat("b", 401), "tier": "semantic"})
	if code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", code)
	}
	if _, ok := out["notices"]; ok {
		t.Fatalf("notices present on an explicit-tier write: %v", out["notices"])
	}

	// A dropped write reports no notices.
	code, out = post(map[string]any{
		"content":  `<memini-context project="x">` + strings.Repeat("c", 401) + `</memini-context>`,
		"metadata": map[string]any{"format": "turn"},
	})
	if code != http.StatusOK || out["stored"] != false {
		t.Fatalf("status = %d body = %v, want 200 stored=false", code, out)
	}
	if _, ok := out["notices"]; ok {
		t.Fatalf("notices present on a dropped write: %v", out["notices"])
	}
}
