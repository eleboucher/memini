package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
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

// EffectiveAuthorship is the stored authorship, or, for rows that predate the
// field, the value InferAuthorship derives from the ID and metadata.
func (m *Memory) EffectiveAuthorship() Authorship {
	if m.Authorship == "" {
		return InferAuthorship(m.ID, m.Metadata)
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

const (
	// MaxCitations caps how many citations one memory carries.
	MaxCitations = 8
	// MaxCitationQuoteChars caps a citation's Quote and Symbol, in runes.
	MaxCitationQuoteChars = 200
)

// ValidateCitations rejects a set of citations that is too long or holds an
// entry that is not a repository-relative path with a sane line range and short
// quote and symbol. Each error names the offending index and the rule.
func ValidateCitations(cs []Citation) error {
	if len(cs) > MaxCitations {
		return fmt.Errorf("citations: %d given, at most %d allowed", len(cs), MaxCitations)
	}
	for i, c := range cs {
		if err := validateCitation(c); err != nil {
			return fmt.Errorf("citations[%d]: %w", i, err)
		}
	}
	return nil
}

func validateCitation(c Citation) error {
	if err := validateCitationPath(c.Path); err != nil {
		return err
	}
	switch {
	case c.LineStart < 0 || c.LineEnd < 0:
		return fmt.Errorf("line numbers must not be negative")
	case c.LineEnd > 0 && c.LineStart < 1:
		return fmt.Errorf("line_end requires line_start")
	case c.LineEnd > 0 && c.LineEnd < c.LineStart:
		return fmt.Errorf("line_end %d is before line_start %d", c.LineEnd, c.LineStart)
	case utf8.RuneCountInString(c.Quote) > MaxCitationQuoteChars:
		return fmt.Errorf("quote is longer than %d characters", MaxCitationQuoteChars)
	case utf8.RuneCountInString(c.Symbol) > MaxCitationQuoteChars:
		return fmt.Errorf("symbol is longer than %d characters", MaxCitationQuoteChars)
	}
	return nil
}

// validateCitationPath accepts only a relative path that cannot climb out of
// the repository: not blank, no leading or trailing whitespace (which would
// hide a leading slash or drive letter from the checks below), no leading
// slash or backslash, no drive letter, no ".." segment under either separator
// (even padded with spaces), no control characters.
func validateCitationPath(p string) error {
	if strings.TrimSpace(p) == "" {
		return fmt.Errorf("path is required")
	}
	if strings.TrimSpace(p) != p {
		return fmt.Errorf("path %q must not start or end with whitespace", p)
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") || hasDrivePrefix(p) {
		return fmt.Errorf("path %q must be relative to the repository root", p)
	}
	for _, r := range p {
		if r < 0x20 {
			return fmt.Errorf("path contains a control character")
		}
	}
	for seg := range strings.FieldsFuncSeq(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if strings.TrimSpace(seg) == ".." {
			return fmt.Errorf("path %q must not contain a '..' segment", p)
		}
	}
	return nil
}

// hasDrivePrefix reports a Windows drive path such as `C:\x` or "C:/x".
func hasDrivePrefix(p string) bool {
	if len(p) < 2 || p[1] != ':' {
		return false
	}
	c := p[0] | 0x20 // ASCII lower-case
	return c >= 'a' && c <= 'z'
}

// ShownValidatedAt returns ValidatedAt when Validation is confirmed and
// ValidatedHash equals ValidationHash(Content, Summary); nil otherwise. An edit
// hides the date, and restoring the confirmed text shows it again.
func (m *Memory) ShownValidatedAt() *time.Time {
	if m.Validation != ValidationConfirmed || m.ValidatedAt == nil {
		return nil
	}
	if m.ValidatedHash != ValidationHash(m.Content, m.Summary) {
		return nil
	}
	return m.ValidatedAt
}

// ValidationHash fingerprints the text a verdict was given on: the hex SHA-256
// of the normalised content, a 0x00 byte, then the summary as written. Content
// edits that only change case or whitespace keep the hash; summary edits do not.
func ValidationHash(content, summary string) string {
	sum := sha256.Sum256([]byte(NormalizeContent(content) + "\x00" + summary))
	return hex.EncodeToString(sum[:])
}
