package rest_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestRESTAuthorshipRoundTrip(t *testing.T) {
	h := newServer(t)
	post := func(body map[string]any) (int, map[string]any) {
		rec := do(t, h, http.MethodPost, "/v1/memories", "alice", apiKey, body)
		var m map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		return rec.Code, m
	}
	if code, m := post(map[string]any{"content": "the API listens on port 8080", "tier": "semantic"}); code != http.StatusCreated || m["authorship"] != "agent" {
		t.Fatalf("agent: %d %v", code, m["authorship"])
	}
	// An empty string declares nothing.
	if code, m := post(map[string]any{"content": "the worker pool has eight slots", "tier": "semantic", "authorship": ""}); code != http.StatusCreated || m["authorship"] != "agent" {
		t.Fatalf("empty authorship: %d %v", code, m["authorship"])
	}
	// The body the Stop hook posts for a scraped <memory> block, with a pin added:
	// a declared "captured" is honoured and the automatic-write limits apply.
	code, m := post(map[string]any{"content": "the deploy key lives in vault", "tier": "semantic",
		"tags": []string{"inline-extract", "pinned"}, "importance": 0.9, "authorship": "captured",
		"metadata": map[string]any{"source": "inline_extract", "session_id": "s1"}})
	if code != http.StatusCreated || m["authorship"] != "captured" || m["importance"] != 0.74 || fmt.Sprint(m["tags"]) != "[inline-extract]" {
		t.Fatalf("declared captured: %d %v", code, m)
	}
	// A declaration cannot raise what the server infers.
	if code, m := post(map[string]any{"content": "which cache?\n\nRedis, for the session store and the rate limits.",
		"tier": "episodic", "authorship": "agent", "metadata": map[string]any{"format": "turn"}}); code != http.StatusCreated || m["authorship"] != "captured" {
		t.Fatalf("declared agent on a turn capture: %d %v", code, m["authorship"])
	}
	code, m = post(map[string]any{"content": "which db?\n\nPostgres, for concurrent writes and replication.",
		"tier": "episodic", "tags": []string{"pinned"}, "importance": 0.9, "metadata": map[string]any{"format": "turn"}})
	if code != http.StatusCreated || m["authorship"] != "captured" || m["importance"] != 0.74 || m["tags"] != nil {
		t.Fatalf("captured: %d %v", code, m)
	}
	if code, m := post(map[string]any{"content": "a note from another tool", "tier": "semantic", "authorship": "imported"}); code != http.StatusCreated || m["authorship"] != "imported" {
		t.Fatalf("imported: %d %v", code, m["authorship"])
	}
	if code, _ := post(map[string]any{"content": "x", "authorship": "owner"}); code != http.StatusBadRequest {
		t.Fatalf("invalid authorship: want 400, got %d", code)
	}
}
