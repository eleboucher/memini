package mcp_test

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	meminimcp "github.com/eleboucher/memini/internal/api/mcp"
	"github.com/eleboucher/memini/internal/apiauth"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// newMCPWithKeys builds an MCP HTTP handler over a key store holding keys,
// with opts applied to every request's server.
func newMCPWithKeys(t *testing.T, keys []store.APIKey, opts ...meminimcp.ServerOption) http.Handler {
	t.Helper()
	h, _ := newMCPAndService(t, keys, opts...)
	return h
}

func newMCPAndService(t *testing.T, keys []store.APIKey, opts ...meminimcp.ServerOption) (http.Handler, *service.Service) {
	t.Helper()
	return newMCPAndServiceStrict(t, keys, false, opts...)
}

// newMCPAndServiceStrict is newMCPAndService with MEMINI_KEY_NAMESPACES_STRICT
// set to strict.
func newMCPAndServiceStrict(
	t *testing.T, keys []store.APIKey, strict bool, opts ...meminimcp.ServerOption,
) (http.Handler, *service.Service) {
	t.Helper()
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "mcp-keys.db"), dims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, k := range keys {
		if err := st.PutAPIKey(ctx, k); err != nil {
			t.Fatalf("PutAPIKey(%s): %v", k.Name, err)
		}
	}
	svc := service.New(st, embedtest.New(dims), service.WithAnswerer(&fakeAnswerer{resp: "an answer"}))
	return meminimcp.HTTPHandlerWithAuth(svc, "X-Memini-Namespace", "default", "X-Memini-Home",
		apiauth.New("env-key", st).WithStrictNamespaces(strict), opts...), svc
}

func callAnswer(t *testing.T, h http.Handler, token string) *mcpsdk.CallToolResult {
	t.Helper()
	cs, err := connectHTTP(t, h, "acme", "", token)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	res, err := cs.CallTool(context.Background(), &mcpsdk.CallToolParams{
		Name: "memory_answer", Arguments: map[string]any{"query": "anything"},
	})
	if err != nil {
		t.Fatalf("memory_answer: want a tool result, got a protocol error: %v", err)
	}
	return res
}

var answerTestKeys = []store.APIKey{
	{Name: "ci", Hash: hashOf("tok-ci"), ReadOnly: true},
	{Name: "bot", Hash: hashOf("tok-bot")},
}

func TestMCPReadOnlyKeyReachesAnswerByDefault(t *testing.T) {
	h := newMCPWithKeys(t, answerTestKeys)
	ro, rw := callAnswer(t, h, "tok-ci"), callAnswer(t, h, "tok-bot")
	if ro.IsError || resultText(ro) != resultText(rw) || ro.IsError != rw.IsError {
		t.Fatalf("read-only and read-write sessions must get the same memory_answer result by default: %q vs %q",
			resultText(ro), resultText(rw))
	}
}

func TestMCPReadOnlyDenyAnswer(t *testing.T) {
	h := newMCPWithKeys(t, answerTestKeys, meminimcp.WithReadOnlyDenyAnswer(true))
	res := callAnswer(t, h, "tok-ci")
	text := strings.ToLower(resultText(res))
	if !res.IsError || !strings.Contains(text, "read-only") || !strings.Contains(text, "do not retry") {
		t.Fatalf("read-only session calling memory_answer: want a refusal that says why, got %q", resultText(res))
	}
	for _, tok := range []string{"tok-bot", "env-key"} {
		if res := callAnswer(t, h, tok); res.IsError {
			t.Errorf("%s calling memory_answer: want success, got %q", tok, resultText(res))
		}
	}
	// The read-only session still recalls.
	cs, err := connectHTTP(t, h, "acme", "", "tok-ci")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	rec, err := cs.CallTool(context.Background(), &mcpsdk.CallToolParams{
		Name: "memory_recall", Arguments: map[string]any{"query": "anything"},
	})
	if err != nil || rec.IsError {
		t.Fatalf("read-only session calling memory_recall: want success, got %v %+v", err, rec)
	}
}
