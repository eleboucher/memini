package memory

import (
	"crypto/sha256"
	"encoding/hex"
)

// Authorship records who wrote a memory, which bounds how far automatic
// processes may trust or elevate it.
type Authorship string

const (
	// AuthorshipAgent is a memory the agent chose to write.
	AuthorshipAgent Authorship = "agent"
	// AuthorshipImported is a memory brought in from an external source.
	AuthorshipImported Authorship = "imported"
	// AuthorshipCaptured is a memory recorded automatically by a hook.
	AuthorshipCaptured Authorship = "captured"
)

// Valid reports whether a is empty (unset) or one of the known values.
func (a Authorship) Valid() bool {
	return a == "" || a.Rank() > 0
}

// Rank orders authorship by trust: agent 3, imported 2, captured 1. Empty and
// unknown values rank 0.
func (a Authorship) Rank() int {
	switch a {
	case AuthorshipAgent:
		return 3
	case AuthorshipImported:
		return 2
	case AuthorshipCaptured:
		return 1
	default:
		return 0
	}
}

// LeastTrusted returns the argument with the lower Rank. An empty argument
// yields the other one.
func LeastTrusted(a, b Authorship) Authorship {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	case b.Rank() < a.Rank():
		return b
	default:
		return a
	}
}

// EffectiveAuthorship is the stored authorship, or AuthorshipAgent for rows
// that predate the field. Callers must not assume an empty stored value always
// reads as agent: the rule for legacy rows may grow.
func (m *Memory) EffectiveAuthorship() Authorship {
	if m.Authorship == "" {
		return AuthorshipAgent
	}
	return m.Authorship
}

// ValidationState is the outcome of a validation verdict on a memory.
type ValidationState string

const (
	ValidationNone      ValidationState = ""
	ValidationConfirmed ValidationState = "confirmed"
	ValidationInvalid   ValidationState = "invalid"
)

// Citation points at the source material a memory's claim rests on.
type Citation struct {
	Path      string `json:"path"`
	LineStart int    `json:"line_start,omitempty"`
	LineEnd   int    `json:"line_end,omitempty"`
	Symbol    string `json:"symbol,omitempty"`
	Quote     string `json:"quote,omitempty"`
}

// ValidationHash fingerprints the text a verdict was given on: the hex SHA-256
// of the normalised content, a 0x00 byte, then the summary as written. Content
// edits that only change case or whitespace keep the hash; summary edits do not.
func ValidationHash(content, summary string) string {
	sum := sha256.Sum256([]byte(NormalizeContent(content) + "\x00" + summary))
	return hex.EncodeToString(sum[:])
}
