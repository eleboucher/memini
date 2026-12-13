package mcp_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	meminimcp "github.com/eleboucher/memini/internal/api/mcp"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/service"
)

// seedFacts stores n distinct semantic facts, each about 40 words.
func seedFacts(t *testing.T, cs *mcpsdk.ClientSession, n int) {
	t.Helper()
	for i := range n {
		var out struct {
			ID string `json:"id"`
		}
		structured(t, callTool(t, cs, "memory_remember", map[string]any{
			"content": fmt.Sprintf("Service number %d listens on port %d. ", i, 9000+i) +
				strings.Repeat(fmt.Sprintf("Its deploy runbook is chapter %d of the operations guide. ", i), 4),
			"tier": "semantic",
		}), &out)
		if out.ID == "" {
			t.Fatalf("fact %d was not stored", i)
		}
	}
}

// seedHistory writes n successive handoffs into one slot, which leaves a
// supersession chain n long, and returns the id of the live one.
func seedHistory(t *testing.T, svc *service.Service, cs *mcpsdk.ClientSession, n int) string {
	t.Helper()
	var id string
	for i := range n {
		id = saveHandoff(t, cs, fmt.Sprintf("plan version %d", i))
		svc.WaitBackground() // the supersede runs after the write returns
	}
	return id
}

type listOut struct {
	Memories []struct {
		ID               string `json:"id"`
		Content          string `json:"content"`
		ContentTruncated bool   `json:"content_truncated"`
	} `json:"memories"`
	Omitted int    `json:"omitted"`
	Note    string `json:"note"`
}

type recallOut struct {
	Results []struct {
		ID      string `json:"id"`
		Content string `json:"content"`
	} `json:"results"`
	Omitted int `json:"omitted"`
}

type briefingOut struct {
	Facts []struct {
		ID               string `json:"id"`
		Content          string `json:"content"`
		ContentTruncated bool   `json:"content_truncated"`
	} `json:"facts"`
	Omitted int `json:"omitted"`
}

