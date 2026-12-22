package service_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// Linked expansion sorts its results by score, which must not put the outdated
// memory back on top.
func TestRecallNewerFirstSurvivesLinkedExpansion(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "m.db"), dims)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e := embedtest.New(dims)
	now := time.Unix(1_700_000_000, 0).UTC()
	put := func(id, content string, age time.Duration, linked ...string) {
		vec, err := embed.EmbedOne(ctx, e, content)
		if err != nil {
			t.Fatalf("embed: %v", err)
		}
		at := now.Add(-age)
		if err := st.Upsert(ctx, &memory.Memory{
			ID: id, Namespace: "ns", Tier: memory.TierSemantic, Content: content,
			CreatedAt: at, UpdatedAt: at, LastAccessedAt: at, Embedding: vec, LinkedMemoryIDs: linked,
		}); err != nil {
			t.Fatalf("upsert %s: %v", id, err)
		}
	}
	put("old", "rerank timeout default is three seconds", 48*time.Hour, "link")
	put("new", "rerank timeout default was raised to ten seconds after slow pools drained", time.Hour)
	put("link", "unrelated archived notes about kitchen inventory", time.Hour)

	for _, on := range []bool{false, true} {
		svc := service.New(st, e, service.WithClock(func() time.Time { return now }),
			service.WithSyncReinforce(), service.WithNewerFirst(on))
		res, err := svc.Recall(ctx, service.RecallInput{
			Namespace: "ns", Query: "rerank timeout default is three seconds", Limit: 10,
			IncludeLinked: true, NoReinforce: true, MinScore: 0.05,
		})
		if err != nil {
			t.Fatalf("recall: %v", err)
		}
		want := "old"
		if on {
			want = "new"
		}
		ids := make([]string, 0, len(res))
		for _, r := range res {
			ids = append(ids, r.Memory.ID)
		}
		if len(ids) != 3 || ids[0] != want {
			t.Errorf("newer first %v: got %v, want all three with %q on top", on, ids, want)
		}
	}
}
