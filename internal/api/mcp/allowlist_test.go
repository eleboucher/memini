package mcp_test

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

var allowlistKeys = []store.APIKey{
	{Name: "team", Hash: hashOf("tok-team"), Namespaces: []string{"acme/team"}},
	{Name: "bound", Hash: hashOf("tok-bound"), Namespaces: []string{"acme/team"}, HomeNS: "people/alice"},
	{Name: "defaulted", Hash: hashOf("tok-defaulted"), Namespaces: []string{"acme/team"}, DefaultNS: "acme/team/app"},
	{Name: "open", Hash: hashOf("tok-open")},
}

// newAllowlistMCP seeds one durable fact per namespace (ids returned by
// namespace) and a link acme/team/app -> shared/lib.
func newAllowlistMCP(t *testing.T) (http.Handler, map[string]string) {
	t.Helper()
	return newAllowlistMCPStrict(t, false)
}

// newAllowlistMCPStrict is newAllowlistMCP with MEMINI_KEY_NAMESPACES_STRICT
// set to strict.
func newAllowlistMCPStrict(t *testing.T, strict bool) (http.Handler, map[string]string) {
	t.Helper()
	h, svc := newMCPAndServiceStrict(t, allowlistKeys, strict)
	ctx := context.Background()
	ids := map[string]string{}
	for _, ns := range []string{
		"acme", "acme/team", "acme/team/app", "acme/team/app/sub", "acme/other", "acme-evil",
		"other", "default", "people", "people/alice", "people/alice/notes", "people/bob", "shared/lib",
	} {
		m, err := svc.Remember(ctx, service.RememberInput{Namespace: ns, Content: "zebra fact stored in " + ns, Tier: memory.TierSemantic})
		if err != nil || m == nil {
			t.Fatalf("seed %s: %v", ns, err)
		}
		ids[ns] = m.ID
	}
	ls, ok := svc.Store().(store.LinkStore)
	if !ok {
		t.Fatal("store has no links")
	}
	if err := ls.PutLink(ctx, store.NamespaceLink{Src: "acme/team/app", Dst: "shared/lib"}); err != nil {
		t.Fatalf("seed link: %v", err)
	}
	return h, ids
}

var namespaceField = regexp.MustCompile(`"namespace":"([^"]*)"`)

func resultNamespaces(t *testing.T, res *mcpsdk.CallToolResult) []string {
	t.Helper()
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	seen := map[string]bool{}
	for _, m := range namespaceField.FindAllStringSubmatch(string(b)+resultText(res), -1) {
		seen[m[1]] = true
	}
	out := make([]string, 0, len(seen))
	for ns := range seen {
		out = append(out, ns)
	}
	sort.Strings(out)
	return out
}

func call(t *testing.T, cs *mcpsdk.ClientSession, name string, args map[string]any) *mcpsdk.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: want a tool result, got a protocol error: %v", name, err)
	}
	return res
}

func mustConnect(t *testing.T, h http.Handler, ns, home, token string) *mcpsdk.ClientSession {
	t.Helper()
	cs, err := connectHTTP(t, h, ns, home, token)
	if err != nil {
		t.Fatalf("connect ns=%q token=%q: %v", ns, token, err)
	}
	return cs
}

