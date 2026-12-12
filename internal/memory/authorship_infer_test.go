package memory_test

import (
	"testing"

	"github.com/eleboucher/memini/internal/memory"
)

func TestInferAuthorship(t *testing.T) {
	turn := map[string]any{"format": "turn"}
	cases := []struct {
		name string
		id   string
		meta map[string]any
		want memory.Authorship
	}{
		{"turn format", "a1", turn, memory.AuthorshipCaptured},
		{"session-end id", "session-end:s1", nil, memory.AuthorshipCaptured},
		{"stop id", "stop:s1", nil, memory.AuthorshipCaptured},
		{"precompact id", "precompact:s1", nil, memory.AuthorshipCaptured},
		{"ordinary agent write", "a1", map[string]any{"category": "decisions"}, memory.AuthorshipAgent},
		{"source alone is not a marker", "a1", map[string]any{"source": "turn_capture"}, memory.AuthorshipAgent},
		{"stop_checkpoint source alone", "a1", map[string]any{"source": "stop_checkpoint"}, memory.AuthorshipAgent},
		{"prefix must lead the id", "nonstop:s1", nil, memory.AuthorshipAgent},
		{"format is case-sensitive", "a1", map[string]any{"format": "Turn"}, memory.AuthorshipAgent},
		{"format must be a string", "a1", map[string]any{"format": true}, memory.AuthorshipAgent},
		{"nil metadata", "a1", nil, memory.AuthorshipAgent},
	}
	for _, c := range cases {
		if got := memory.InferAuthorship(c.id, c.meta); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestEffectiveAuthorshipInfersCaptured(t *testing.T) {
	legacy := &memory.Memory{ID: "old-1"}
	if got := legacy.EffectiveAuthorship(); got != memory.AuthorshipAgent {
		t.Errorf("legacy row: got %q, want agent", got)
	}
	digest := &memory.Memory{ID: "precompact:s1"}
	if got := digest.EffectiveAuthorship(); got != memory.AuthorshipCaptured {
		t.Errorf("legacy digest: got %q, want captured", got)
	}
	stored := &memory.Memory{ID: "x", Authorship: memory.AuthorshipImported, Metadata: map[string]any{"format": "turn"}}
	if got := stored.EffectiveAuthorship(); got != memory.AuthorshipImported {
		t.Errorf("stored value must win: got %q", got)
	}
}
