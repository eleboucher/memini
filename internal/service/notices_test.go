package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
)

func noticeCodes(n []service.Notice) []string {
	out := make([]string, 0, len(n))
	for _, x := range n {
		out = append(out, x.Code)
	}
	return out
}

func TestRememberReportsNotices(t *testing.T) {
	svc := newService(t, service.WithEmbedMaxItemChars(50))
	ctx := context.Background()
	content := strings.Repeat("a", 60)

	var notices []service.Notice
	m, err := svc.Remember(ctx, service.RememberInput{Namespace: "ns", Content: content, Notices: &notices})
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if got := noticeCodes(notices); len(got) != 1 || got[0] != service.NoticeEmbedTruncated {
		t.Fatalf("notices = %v, want [embed_truncated]", got)
	}
	if m.Tier != memory.TierWorking {
		t.Fatalf("tier = %q, want working", m.Tier)
	}

	var reinforced bool
	notices = nil
	again, err := svc.Remember(ctx, service.RememberInput{Namespace: "ns", Content: content, Notices: &notices, Reinforced: &reinforced})
	if err != nil {
		t.Fatalf("Remember again: %v", err)
	}
	if !reinforced || again.ID != m.ID {
		t.Fatalf("reinforced=%v id=%q want true,%q", reinforced, again.ID, m.ID)
	}
	if got := noticeCodes(notices); len(got) != 1 || got[0] != service.NoticeEmbedTruncated {
		t.Fatalf("fingerprint hit notices = %v, want [embed_truncated]", got)
	}

	if _, err := svc.Remember(ctx, service.RememberInput{Namespace: "ns", Content: strings.Repeat("b", 60)}); err != nil {
		t.Fatalf("Remember without out-param: %v", err)
	}

	notices = []service.Notice{{Code: "stale"}}
	if _, err := svc.Remember(ctx, service.RememberInput{Namespace: "ns", Content: strings.Repeat("c", 30), Notices: &notices}); err != nil {
		t.Fatalf("Remember short: %v", err)
	}
	if notices != nil {
		t.Fatalf("notices = %v, want nil", notices)
	}
}

func TestRememberClearsNoticesWhenNothingOfThisWriteIsReturned(t *testing.T) {
	ctx := context.Background()

	notices := []service.Notice{{Code: "stale"}}
	svc := newService(t, service.WithEmbedMaxItemChars(50))
	m, err := svc.Remember(ctx, service.RememberInput{
		Namespace: "ns", Metadata: map[string]any{"format": "turn"},
		Content: `<memini-context project="x">` + strings.Repeat("a", 60) + `</memini-context>`,
		Notices: &notices,
	})
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if m != nil {
		t.Fatalf("expected the write to be dropped, got %v", m.ID)
	}
	if notices != nil {
		t.Fatalf("notices = %v, want nil after a drop", notices)
	}

	fc := &fakeConsolidator{}
	csvc := newConsolidatingService(t, fc, service.WithEmbedMaxItemChars(20))
	first := remember(t, csvc, "the sky is green")
	fc.dec = llm.Decision{Action: llm.ActionUpdate, Target: first.ID, Content: "the sky is green and blue"}
	notices = nil
	got, err := csvc.Remember(ctx, service.RememberInput{
		Namespace: "alice", Content: "the sky is blue today and every day", Tier: memory.TierSemantic, Notices: &notices,
	})
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if got.ID != first.ID {
		t.Fatalf("returned %q, want the updated target %q", got.ID, first.ID)
	}
	if notices != nil {
		t.Fatalf("notices = %v, want nil after consolidation update", notices)
	}
}

func TestRememberKeepsNoticesWhenConsolidationStoresThisWrite(t *testing.T) {
	fc := &fakeConsolidator{}
	svc := newConsolidatingService(t, fc, service.WithEmbedMaxItemChars(20))
	first := remember(t, svc, "the sky is green")
	fc.dec = llm.Decision{Action: llm.ActionSupersede, Target: first.ID}
	var notices []service.Notice
	got, err := svc.Remember(context.Background(), service.RememberInput{
		Namespace: "alice", Content: "the sky is blue today and every day", Tier: memory.TierSemantic, Notices: &notices,
	})
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if got.ID == first.ID {
		t.Fatal("supersede should store this write's own memory")
	}
	if c := noticeCodes(notices); len(c) != 1 || c[0] != service.NoticeEmbedTruncated {
		t.Fatalf("notices = %v, want [embed_truncated]", c)
	}
}