func TestMCPAllowlistOnNamespaceHeader(t *testing.T) {
	h, _ := newAllowlistMCP(t)
	for _, ns := range []string{"other", "acme", "acme/other", "acme-evil", "people/alice", "ACME/team", ""} {
		if cs, err := connectHTTP(t, h, ns, "", "tok-team"); err == nil {
			res, cerr := cs.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: "memory_list", Arguments: map[string]any{}})
			t.Errorf("namespace header %q outside the allowlist: want the session refused, got a connection (list: %v, %v)", ns, res, cerr)
		}
	}
	// A bound home is a read leg, not a namespace the key can work in.
	if _, err := connectHTTP(t, h, "people/alice", "", "tok-bound"); err == nil {
		t.Error("bound key with its home as the namespace header: want the session refused")
	}
	for _, ns := range []string{"acme/team", "acme/team/app", " /acme//team/app/ "} {
		cs := mustConnect(t, h, ns, "", "tok-team")
		if res := call(t, cs, "memory_list", map[string]any{}); res.IsError {
			t.Errorf("namespace header %q inside the allowlist: %q", ns, resultText(res))
		}
	}
	// No header: the key's default applies, then the server's ("default").
	cs := mustConnect(t, h, "", "", "tok-defaulted")
	if got := resultNamespaces(t, call(t, cs, "memory_recall", map[string]any{"query": "zebra", "scope": "project"})); !slices.Equal(got, []string{"acme/team/app"}) {
		t.Errorf("key default inside the allowlist: recalled from %v, want acme/team/app", got)
	}
	// Unrestricted keys are untouched.
	for _, tok := range []string{"tok-open", "env-key"} {
		cs := mustConnect(t, h, "other", "people/bob", tok)
		if got := resultNamespaces(t, call(t, cs, "memory_recall", map[string]any{"query": "zebra", "limit": 50})); !slices.Contains(got, "other") || !slices.Contains(got, "people/bob") {
			t.Errorf("%s recall from other with a home header: got %v", tok, got)
		}
	}
}

// Every tool that takes a namespace argument must refuse one outside the
// allowlist. A tool with any other namespace-shaped argument fails this test
// until someone decides how it is guarded.
func TestMCPAllowlistOnNamespaceArguments(t *testing.T) {
	h, ids := newAllowlistMCP(t)
	cs := mustConnect(t, h, "acme/team/app", "", "tok-team")
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	shaped := regexp.MustCompile(`(?i)namespace|^home$|^to$|^dst$|^src$`)
	checked := 0
	for _, tool := range tools.Tools {
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatalf("%s: input schema: %v", tool.Name, err)
		}
		for prop := range schema.Properties {
			if !shaped.MatchString(prop) {
				continue
			}
			if prop != "namespace" {
				t.Errorf("%s has a namespace-shaped argument %q this test does not know: apply the key's allowlist to it and cover it here", tool.Name, prop)
				continue
			}
			checked++
			for _, ns := range []string{"other", " other ", "acme", "acme/other", "acme-evil", "people/alice", "shared/lib"} {
				res := call(t, cs, tool.Name, nsArgs(tool.Name, ns, ids[strings.TrimSpace(ns)]))
				if !res.IsError || !strings.Contains(resultText(res), "outside the namespaces") {
					t.Errorf("%s with namespace %q: want an allowlist refusal, got %q", tool.Name, ns, resultText(res))
				}
			}
			if tool.Name == "memory_update" || tool.Name == "memory_forget" {
				continue // exercised below, after the reads
			}
			if tool.Name == "memory_revert" {
				// The seeded memory has no revision 1, so getting past the
				// allowlist ends at the not-found refusal.
				res := call(t, cs, tool.Name, nsArgs(tool.Name, "acme/team", ids["acme/team"]))
				if txt := resultText(res); !strings.Contains(txt, "with revision 1") {
					t.Errorf("%s with a namespace inside the allowlist: want the revision not-found error, got %q", tool.Name, txt)
				}
				continue
			}
			if res := call(t, cs, tool.Name, nsArgs(tool.Name, "acme/team", ids["acme/team"])); res.IsError {
				t.Errorf("%s with a namespace inside the allowlist: %q", tool.Name, resultText(res))
			}
		}
	}
	if checked < 5 {
		t.Fatalf("only %d tools with a namespace argument were checked; the schema walk is not finding them", checked)
	}
	// Nothing outside was changed by the refused update and forget calls.
	open := mustConnect(t, h, "other", "", "tok-open")
	res := call(t, open, "memory_get", map[string]any{"id": ids["other"]})
	if res.IsError || !strings.Contains(resultText(res), "zebra fact stored in other") {
		t.Errorf("the memory outside the allowlist was changed or removed: %q", resultText(res))
	}
	for _, name := range []string{"memory_update", "memory_forget"} {
		if res := call(t, cs, name, nsArgs(name, "acme/team", ids["acme/team"])); res.IsError {
			t.Errorf("%s inside the allowlist: %q", name, resultText(res))
		}
	}
	// An unrestricted key still addresses any namespace.
	if res := call(t, open, "memory_get", map[string]any{"namespace": "acme", "id": ids["acme"]}); res.IsError {
		t.Errorf("unrestricted key, namespace argument: %q", resultText(res))
	}
}

