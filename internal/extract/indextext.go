package extract

import "strings"

// IndexText is the text a memory's vector is built from when fact keys are
// on: content, then one "kind: fact" line per segment TypedMode finds in it.
// Content with no such segment comes back unchanged, so its vector is the
// plain one.
func IndexText(content string, strict bool) string {
	facts := TypedMode(content, strict)
	if len(facts) == 0 {
		return content
	}
	var b strings.Builder
	b.WriteString(content)
	b.WriteString("\n")
	for _, f := range facts {
		b.WriteString("\n")
		b.WriteString(string(f.Kind))
		b.WriteString(": ")
		b.WriteString(f.Content)
	}
	return b.String()
}
