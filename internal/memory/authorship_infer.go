package memory

import "strings"

// ID prefixes the Claude Code plugin hooks give the digests and checkpoints
// they write.
const (
	// SessionEndIDPrefix is written by plugin/scripts/session-end.mjs.
	SessionEndIDPrefix = "session-end:"
	// StopIDPrefix is written by plugin/scripts/stop.mjs.
	StopIDPrefix = "stop:"
	// PreCompactIDPrefix is written by plugin/scripts/pre-compact.mjs.
	PreCompactIDPrefix = "precompact:"
)

// InferAuthorship returns AuthorshipCaptured when metadata["format"] is the
// string "turn" or id starts with one of the hook ID prefixes, and
// AuthorshipAgent otherwise. metadata["source"] is deliberately never read: any
// caller can set it, so it is not evidence of a hook write.
func InferAuthorship(id string, metadata map[string]any) Authorship {
	if f, ok := metadata["format"].(string); ok && f == "turn" {
		return AuthorshipCaptured
	}
	for _, p := range []string{SessionEndIDPrefix, StopIDPrefix, PreCompactIDPrefix} {
		if strings.HasPrefix(id, p) {
			return AuthorshipCaptured
		}
	}
	return AuthorshipAgent
}
