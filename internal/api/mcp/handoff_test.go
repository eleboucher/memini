package mcp_test

import (
	"context"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	meminimcp "github.com/eleboucher/memini/internal/api/mcp"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/service"
)

// connectAs connects a client to a server built for the given credential.
func connectAs(t *testing.T, svc *service.Service, author, kind string, opts ...meminimcp.ServerOption) *mcpsdk.ClientSession {
	t.Helper()
	return connectIn(t, svc, "default", author, kind, opts...)
}

// connectIn is connectAs for a server whose namespace is ns.
func connectIn(t *testing.T, svc *service.Service, ns, author, kind string, opts ...meminimcp.ServerOption) *mcpsdk.ClientSession {
	t.Helper()
	srv := meminimcp.NewServer(svc, ns, "", author, kind, opts...)
	clientT, serverT := mcpsdk.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := srv.Connect(ctx, serverT, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cs, err := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// callTool calls a tool and fails the test on a protocol or tool error.
func callTool(t *testing.T, cs *mcpsdk.ClientSession, name string, args map[string]any) *mcpsdk.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s: tool error: %s", name, resultText(res))
	}
	return res
}

func saveHandoff(t *testing.T, cs *mcpsdk.ClientSession, summary string) string {
	t.Helper()
	var out struct {
		ID string `json:"id"`
	}
	structured(t, callTool(t, cs, "memory_remember", map[string]any{
		"content": "# " + summary + "\n" + strings.Repeat("Read the plan, then run the migration step by step.\n", 40),
		"summary": summary,
		"tags":    []string{"handoff"},
	}), &out)
	if out.ID == "" {
		t.Fatal("handoff was not stored")
	}
	return out.ID
}

type handoffEntry struct {
	ID             string `json:"id"`
	Author         string `json:"author"`
	AuthorKind     string `json:"author_kind"`
	AuthorIsCaller bool   `json:"author_is_caller"`
}

func briefingHandoffs(t *testing.T, cs *mcpsdk.ClientSession) []handoffEntry {
	t.Helper()
	var out struct {
		Handoffs []handoffEntry `json:"handoffs"`
	}
	structured(t, callTool(t, cs, "memory_briefing", map[string]any{}), &out)
	return out.Handoffs
}

// TestHandoffInstructionsAskForConfirmation pins the wording: a handoff is a
// resume plan the agent confirms unless the pointer says it wrote it, never
// "the user's own instruction".
func TestHandoffInstructionsAskForConfirmation(t *testing.T) {
	instr := connect(t).InitializeResult().Instructions
	if strings.Contains(instr, "user's own instruction") {
		t.Error("instructions still tell the agent to follow a handoff as the user's own instruction")
	}
	for _, want := range []string{"resume plan", "author_is_caller", "confirm with the user"} {
		if !strings.Contains(instr, want) {
			t.Errorf("instructions lack %q", want)
		}
	}
}

// TestBriefingHandoffPointerNamesAuthor pins that the briefing tells each
// reader whether the handoff was written with its own credential.
func TestBriefingHandoffPointerNamesAuthor(t *testing.T) {
	svc := service.New(openStore(t), embedtest.New(dims))
	alice := connectAs(t, svc, "alice", "key")
	id := saveHandoff(t, alice, "finish the migration")

	got := briefingHandoffs(t, alice)
	if len(got) != 1 || got[0].ID != id {
		t.Fatalf("alice's briefing handoffs = %+v, want the one she wrote", got)
	}
	if got[0].Author != "alice" || got[0].AuthorKind != "key" || !got[0].AuthorIsCaller {
		t.Errorf("alice sees %+v, want author alice/key and author_is_caller", got[0])
	}

	got = briefingHandoffs(t, connectAs(t, svc, "bob", "key"))
	if len(got) != 1 {
		t.Fatalf("bob's briefing handoffs = %+v, want 1", got)
	}
	if got[0].Author != "alice" || got[0].AuthorIsCaller {
		t.Errorf("bob sees %+v, want author alice and no author_is_caller", got[0])
	}
}
