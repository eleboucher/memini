package mcp_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	meminimcp "github.com/eleboucher/memini/internal/api/mcp"
	"github.com/eleboucher/memini/internal/apiauth"
)

func callToolHTTP(t *testing.T, h http.Handler, token, name string, args map[string]any) *mcpsdk.CallToolResult {
	t.Helper()
	cs, err := connectHTTP(t, h, "acme", "", token)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	res, err := cs.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: want a tool result, got a protocol error: %v", name, err)
	}
	return res
}

var recallArgs = map[string]any{"query": "anything"}

func TestMCPNoLimiterNeverRefuses(t *testing.T) {
	h := newMCPWithKeys(t, answerTestKeys)
	for range 20 {
		if res := callToolHTTP(t, h, "tok-bot", "memory_recall", recallArgs); res.IsError {
			t.Fatalf("recall with no limits set was refused: %q", resultText(res))
		}
	}
}

func TestMCPRateLimitPerKey(t *testing.T) {
	h := newMCPWithKeys(t, answerTestKeys, meminimcp.WithLimiter(apiauth.NewLimiter(0, 2)))
	for i := range 2 {
		if res := callToolHTTP(t, h, "tok-bot", "memory_recall", recallArgs); res.IsError {
			t.Fatalf("recall %d within the limit was refused: %q", i+1, resultText(res))
		}
	}
	for _, tool := range []string{"memory_recall", "memory_answer"} {
		res := callToolHTTP(t, h, "tok-bot", tool, recallArgs)
		if !res.IsError || !strings.Contains(resultText(res), "rate limited") {
			t.Errorf("%s over the limit: want a rate-limit error result, got %q", tool, resultText(res))
		}
	}
	if res := callToolHTTP(t, h, "tok-ci", "memory_recall", recallArgs); res.IsError {
		t.Errorf("a different key must have its own limit, got %q", resultText(res))
	}
	if res := callToolHTTP(t, h, "tok-bot", "memory_list", map[string]any{}); res.IsError {
		t.Errorf("memory_list is not limited, got %q", resultText(res))
	}
}

// A call refused for another reason spends none of the key's quota, as on REST.
func TestMCPRefusedAnswerSpendsNoQuota(t *testing.T) {
	h := newMCPWithKeys(t, answerTestKeys,
		meminimcp.WithReadOnlyDenyAnswer(true), meminimcp.WithLimiter(apiauth.NewLimiter(0, 1)))
	for range 3 {
		res := callToolHTTP(t, h, "tok-ci", "memory_answer", recallArgs)
		if !res.IsError || !strings.Contains(strings.ToLower(resultText(res)), "read-only") {
			t.Fatalf("read-only memory_answer: want the read-only refusal, got %q", resultText(res))
		}
	}
	if res := callToolHTTP(t, h, "tok-ci", "memory_recall", recallArgs); res.IsError {
		t.Fatalf("recall after refused answers must still have its quota, got %q", resultText(res))
	}
	if res := callToolHTTP(t, h, "tok-ci", "memory_recall", recallArgs); !res.IsError {
		t.Fatal("the second recall is over the limit and must be refused")
	}
}