// nsArgs builds valid arguments for a tool that takes a namespace, so a refusal
// can never be confused with a schema error.
func nsArgs(tool, ns, id string) map[string]any {
	switch tool {
	case "memory_list":
		return map[string]any{"namespace": ns}
	case "memory_update":
		return map[string]any{"namespace": ns, "id": id, "content": "overwritten"}
	case "memory_validate":
		return map[string]any{"namespace": ns, "id": id, "verdict": "confirmed"}
	case "memory_revert":
		return map[string]any{"namespace": ns, "id": id, "revision": 1}
	default:
		return map[string]any{"namespace": ns, "id": id}
	}
}

// The read set over MCP: inside the allowlist everything, outside it only the
// documented exceptions (parents of the request namespace, existing links, the
// key's bound home).
func TestMCPAllowlistReadSet(t *testing.T) {
	h, _ := newAllowlistMCP(t)
	documented := map[string][]string{
		"tok-team":  {"acme", "shared/lib"},
		"tok-bound": {"acme", "shared/lib", "people/alice"},
	}
	for tok, extra := range documented {
		// The home header names someone else's namespace.
		cs := mustConnect(t, h, "acme/team/app", "people/bob", tok)
		for _, tc := range []struct {
			tool string
			args map[string]any
		}{
			{"memory_recall", map[string]any{"query": "zebra", "limit": 50}},
			{"memory_recall", map[string]any{"query": "zebra", "limit": 50, "scope": "project"}},
			{"memory_recall", map[string]any{"query": "zebra", "limit": 50, "scope": "everywhere"}},
			{"memory_briefing", map[string]any{}},
			{"memory_briefing", map[string]any{"scope": "everywhere"}},
			{"memory_answer", map[string]any{"query": "zebra"}},
			{"memory_list", map[string]any{}},
		} {
			res := call(t, cs, tc.tool, tc.args)
			if res.IsError {
				t.Errorf("%s %s %v: %q", tok, tc.tool, tc.args, resultText(res))
				continue
			}
			for _, ns := range resultNamespaces(t, res) {
				inside := ns == "acme/team" || strings.HasPrefix(ns, "acme/team/")
				if !inside && !slices.Contains(extra, ns) {
					t.Errorf("%s %s %v: result draws on %q, outside the allowlist and not a documented exception", tok, tc.tool, tc.args, ns)
				}
			}
		}
	}
	cs := mustConnect(t, h, "acme/team/app", "", "tok-team")
	got := resultNamespaces(t, call(t, cs, "memory_recall", map[string]any{"query": "zebra", "limit": 50}))
	for _, ns := range []string{"acme/team/app", "acme/team", "acme", "shared/lib"} {
		if !slices.Contains(got, ns) {
			t.Errorf("default recall from acme/team/app: want a result from %q, got %v", ns, got)
		}
	}
	cs = mustConnect(t, h, "acme/team/app", "people/bob", "tok-bound")
	if got := resultNamespaces(t, call(t, cs, "memory_recall", map[string]any{"query": "zebra", "limit": 50})); !slices.Contains(got, "people/alice") {
		t.Errorf("bound key: want its home people/alice in the read set, got %v", got)
	}
}