// textIsStructuredJSON asserts the result's text content is the JSON
// serialization of its structured content, which is what the SDK emits when a
// handler supplies no content of its own.
func textIsStructuredJSON(t *testing.T, res *mcpsdk.CallToolResult) {
	t.Helper()
	if len(res.Content) != 1 {
		t.Fatalf("content blocks = %d, want 1", len(res.Content))
	}
	var fromText, fromStructured any
	if err := json.Unmarshal([]byte(resultText(res)), &fromText); err != nil {
		t.Fatalf("text content is not JSON: %v\n%s", err, resultText(res))
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	if err := json.Unmarshal(raw, &fromStructured); err != nil {
		t.Fatalf("decode structured content: %v", err)
	}
	if !reflect.DeepEqual(fromText, fromStructured) {
		t.Errorf("text content differs from structured content:\ntext: %s\nstructured: %s", resultText(res), raw)
	}
}

func hasKey(t *testing.T, res *mcpsdk.CallToolResult, key string) bool {
	t.Helper()
	var m map[string]json.RawMessage
	structured(t, res, &m)
	_, ok := m[key]
	return ok
}

// TestMCPOutputUnchangedWithoutSettings pins the default output of a server
// built with no output options: no token budget, no cap on memory_list's limit
// or on memory_history, and text content that is the structured JSON.
func TestMCPOutputUnchangedWithoutSettings(t *testing.T) {
	svc := service.New(openStore(t), embedtest.New(dims))
	cs := connectAs(t, svc, "", "none")
	seedFacts(t, cs, 30)

	res := callTool(t, cs, "memory_recall", map[string]any{"query": "deploy runbook port", "limit": 30})
	var rec recallOut
	structured(t, res, &rec)
	if len(rec.Results) < 20 {
		t.Errorf("recall returned %d results, want the unbudgeted set (>= 20)", len(rec.Results))
	}
	if hasKey(t, res, "omitted") {
		t.Error("recall reports omitted without a budget")
	}
	textIsStructuredJSON(t, res)

	res = callTool(t, cs, "memory_briefing", map[string]any{"per_section": 30})
	var br briefingOut
	structured(t, res, &br)
	if len(br.Facts) != 30 {
		t.Errorf("briefing facts = %d, want 30", len(br.Facts))
	}
	if hasKey(t, res, "omitted") {
		t.Error("briefing reports omitted without a budget")
	}
	textIsStructuredJSON(t, res)

	res = callTool(t, cs, "memory_list", map[string]any{})
	var ls listOut
	structured(t, res, &ls)
	if len(ls.Memories) != 20 {
		t.Errorf("list default = %d, want 20", len(ls.Memories))
	}
	textIsStructuredJSON(t, res)

	res = callTool(t, cs, "memory_list", map[string]any{"limit": 500})
	structured(t, res, &ls)
	if len(ls.Memories) != 30 {
		t.Errorf("list limit=500 returned %d, want all 30: there is no upper bound by default", len(ls.Memories))
	}
	if hasKey(t, res, "omitted") || hasKey(t, res, "note") {
		t.Error("list reports omitted or note without settings")
	}

	id := seedHistory(t, svc, cs, 12)
	res = callTool(t, cs, "memory_history", map[string]any{"id": id})
	structured(t, res, &ls)
	if len(ls.Memories) != 12 {
		t.Errorf("history returned %d versions, want all 12: there is no upper bound by default", len(ls.Memories))
	}
	if hasKey(t, res, "omitted") || hasKey(t, res, "note") {
		t.Error("history reports omitted or note without settings")
	}
	textIsStructuredJSON(t, res)
}

// TestMCPDefaultTokenBudget pins the server default: recall, briefing and list
// drop whole tail items once it is spent, report how many, and always ship the
// first item.
func TestMCPDefaultTokenBudget(t *testing.T) {
	svc := service.New(openStore(t), embedtest.New(dims))
	seedFacts(t, connectAs(t, svc, "", "none"), 30)
	cs := connectAs(t, svc, "", "none", meminimcp.WithDefaultMaxTokens(200))

	var rec recallOut
	structured(t, callTool(t, cs, "memory_recall", map[string]any{"query": "deploy runbook port", "limit": 30}), &rec)
	if len(rec.Results) == 0 || len(rec.Results) > 6 || rec.Omitted == 0 {
		t.Errorf("recall under a 200-token budget: %d results, %d omitted; want a few results and the rest omitted",
			len(rec.Results), rec.Omitted)
	}

	var br briefingOut
	structured(t, callTool(t, cs, "memory_briefing", map[string]any{"per_section": 30}), &br)
	if len(br.Facts) == 0 || len(br.Facts)+br.Omitted != 30 || br.Omitted == 0 {
		t.Errorf("briefing under a 200-token budget: %d facts, %d omitted; want them to add up to 30",
			len(br.Facts), br.Omitted)
	}

	var ls listOut
	structured(t, callTool(t, cs, "memory_list", map[string]any{}), &ls)
	if len(ls.Memories) == 0 || len(ls.Memories)+ls.Omitted != 20 || ls.Omitted == 0 {
		t.Errorf("list under a 200-token budget: %d memories, %d omitted; want them to add up to the default 20",
			len(ls.Memories), ls.Omitted)
	}
	// The page a budget cut short continues at offset + returned.
	var next listOut
	structured(t, callTool(t, cs, "memory_list", map[string]any{"offset": len(ls.Memories)}), &next)
	if len(next.Memories) == 0 || next.Memories[0].ID == ls.Memories[0].ID {
		t.Error("paging past a budget-trimmed page returned nothing new")
	}

	tiny := connectAs(t, svc, "", "none", meminimcp.WithDefaultMaxTokens(1))
	structured(t, callTool(t, tiny, "memory_recall", map[string]any{"query": "deploy runbook port"}), &rec)
	structured(t, callTool(t, tiny, "memory_list", map[string]any{}), &ls)
	structured(t, callTool(t, tiny, "memory_briefing", map[string]any{}), &br)
	if len(rec.Results) != 1 || len(ls.Memories) != 1 || len(br.Facts) != 1 {
		t.Errorf("a 1-token budget shipped %d recall, %d list, %d briefing items; want the first of each",
			len(rec.Results), len(ls.Memories), len(br.Facts))
	}
}

// TestMCPMaxTokensArgument pins the per-call budget: it works with no server
// default, and a positive value replaces the server default in either
// direction.
func TestMCPMaxTokensArgument(t *testing.T) {
	svc := service.New(openStore(t), embedtest.New(dims))
	plain := connectAs(t, svc, "", "none")
	seedFacts(t, plain, 30)

	for _, tool := range []string{"memory_recall", "memory_briefing", "memory_list"} {
		args := map[string]any{"query": "deploy runbook port", "limit": 20, "per_section": 20, "max_tokens": 200}
		switch tool {
		case "memory_briefing":
			delete(args, "query")
			delete(args, "limit")
		case "memory_list":
			delete(args, "query")
			delete(args, "per_section")
		default:
			delete(args, "per_section")
		}
		if !hasKey(t, callTool(t, plain, tool, args), "omitted") {
			t.Errorf("%s: max_tokens=200 with no server default dropped nothing", tool)
		}
	}

	budgeted := connectAs(t, svc, "", "none", meminimcp.WithDefaultMaxTokens(200))
	var ls listOut
	structured(t, callTool(t, budgeted, "memory_list", map[string]any{"max_tokens": 100000}), &ls)
	if len(ls.Memories) != 20 || ls.Omitted != 0 {
		t.Errorf("max_tokens above the server default: %d memories, %d omitted; want all 20", len(ls.Memories), ls.Omitted)
	}
	structured(t, callTool(t, budgeted, "memory_list", map[string]any{"max_tokens": 0}), &ls)
	if ls.Omitted == 0 {
		t.Error("max_tokens=0 lifted the server default; want it to mean \"use the default\"")
	}
}

// TestMCPBudgetKeepsHandoffPointer pins that a budget never drops the handoff
// pointer, the one briefing item a fresh session cannot notice is missing.
func TestMCPBudgetKeepsHandoffPointer(t *testing.T) {
	svc := service.New(openStore(t), embedtest.New(dims))
	cs := connectAs(t, svc, "", "none", meminimcp.WithDefaultMaxTokens(1))
	seedFacts(t, cs, 5)
	id := saveHandoff(t, cs, "finish the migration")
	got := briefingHandoffs(t, cs)
	if len(got) != 1 || got[0].ID != id {
		t.Errorf("briefing handoffs under a 1-token budget = %+v, want the pointer", got)
	}
}

// TestMCPConciseBriefingAndList pins response_format=concise on the two tools
// that gained it: long content is cut and flagged, and the default is the full
// content.
func TestMCPConciseBriefingAndList(t *testing.T) {
	svc := service.New(openStore(t), embedtest.New(dims))
	cs := connectAs(t, svc, "", "none")
	long := strings.Repeat("The billing service retries a failed charge three times before it gives up. ", 12)
	callTool(t, cs, "memory_remember", map[string]any{"content": long, "tier": "semantic"})

	var br briefingOut
	structured(t, callTool(t, cs, "memory_briefing", map[string]any{}), &br)
	if len(br.Facts) != 1 || br.Facts[0].Content != strings.TrimSpace(long) && br.Facts[0].Content != long {
		t.Fatalf("default briefing did not return the full content: %+v", br.Facts)
	}
	structured(t, callTool(t, cs, "memory_briefing", map[string]any{"response_format": "concise"}), &br)
	if len(br.Facts) != 1 || len(br.Facts[0].Content) >= len(long)/2 || !br.Facts[0].ContentTruncated {
		t.Errorf("concise briefing: %d bytes, truncated=%v; want a flagged cut",
			len(br.Facts[0].Content), br.Facts[0].ContentTruncated)
	}

	var ls listOut
	structured(t, callTool(t, cs, "memory_list", map[string]any{}), &ls)
	if len(ls.Memories) != 1 || len(ls.Memories[0].Content) < len(long)-2 || ls.Memories[0].ContentTruncated {
		t.Fatalf("default list did not return the full content: %+v", ls.Memories)
	}
	structured(t, callTool(t, cs, "memory_list", map[string]any{"response_format": "concise"}), &ls)
	if len(ls.Memories) != 1 || len(ls.Memories[0].Content) >= len(long)/2 || !ls.Memories[0].ContentTruncated {
		t.Errorf("concise list: %d bytes, truncated=%v; want a flagged cut",
			len(ls.Memories[0].Content), ls.Memories[0].ContentTruncated)
	}
}

// TestMCPListAndHistoryCaps pins the two operator caps: memory_list's limit is
// clamped (the offset still pages through everything) and memory_history
// returns the newest versions, both saying so.
func TestMCPListAndHistoryCaps(t *testing.T) {
	svc := service.New(openStore(t), embedtest.New(dims))
	cs := connectAs(t, svc, "", "none", meminimcp.WithListMaxLimit(8), meminimcp.WithHistoryMax(5))
	seedFacts(t, cs, 30)

	var ls listOut
	structured(t, callTool(t, cs, "memory_list", map[string]any{"limit": 500}), &ls)
	if len(ls.Memories) != 8 || !strings.Contains(ls.Note, "capped at 8") {
		t.Errorf("limit=500 under a cap of 8: %d memories, note %q", len(ls.Memories), ls.Note)
	}
	structured(t, callTool(t, cs, "memory_list", map[string]any{}), &ls)
	if len(ls.Memories) != 8 || ls.Note == "" {
		t.Errorf("default limit under a cap of 8: %d memories, note %q", len(ls.Memories), ls.Note)
	}
	res := callTool(t, cs, "memory_list", map[string]any{"limit": 5})
	structured(t, res, &ls)
	if len(ls.Memories) != 5 || hasKey(t, res, "note") {
		t.Errorf("limit=5 under a cap of 8: %d memories, note present=%v; want 5 and no note",
			len(ls.Memories), hasKey(t, res, "note"))
	}
	seen := map[string]bool{}
	for offset := 0; offset < 30; offset += 8 {
		structured(t, callTool(t, cs, "memory_list", map[string]any{"limit": 500, "offset": offset, "tiers": []string{"semantic"}}), &ls)
		for _, m := range ls.Memories {
			seen[m.ID] = true
		}
	}
	if len(seen) != 30 {
		t.Errorf("paging under the cap reached %d memories, want all 30", len(seen))
	}

	id := seedHistory(t, svc, cs, 12)
	structured(t, callTool(t, cs, "memory_history", map[string]any{"id": id}), &ls)
	if len(ls.Memories) != 5 || ls.Omitted != 7 || !strings.Contains(ls.Note, "newest 5 of 12") {
		t.Errorf("history under a cap of 5: %d versions, %d omitted, note %q", len(ls.Memories), ls.Omitted, ls.Note)
	}
	if got := ls.Memories[len(ls.Memories)-1].ID; got != id {
		t.Errorf("capped history ends at %s, want the live version %s", got, id)
	}
}

// TestRememberDeprecatedParametersStillWork pins that the rarely used
// memory_remember parameters carry a deprecation note and nothing else
// changed: they are still in the schema and still honoured.
func TestRememberDeprecatedParametersStillWork(t *testing.T) {
	svc := service.New(openStore(t), embedtest.New(dims))
	cs := connectAs(t, svc, "", "none")
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var props map[string]struct {
		Description string `json:"description"`
	}
	for _, tool := range tools.Tools {
		if tool.Name != "memory_remember" {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal schema: %v", err)
		}
		var schema struct {
			Properties json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatalf("decode schema: %v", err)
		}
		if err := json.Unmarshal(schema.Properties, &props); err != nil {
			t.Fatalf("decode properties: %v", err)
		}
	}
	for _, name := range []string{"id", "level", "ttl_seconds", "valid_from", "valid_to"} {
		if !strings.HasPrefix(props[name].Description, "Deprecated here") {
			t.Errorf("%s: description %q lacks the deprecation note", name, props[name].Description)
		}
	}
	for _, name := range []string{"content", "tier", "summary", "tags", "metadata", "importance", "confidence", "visibility"} {
		if _, ok := props[name]; !ok || strings.Contains(props[name].Description, "Deprecated") {
			t.Errorf("%s: missing or marked deprecated", name)
		}
	}

	var out struct {
		ID string `json:"id"`
	}
	structured(t, callTool(t, cs, "memory_remember", map[string]any{
		"content": "the staging database was db-stg-1 until March", "tier": "semantic", "level": "explicit",
		"ttl_seconds": -1, "valid_from": "2026-01-01T00:00:00Z", "valid_to": "2026-03-01T00:00:00Z",
	}), &out)
	var got struct {
		Level     string `json:"level"`
		ValidFrom string `json:"valid_from"`
		ValidTo   string `json:"valid_to"`
		ExpiresAt string `json:"expires_at"`
	}
	structured(t, callTool(t, cs, "memory_get", map[string]any{"id": out.ID}), &got)
	if got.Level != "explicit" || got.ValidFrom != "2026-01-01T00:00:00Z" || got.ValidTo != "2026-03-01T00:00:00Z" || got.ExpiresAt != "" {
		t.Errorf("deprecated parameters were not honoured: %+v", got)
	}
	structured(t, callTool(t, cs, "memory_remember", map[string]any{
		"id": out.ID, "content": "the staging database was db-stg-1 until April", "tier": "semantic",
	}), &out)
	var after struct {
		Content string `json:"content"`
	}
	structured(t, callTool(t, cs, "memory_get", map[string]any{"id": out.ID}), &after)
	if !strings.Contains(after.Content, "April") {
		t.Errorf("id upsert was not honoured: content %q", after.Content)
	}
}
