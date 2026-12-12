package embed

import "context"

// Class says on whose behalf an Embed call runs. It travels in the context,
// the same way the recall-query marker does, so the wrappers around the
// backend can label, order and pause calls without a second interface.
type Class string

const (
	// ClassQuery is a recall query (EmbedQueryOne): a caller is waiting on a
	// budget of a couple of seconds.
	ClassQuery Class = "recall"
	// ClassWrite is the default for an unmarked context: a write, or anything
	// else a caller is waiting on.
	ClassWrite Class = "write"
	// ClassBackground is work nobody is waiting on: repair, backfill, dedup,
	// promotion, reembed, import, keep-warm.
	ClassBackground Class = "background"
)

type backgroundKey struct{}

// WithBackground marks every Embed call made under ctx as background work.
func WithBackground(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundKey{}, true)
}

// ClassOf returns the caller class ctx carries. The query marker wins over the
// background one: a recall issued from inside a background job is still a
// recall.
func ClassOf(ctx context.Context) Class {
	if query, _ := ctx.Value(queryKey{}).(bool); query {
		return ClassQuery
	}
	if bg, _ := ctx.Value(backgroundKey{}).(bool); bg {
		return ClassBackground
	}
	return ClassWrite
}