func TestMCPAllowlistOnRememberVisibility(t *testing.T) {
	h, _ := newAllowlistMCP(t)
	cs := mustConnect(t, h, "acme/team/app", "people/bob", "tok-team")
	remember := func(vis string) *mcpsdk.CallToolResult {
		return call(t, cs, "memory_remember", map[string]any{"content": "shared up as " + vis, "tier": "semantic", "visibility": vis})
	}
	if res := remember("acme"); !res.IsError || !strings.Contains(resultText(res), "outside the namespaces") {
		t.Errorf("visibility naming a parent above the allowlist: want a refusal, got %q", resultText(res))
	}
	if res := remember("personal"); !res.IsError {
		t.Errorf("visibility=personal with a home header outside the allowlist: want an error, got %q", resultText(res))
	}
	if res := remember("team"); res.IsError {
		t.Errorf("visibility naming a parent inside the allowlist: %q", resultText(res))
	}
	open := mustConnect(t, h, "acme", "", "tok-open")
	for ns, want := range map[string]bool{"acme": false, "people/bob": false, "acme/team": true} {
		res := call(t, open, "memory_list", map[string]any{"namespace": ns})
		if got := strings.Contains(resultText(res), "shared up as"); got != want {
			t.Errorf("after the visibility writes, %s holds one of them = %v, want %v", ns, got, want)
		}
	}
	bound := mustConnect(t, h, "acme/team/app", "people/bob", "tok-bound")
	if res := call(t, bound, "memory_remember", map[string]any{"content": "alice prefers tabs", "tier": "semantic", "visibility": "personal"}); res.IsError {
		t.Fatalf("bound key visibility=personal: %q", resultText(res))
	}
	if res := call(t, open, "memory_list", map[string]any{"namespace": "people/alice"}); !strings.Contains(resultText(res), "alice prefers tabs") {
		t.Errorf("bound key visibility=personal did not land in its bound home: %q", resultText(res))
	}
}

// With MEMINI_KEY_NAMESPACES_STRICT the MCP read tools of a limited key draw
// only on its allowlist and its bound home.
func TestMCPAllowlistStrictReadSet(t *testing.T) {
	h, _ := newAllowlistMCPStrict(t, true)
	for tok, extra := range map[string][]string{"tok-team": nil, "tok-bound": {"people/alice"}} {
		cs := mustConnect(t, h, "acme/team/app", "people/bob", tok)
		for _, tc := range []struct {
			tool string
			args map[string]any
		}{
			{"memory_recall", map[string]any{"query": "zebra", "limit": 50}},
			{"memory_recall", map[string]any{"query": "zebra", "limit": 50, "scope": "everywhere"}},
			{"memory_briefing", map[string]any{}},
			{"memory_answer", map[string]any{"query": "zebra"}},
		} {
			res := call(t, cs, tc.tool, tc.args)
			if res.IsError {
				t.Errorf("%s %s %v: %q", tok, tc.tool, tc.args, resultText(res))
				continue
			}
			for _, ns := range resultNamespaces(t, res) {
				inside := ns == "acme/team" || strings.HasPrefix(ns, "acme/team/")
				if !inside && !slices.Contains(extra, ns) {
					t.Errorf("%s %s %v: strict result draws on %q", tok, tc.tool, tc.args, ns)
				}
			}
		}
	}
	cs := mustConnect(t, h, "acme/team/app", "", "tok-team")
	got := resultNamespaces(t, call(t, cs, "memory_recall", map[string]any{"query": "zebra", "limit": 50}))
	if !slices.Contains(got, "acme/team") || slices.Contains(got, "acme") || slices.Contains(got, "shared/lib") {
		t.Errorf("strict recall from acme/team/app: got %v, want acme/team and neither acme nor shared/lib", got)
	}
	cs = mustConnect(t, h, "acme/team/app", "", "tok-bound")
	if got := resultNamespaces(t, call(t, cs, "memory_recall", map[string]any{"query": "zebra", "limit": 50})); !slices.Contains(got, "people/alice") {
		t.Errorf("strict recall with a bound home: got %v, want people/alice", got)
	}
}
