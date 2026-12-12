package mcp_test

import (
	"context"
	"strings"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	meminimcp "github.com/eleboucher/memini/internal/api/mcp"
	"github.com/eleboucher/memini/internal/apiauth"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/service"
)

// hungAnswerer never answers: it returns only once its context is done, like
// an LLM endpoint that accepted the connection and then went silent.
type hungAnswerer struct{}

func (hungAnswerer) Complete(ctx context.Context, _, _ string) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

// TestHTTPToolCallTimesOut pins that a tool call over /mcp is bounded: a hung
// dependency turns into a tool error naming the timeout instead of holding the
// request open for as long as the client waits.
func TestHTTPToolCallTimesOut(t *testing.T) {
	ctx := context.Background()
	svc := service.New(openStore(t), embedtest.New(dims), service.WithAnswerer(hungAnswerer{}))
	h := meminimcp.HTTPHandlerWithAuth(svc, "X-Memini-Namespace", "default", "X-Memini-Home",
		apiauth.New("", nil), meminimcp.WithToolTimeout(100*time.Millisecond))
	cs, err := connectHTTP(t, h, "acme", "", "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "memory_remember",
		Arguments: map[string]any{"content": "the deploy runs from the release branch", "tier": "semantic"},
	}); err != nil || res.IsError {
		t.Fatalf("memory_remember within the timeout: err=%v res=%+v", err, res)
	}

	done := make(chan struct{})
	var res *mcpsdk.CallToolResult
	go func() {
		defer close(done)
		res, err = cs.CallTool(ctx, &mcpsdk.CallToolParams{
			Name:      "memory_answer",
			Arguments: map[string]any{"query": "where does the deploy run from?"},
		})
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("memory_answer against a hung LLM did not return")
	}
	if err != nil {
		t.Fatalf("memory_answer: protocol error %v, want a tool error result", err)
	}
	if !res.IsError {
		t.Fatalf("memory_answer against a hung LLM succeeded: %+v", res)
	}
	text := res.Content[0].(*mcpsdk.TextContent).Text
	if !strings.Contains(text, "timed out") {
		t.Errorf("tool error = %q, want it to name the timeout", text)
	}
}
