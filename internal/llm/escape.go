package llm

import "regexp"

// roleLabel matches a chat role label at the start of a line, case-insensitive,
// with optional leading indentation and whitespace before the colon.
var roleLabel = regexp.MustCompile(`(?im)^([ \t]*)(system|user|assistant|human|ai|developer|tool)[ \t]*:`)

// EscapeRoleLabels rewrites a chat role label at the start of a line
// ("System:", "user :", "  Assistant:") to a bracketed word ("[System]"),
// so recorded text cannot pose as a turn of the distiller's own conversation.
func EscapeRoleLabels(s string) string {
	return roleLabel.ReplaceAllString(s, "${1}[${2}]")
}
