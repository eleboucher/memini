package service

import (
	"slices"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

func TestOrderNewerFirst(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
	fact := func(id, content string, d int) store.Scored {
		return store.Scored{Memory: &memory.Memory{ID: id, Tier: memory.TierSemantic, Content: content, CreatedAt: day(d)}}
	}
	order := func(on bool, in ...store.Scored) []string {
		ids := make([]string, 0, len(in))
		for _, r := range (&Service{newerFirst: on}).orderNewerFirst(in) {
			ids = append(ids, r.Memory.ID)
		}
		return ids
	}
	old := fact("old", "The rerank timeout default was originally 3s.", 1)
	other := fact("other", "Ferns reproduce via spores.", 2)
	newer := fact("new", "The rerank timeout default was raised from 3s to 10s.", 3)

	in := []store.Scored{old, other, newer}
	if got := order(true, in...); !slices.Equal(got, []string{"new", "old", "other"}) {
		t.Errorf("got %v, want the replacement just above what it replaces", got)
	}
	if in[0].Memory.ID != "old" {
		t.Error("the caller's slice was reordered")
	}
	if got := order(false, in...); !slices.Equal(got, []string{"old", "other", "new"}) {
		t.Errorf("switched off: got %v", got)
	}

	backdated := fact("new", newer.Memory.Content, 1)
	if got := order(true, old, backdated); !slices.Equal(got, []string{"old", "new"}) {
		t.Errorf("not newer: got %v", got)
	}
	turn := fact("new", newer.Memory.Content, 3)
	turn.Memory.Authorship = memory.AuthorshipCaptured
	written := fact("old", old.Memory.Content, 1)
	written.Memory.Authorship = memory.AuthorshipAgent
	if got := order(true, written, turn); !slices.Equal(got, []string{"old", "new"}) {
		t.Errorf("a captured turn went above a fact the agent wrote: got %v", got)
	}
}
