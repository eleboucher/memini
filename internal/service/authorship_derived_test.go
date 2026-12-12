package service_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
)

const derivedDecision = "user: which db?\nassistant: We decided to use Postgres instead of SQLite because we need concurrent writes."

func TestExtractedFactInheritsAuthorship(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		meta map[string]any
		want memory.Authorship
	}{
		{"captured turn", map[string]any{"format": "turn", "session_id": "s1"}, memory.AuthorshipCaptured},
		{"agent episodic note", nil, memory.AuthorshipAgent},
	} {
		st := openTestStore(t)
		svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce(), service.WithExtractOnWrite(true))
		if _, err := svc.Remember(ctx, service.RememberInput{Namespace: "alice", Content: derivedDecision,
			Tier: memory.TierEpisodic, Metadata: c.meta}); err != nil {
			t.Fatalf("%s: remember: %v", c.name, err)
		}
		svc.WaitBackground()
		if got := durableOne(t, st, "alice").Authorship; got != c.want {
			t.Errorf("%s: extracted fact authorship %q, want %q", c.name, got, c.want)
		}
	}
}

func TestHeuristicPromotionInheritsAuthorship(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		id   string
		want memory.Authorship
	}{
		{"captured digest", "precompact:s1", memory.AuthorshipCaptured},
		{"agent note", "", memory.AuthorshipAgent},
	} {
		svc := service.New(openTestStore(t), embedtest.New(dims), service.WithSyncReinforce(),
			service.WithClock(func() time.Time { return time.Unix(1_700_000_000, 0).UTC() }),
			service.WithPromoteMinAccess(1))
		const src = "The staging cluster runs on three nodes in the Frankfurt region."
		m, err := svc.Remember(ctx, service.RememberInput{Namespace: "alice", ID: c.id, Tier: memory.TierEpisodic, Content: src})
		if err != nil || m == nil {
			t.Fatalf("%s: remember: m=%v err=%v", c.name, m, err)
		}
		if _, err := svc.Recall(ctx, service.RecallInput{Namespace: "alice", Query: src, Limit: 1}); err != nil {
			t.Fatalf("recall: %v", err)
		}
		if _, err := svc.Promote(ctx); err != nil {
			t.Fatalf("promote: %v", err)
		}
		durable, err := svc.List(ctx, service.ListInput{Namespace: "alice",
			Tiers: []memory.Tier{memory.TierSemantic, memory.TierProcedural}})
		if err != nil || len(durable) != 1 {
			t.Fatalf("%s: want 1 promoted fact, got %d err=%v", c.name, len(durable), err)
		}
		f := durable[0]
		if f.Metadata["promoted_from"] != m.ID || f.Authorship != c.want {
			t.Errorf("%s: promoted_from=%v authorship=%q, want %q", c.name, f.Metadata["promoted_from"], f.Authorship, c.want)
		}
		if f.Importance != memory.SeedImportance(memory.TierSemantic) || slices.Contains(f.Tags, "pinned") {
			t.Errorf("%s: importance=%v tags=%v", c.name, f.Importance, f.Tags)
		}
	}
}
