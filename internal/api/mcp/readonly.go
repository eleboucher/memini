package mcp

import (
	"context"
	"errors"
	"fmt"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eleboucher/memini/internal/apiauth"
)

// readTools is the ALLOWLIST of tools a read-only credential
// (store.APIKey.ReadOnly) may call. It mirrors the readOnly ToolAnnotations
// applied at registration, and TestMCPReadToolAllowlistMatchesAnnotations
// asserts the two agree for every registered tool — so a tool added on one side
// only fails CI instead of silently becoming reachable.
//
// Like the REST classifier, the default is denial: a tool absent from this map
// is refused, so forgetting to classify a new write tool over-restricts (a loud
// refusal) rather than granting write access.
const (
	toolRecall = "memory_recall"
	toolAnswer = "memory_answer"
)

var readTools = map[string]bool{
	toolRecall:        true,
	"memory_briefing": true,
	toolAnswer:        true,
	"memory_list":     true,
	"memory_get":      true,
	"memory_history":  true,
}

// IsReadTool reports whether name is a tool a read-only session may call. It is
// exported for the parity test that cross-checks this allowlist against the
// tools' own ReadOnlyHint annotations.
func IsReadTool(name string) bool { return readTools[name] }

// ServerOption customizes NewServer. Options exist so the common call sites —
// stdio, the docs generator, and a pile of tests — stay unchanged as
// per-session capabilities accumulate, rather than growing another positional
// bool argument each time.
type ServerOption func(*serverOpts)

type serverOpts struct {
	readOnly    bool
	denyAnswer  bool
	limiter     *apiauth.Limiter
	principal   apiauth.Principal
	toolTimeout time.Duration
	maxTokens   int
	listMax     int
	historyMax  int
	compactText bool
}

// WithCompactText makes memory_recall, memory_briefing, memory_list and
// memory_history return a plain-text rendering as their text content instead
// of the JSON copy of the structured output. Off by default. See compact.go.
func WithCompactText(v bool) ServerOption {
	return func(o *serverOpts) { o.compactText = v }
}

// WithListMaxLimit caps memory_list's limit argument (and its default) at n.
// 0 (the default) leaves the limit uncapped.
func WithListMaxLimit(n int) ServerOption {
	return func(o *serverOpts) { o.listMax = n }
}

// WithHistoryMax caps memory_history at the n newest versions of a lineage.
// 0 (the default) returns the whole lineage.
func WithHistoryMax(n int) ServerOption {
	return func(o *serverOpts) { o.historyMax = n }
}

// WithDefaultMaxTokens sets the token budget memory_recall, memory_briefing and
// memory_list apply when a call names none. 0 (the default) is no budget.
func WithDefaultMaxTokens(n int) ServerOption {
	return func(o *serverOpts) { o.maxTokens = n }
}

// WithToolTimeout bounds every tool call at d. 0 (the default) leaves calls
// unbounded, which is what a stdio session wants.
func WithToolTimeout(d time.Duration) ServerOption {
	return func(o *serverOpts) { o.toolTimeout = d }
}

// toolTimeoutMiddleware puts a deadline on tools/call, the MCP counterpart of
// the REST request timeout. Like that one it cancels the call's context and
// does not abort a handler that ignores it. Other methods pass through
// untouched.
//
// A call cut short is reported as an error tool RESULT, for the reason given on
// readOnlyMiddleware.
func toolTimeoutMiddleware(d time.Duration) mcpsdk.Middleware {
	return func(next mcpsdk.MethodHandler) mcpsdk.MethodHandler {
		return func(ctx context.Context, method string, req mcpsdk.Request) (mcpsdk.Result, error) {
			call, ok := req.(*mcpsdk.CallToolRequest)
			if !ok || call.Params == nil {
				return next(ctx, method, req)
			}
			ctx, cancel := context.WithTimeout(ctx, d)
			defer cancel()
			res, err := next(ctx, method, req)
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return res, err
			}
			if r, ok := res.(*mcpsdk.CallToolResult); ok && err == nil && !r.IsError {
				return res, nil
			}
			return &mcpsdk.CallToolResult{
				IsError: true,
				Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: fmt.Sprintf(
					"%s timed out after %s (MEMINI_REQUEST_TIMEOUT)", call.Params.Name, d)}},
			}, nil
		}
	}
}

// WithLimiter applies l to memory_recall and memory_answer, counted against the
// session's key. Share one limiter with the REST surface so both transports
// count against the same limits. nil (the default) applies none.
func WithLimiter(l *apiauth.Limiter) ServerOption {
	return func(o *serverOpts) { o.limiter = l }
}

