//go:build integration

package postgres_test

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/postgres"
)

// scratchDSN creates an empty database beside the one MEMINI_TEST_POSTGRES_DSN
// names, drops it when the test ends, and returns its DSN.
func scratchDSN(t *testing.T, name string) string {
	t.Helper()
	dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MEMINI_TEST_POSTGRES_DSN to run Postgres integration tests")
	}
	ctx := context.Background()
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		t.Fatalf("this test needs a URL-form DSN to derive a scratch database, got %q", dsn)
	}
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := admin.Exec(ctx, `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`); err != nil {
		t.Fatalf("drop stale scratch database: %v", err)
	}
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`)
		_ = admin.Close(ctx)
	})
	u.Path = "/" + name
	return u.String()
}

// TestKeywordRankSetting runs the keyword leg under each ranking setting over
// the same two rows: a short memory that is mostly the query term, and a long
// one that repeats the term among unrelated words. bm25 and ts_rank count
// occurrences and ignore length, so the long row wins; ts_rank_cd divided by
// document length (normalization 2) puts the short row first.
func TestKeywordRankSetting(t *testing.T) {
	dsn := scratchDSN(t, "memini_test_keyword_rank")
	ctx := context.Background()
	now := time.Now().UTC()
	filler := strings.Repeat("alpha bravo charlie delta echo foxtrot golf hotel india juliet ", 12)

	for _, tc := range []struct {
		name  string
		opts  []postgres.Option
		first string
	}{
		{"bm25", nil, "long"},
		{"ts_rank", []postgres.Option{postgres.WithKeywordRank(postgres.KeywordRankTSRank, 0)}, "long"},
		{"ts_rank_cd by length", []postgres.Option{postgres.WithKeywordRank(postgres.KeywordRankTSRankCD, 2)}, "short"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := postgres.Open(ctx, dsn, 8, tc.opts...)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			defer func() { _ = st.Close() }()
			for id, content := range map[string]string{
				"short": "kubernetes rollout checklist",
				"long":  "kubernetes " + filler + " kubernetes " + filler + " kubernetes",
			} {
				if err := st.Upsert(ctx, &memory.Memory{
					ID: id, Namespace: "rank", Tier: memory.TierSemantic, Content: content,
					CreatedAt: now, UpdatedAt: now, LastAccessedAt: now,
				}); err != nil {
					t.Fatalf("upsert %s: %v", id, err)
				}
			}
			got, err := st.KeywordSearch(ctx, "rank", "kubernetes", store.Filter{Now: now}, 5)
			if err != nil {
				t.Fatalf("keyword search: %v", err)
			}
			if len(got) != 2 {
				t.Fatalf("got %d hits, want 2", len(got))
			}
			if got[0].Memory.ID != tc.first {
				t.Fatalf("first hit = %q (%.4f) then %q (%.4f), want %q first",
					got[0].Memory.ID, got[0].Score, got[1].Memory.ID, got[1].Score, tc.first)
			}
			if got[0].Score <= 0 {
				t.Fatalf("top score = %v, want a positive rank", got[0].Score)
			}
		})
	}
}
