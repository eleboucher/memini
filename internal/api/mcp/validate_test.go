package mcp_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestValidateTool(t *testing.T) {
	cs := connect(t)
	ctx := context.Background()
	call := func(name string, args map[string]any) *mcpsdk.CallToolResult {
		res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}
	call("memory_remember", map[string]any{
		"id": "v-1", "content": "the deploy pipeline runs on forgejo", "tier": "semantic",
		"citations": []map[string]any{{"path": ".forgejo/workflows/ci.yaml", "quote": "runs-on: docker"}},
	})
	var item struct {
		Validation  string           `json:"validation"`
		ValidatedAt string           `json:"validated_at"`
		ValidTo     string           `json:"valid_to"`
		Citations   []map[string]any `json:"citations"`
	}
	structured(t, call("memory_validate", map[string]any{"id": "v-1", "verdict": "confirmed"}), &item)
	if item.Validation != "confirmed" || item.ValidatedAt == "" || len(item.Citations) != 1 {
		t.Fatalf("confirm: %+v", item)
	}
	structured(t, call("memory_validate", map[string]any{"id": "v-1", "verdict": "invalid", "reason": "refuted"}), &item)
	if item.Validation != "invalid" || item.ValidTo == "" {
		t.Fatalf("invalid: %+v", item)
	}
	var rr struct {
		Results []struct {
			ID string `json:"id"`
		} `json:"results"`
	}
	structured(t, call("memory_recall", map[string]any{"query": "deploy pipeline forgejo"}), &rr)
	if len(rr.Results) != 0 {
		t.Errorf("invalid memory still recalled")
	}
	if res := call("memory_validate", map[string]any{"id": "v-1", "verdict": "invalid"}); !res.IsError {
		t.Errorf("invalid without reason must be a tool error")
	}
	if res := call("memory_remember", map[string]any{
		"id": "v-1", "content": "the deploy pipeline runs on forgejo", "tier": "semantic", "valid_to": "2030-01-01T00:00:00Z",
	}); !res.IsError {
		t.Errorf("valid_to on an invalid memory must be a tool error")
	}
	if res := call("memory_update", map[string]any{"id": "v-1", "citations": []any{}}); res.IsError {
		t.Errorf("clearing citations: %+v", res.Content)
	}
	var cleared struct {
		Citations []map[string]any `json:"citations"`
	}
	structured(t, call("memory_get", map[string]any{"id": "v-1"}), &cleared)
	if len(cleared.Citations) != 0 {
		t.Errorf("citations not cleared: %+v", cleared.Citations)
	}

	// An [m:…] handle's 8 hex chars address the memory, as they do for memory_get.
	const full = "cafef00d-aaaa-4000-8000-000000000001"
	call("memory_remember", map[string]any{"id": full, "content": "the linter is golangci-lint", "tier": "semantic"})
	var byPrefix struct {
		ID         string `json:"id"`
		Validation string `json:"validation"`
	}
	structured(t, call("memory_validate", map[string]any{"id": "cafef00d", "verdict": "confirmed"}), &byPrefix)
	if byPrefix.ID != full || byPrefix.Validation != "confirmed" {
		t.Errorf("prefix: %+v", byPrefix)
	}
	if res := call("memory_validate", map[string]any{"id": "0badf00d", "verdict": "confirmed"}); !res.IsError {
		t.Errorf("an unknown prefix must be a tool error")
	}
}

// TestValidationOnRecallAndNoHash: recall carries the verdict in both formats
// and the citations only in detailed; no tool result ever carries the stored
// verdict hash.
func TestValidationOnRecallAndNoHash(t *testing.T) {
	cs := connect(t)
	ctx := context.Background()
	call := func(name string, args map[string]any) *mcpsdk.CallToolResult {
		res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError {
			t.Fatalf("%s: tool error %+v", name, res.Content)
		}
		return res
	}
	call("memory_remember", map[string]any{
		"id": "h-1", "content": "the message queue is nats", "tier": "semantic",
		"citations": []map[string]any{{"path": "deploy/nats.yaml"}},
	})
	results := map[string]*mcpsdk.CallToolResult{
		"validate": call("memory_validate", map[string]any{"id": "h-1", "verdict": "confirmed"}),
		"get":      call("memory_get", map[string]any{"id": "h-1"}),
		"list":     call("memory_list", map[string]any{}),
		"history":  call("memory_history", map[string]any{"id": "h-1"}),
		"update":   call("memory_update", map[string]any{"id": "h-1", "tags": []string{"infra"}}),
		"detailed": call("memory_recall", map[string]any{"query": "message queue nats"}),
		"concise":  call("memory_recall", map[string]any{"query": "message queue nats", "response_format": "concise"}),
		"briefing": call("memory_briefing", map[string]any{}),
	}
	for name, res := range results {
		b, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		if strings.Contains(string(b), "validated_hash") {
			t.Errorf("%s: validated_hash on the wire: %s", name, b)
		}
	}
	type hit struct {
		Validation  string           `json:"validation"`
		ValidatedAt string           `json:"validated_at"`
		Citations   []map[string]any `json:"citations"`
	}
	var detailed, concise struct {
		Results []hit `json:"results"`
	}
	structured(t, results["detailed"], &detailed)
	structured(t, results["concise"], &concise)
	if len(detailed.Results) != 1 || len(concise.Results) != 1 {
		t.Fatalf("recall: detailed=%d concise=%d results", len(detailed.Results), len(concise.Results))
	}
	if d := detailed.Results[0]; d.Validation != "confirmed" || d.ValidatedAt == "" || len(d.Citations) != 1 {
		t.Errorf("detailed recall item: %+v", d)
	}
	if c := concise.Results[0]; c.Validation != "confirmed" || c.ValidatedAt == "" || len(c.Citations) != 0 {
		t.Errorf("concise recall item: %+v", c)
	}
}
