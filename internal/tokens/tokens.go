// Package tokens converts a model's context size in tokens into a character
// budget. It assumes three characters per token, not the four of prose-only
// rules of thumb: code, JSON and non-English text tokenize denser than that, so
// a four-characters-per-token budget overruns the context exactly on the
// content memini stores most.
package tokens

const (
	// CharsPerToken is the conservative characters-per-token ratio used to turn
	// a token context into a character budget.
	CharsPerToken = 3
	// MarginTokens is the slice of the context held back for special tokens and
	// template overhead before the character budget is computed.
	MarginTokens = 16
)

// CharBudget returns the characters that fit a context of contextTokens
// tokens: (contextTokens - MarginTokens) * CharsPerToken. A context no larger
// than the margin leaves nothing, so it returns 0.
func CharBudget(contextTokens int) int {
	if contextTokens <= MarginTokens {
		return 0
	}
	return (contextTokens - MarginTokens) * CharsPerToken
}
