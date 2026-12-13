package memory_test

import (
	"strings"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
)

func TestValidateCitations(t *testing.T) {
	ok := []memory.Citation{
		{Path: "internal/store/store.go"},
		{Path: "a/b.go", LineStart: 10, LineEnd: 10},
		{Path: "a/b.go", LineStart: 3, Symbol: "ApplyVerdict", Quote: strings.Repeat("q", 200)},
	}
	if err := memory.ValidateCitations(ok); err != nil {
		t.Fatalf("valid citations rejected: %v", err)
	}
	if err := memory.ValidateCitations(nil); err != nil {
		t.Fatalf("nil rejected: %v", err)
	}
	nine := make([]memory.Citation, 9)
	for i := range nine {
		nine[i].Path = "a.go"
	}
	if err := memory.ValidateCitations(nine[:8]); err != nil {
		t.Fatalf("eight citations rejected: %v", err)
	}
	bad := map[string][]memory.Citation{
		"nine citations":         nine,
		"empty path":             {{Path: ""}},
		"leading slash":          {{Path: "/etc/passwd"}},
		"dotdot segment":         {{Path: "a/../b.go"}},
		"dotdot backslash":       {{Path: `a\..\b.go`}},
		"control character":      {{Path: "a\nb.go"}},
		"line_end < line_start":  {{Path: "a.go", LineStart: 5, LineEnd: 4}},
		"line_end without start": {{Path: "a.go", LineEnd: 4}},
		"negative line":          {{Path: "a.go", LineStart: -1}},
		"quote 201 chars":        {{Path: "a.go", Quote: strings.Repeat("é", 201)}},
		"symbol 201 chars":       {{Path: "a.go", Symbol: strings.Repeat("s", 201)}},
		"leading backslash":      {{Path: `\etc\passwd`}},
		"drive backslash":        {{Path: `C:\x`}},
		"drive slash":            {{Path: "C:/x"}},
		"whitespace only":        {{Path: "   "}},
		"space then slash":       {{Path: " /etc/passwd"}},
		"space then backslash":   {{Path: ` \etc\passwd`}},
		"space then drive":       {{Path: ` C:\x`}},
		"trailing space":         {{Path: "a.go "}},
		"padded dotdot segment":  {{Path: "a/ .. /b.go"}},
	}
	for name, cs := range bad {
		if err := memory.ValidateCitations(cs); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := memory.ValidateCitations([]memory.Citation{{Path: "a..b/c.go"}}); err != nil {
		t.Errorf("'..' inside a segment name is not a traversal: %v", err)
	}
	if err := memory.ValidateCitations([]memory.Citation{{Path: "a/b:c.go"}}); err != nil {
		t.Errorf("a colon past the first segment's second byte is not a drive: %v", err)
	}
}

func TestShownValidatedAt(t *testing.T) {
	at := time.Unix(1_700_000_000, 0).UTC()
	m := &memory.Memory{Content: "c", Summary: "s", Validation: memory.ValidationConfirmed,
		ValidatedAt: &at, ValidatedHash: memory.ValidationHash("c", "s")}
	if got := m.ShownValidatedAt(); got == nil || !got.Equal(at) {
		t.Fatalf("matching hash: %v", got)
	}
	m.Summary = "edited"
	if m.ShownValidatedAt() != nil {
		t.Error("summary changed: date must not be shown")
	}
	m.Summary = "s" // the text is back to what was confirmed: the date shows again
	if got := m.ShownValidatedAt(); got == nil || !got.Equal(at) {
		t.Errorf("text restored: %v, want %v", got, at)
	}
	m.Validation = memory.ValidationInvalid
	if m.ShownValidatedAt() != nil {
		t.Error("invalid state: date must not be shown")
	}
	m.Validation, m.ValidatedAt = memory.ValidationConfirmed, nil
	if m.ShownValidatedAt() != nil {
		t.Error("nil ValidatedAt must return nil")
	}
	if (&memory.Memory{Content: "c"}).ShownValidatedAt() != nil {
		t.Error("never validated: nil")
	}
}