// limitMiddleware refuses a memory_recall or memory_answer call that is over
// the key's limit, as a tool result for the reason given on readOnlyMiddleware.
func limitMiddleware(l *apiauth.Limiter, key string) mcpsdk.Middleware {
	return func(next mcpsdk.MethodHandler) mcpsdk.MethodHandler {
		return func(ctx context.Context, method string, req mcpsdk.Request) (mcpsdk.Result, error) {
			call, ok := req.(*mcpsdk.CallToolRequest)
			if !ok || call.Params == nil || (call.Params.Name != toolRecall && call.Params.Name != toolAnswer) {
				return next(ctx, method, req)
			}
			release, retry, reason, ok := l.Acquire(key)
			if !ok {
				return &mcpsdk.CallToolResult{
					IsError: true,
					Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: fmt.Sprintf(
						"rate limited: %s for this API key. %s was not run; wait %d seconds before "+
							"calling it again, and carry on without memory for now.",
						reason, call.Params.Name, int(retry.Seconds()))}},
				}, nil
			}
			defer release()
			return next(ctx, method, req)
		}
	}
}

// withPrincipal hands the tools the key that authenticated the request, for its
// namespace allowlist. The zero Principal (stdio, the env key, dev mode) is
// unrestricted.
func withPrincipal(p apiauth.Principal) ServerOption {
	return func(o *serverOpts) { o.principal = p }
}

// WithReadOnly marks the session as authenticated by a read-only credential, so
// every tool outside readTools is refused at call time.
func WithReadOnly(v bool) ServerOption {
	return func(o *serverOpts) { o.readOnly = v }
}

// WithReadOnlyDenyAnswer additionally refuses memory_answer for a read-only
// session: it changes nothing stored but spends LLM tokens. It has no effect on
// a session that is not read-only.
func WithReadOnlyDenyAnswer(v bool) ServerOption {
	return func(o *serverOpts) { o.denyAnswer = v }
}

// denyAnswerMiddleware refuses memory_answer, as a tool result for the reason
// given on readOnlyMiddleware.
func denyAnswerMiddleware(next mcpsdk.MethodHandler) mcpsdk.MethodHandler {
	return func(ctx context.Context, method string, req mcpsdk.Request) (mcpsdk.Result, error) {
		call, ok := req.(*mcpsdk.CallToolRequest)
		if !ok || call.Params == nil || call.Params.Name != toolAnswer {
			return next(ctx, method, req)
		}
		return &mcpsdk.CallToolResult{
			IsError: true,
			Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "read-only credential: this API key has " +
				"read_only=true and this server does not let read-only keys call memory_answer. " +
				"Do not retry — use memory_recall and answer from the results."}},
		}, nil
	}
}

// readOnlyMiddleware refuses a tools/call for any tool outside readTools.
//
// It is a receiving middleware rather than a guard inside each write handler
// for the same reason the REST side uses one middleware instead of ~20
// per-handler calls: one choke point that a newly added tool cannot forget to
// join. Non-tools/call methods (initialize, tools/list, ...) pass through
// untouched, which is what keeps the write tools VISIBLE to a read-only session
// — this build refuses them at call time rather than hiding them (see
// TestMCPWriteToolsStayVisibleToReadOnlySession).
//
// The refusal is a CallToolResult with IsError set, NOT a returned error.
// Returning an error makes the SDK emit a protocol-level failure, which an agent
// reads as "the call broke" — the kind of thing worth retrying. An error tool
// RESULT is ordinary tool output the model sees and can act on, so it learns
// once that this credential cannot write and stops attempting it. That
// distinction is the whole point for an unattended agent whose hooks would
// otherwise retry a write every turn.
func readOnlyMiddleware(next mcpsdk.MethodHandler) mcpsdk.MethodHandler {
	return func(ctx context.Context, method string, req mcpsdk.Request) (mcpsdk.Result, error) {
		call, ok := req.(*mcpsdk.CallToolRequest)
		if !ok || call.Params == nil || IsReadTool(call.Params.Name) {
			return next(ctx, method, req)
		}
		return &mcpsdk.CallToolResult{
			IsError: true,
			Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: fmt.Sprintf(
				"read-only credential: this API key has read_only=true and cannot call %q, "+
					"which modifies stored memories. Do not retry — reads (memory_recall, "+
					"memory_briefing, memory_get, memory_list, memory_history) still work.",
				call.Params.Name)}},
		}, nil
	}
}
