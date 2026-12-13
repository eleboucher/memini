package maintenance_test

import (
	"slices"
	"testing"

	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
)

func TestLimitAutomaticWrite(t *testing.T) {
	in := []string{"ops", "pinned", "handoff", "Pinned"}
	tags, imp := maintenance.LimitAutomaticWrite(in, 0.9)
	if !slices.Equal(tags, []string{"ops", "Pinned"}) || imp != 0.74 {
		t.Fatalf("got %v %v", tags, imp)
	}
	if !slices.Equal(in, []string{"ops", "pinned", "handoff", "Pinned"}) {
		t.Fatalf("input slice was mutated: %v", in)
	}
	if _, imp := maintenance.LimitAutomaticWrite(nil, 0.75); imp != 0.74 {
		t.Fatalf("0.75 must be capped, got %v", imp)
	}
	if _, imp := maintenance.LimitAutomaticWrite(nil, 0.6); imp != 0.6 {
		t.Fatalf("0.6 must pass, got %v", imp)
	}
	if _, imp := maintenance.LimitAutomaticWrite(nil, 0); imp != 0 {
		t.Fatalf("0 (unset) must stay 0, got %v", imp)
	}
}

func TestKeepElevation(t *testing.T) {
	in := []string{"session-marker"}
	stored := &memory.Memory{Tags: []string{"ops", "handoff", "pinned"}, Importance: 0.9}
	tags, imp := maintenance.KeepElevation(in, 0.74, stored)
	if !slices.Equal(tags, []string{"session-marker", "pinned", "handoff"}) || imp != 0.9 {
		t.Fatalf("got %v %v", tags, imp)
	}
	if !slices.Equal(in, []string{"session-marker"}) {
		t.Fatalf("input slice was mutated: %v", in)
	}
	// Nothing to keep: a row below the bar, or no row.
	plain := &memory.Memory{Tags: []string{"ops"}, Importance: 0.74}
	if tags, imp := maintenance.KeepElevation(in, 0.3, plain); !slices.Equal(tags, in) || imp != 0.3 {
		t.Fatalf("plain row: %v %v", tags, imp)
	}
	if tags, imp := maintenance.KeepElevation(in, 0, nil); !slices.Equal(tags, in) || imp != 0 {
		t.Fatalf("nil row: %v %v", tags, imp)
	}
	// Exactly 0.75 is kept; a tag already present is not doubled.
	if tags, imp := maintenance.KeepElevation([]string{"pinned"}, 0, &memory.Memory{Tags: []string{"pinned"}, Importance: 0.75}); !slices.Equal(tags, []string{"pinned"}) || imp != 0.75 {
		t.Fatalf("boundary: %v %v", tags, imp)
	}
}
