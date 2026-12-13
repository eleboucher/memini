//go:build integration

package postgres_test

import (
	"context"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/eleboucher/memini/internal/store/postgres"
)

// TestEmbeddingWidthReportsTheCreatedColumn checks that reopening a database
// at another dimensionality (with WithVectorResize, since Open otherwise
// refuses it) reports the width the table was created with, not the one passed
// to Open.
func TestEmbeddingWidthReportsTheCreatedColumn(t *testing.T) {
	dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MEMINI_TEST_POSTGRES_DSN to run Postgres integration tests")
	}
	ctx := context.Background()
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		t.Fatalf("this test needs a URL-form DSN to derive a scratch database, got %q", dsn)
	}
	const scratch = "memini_test_embed_width"

	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := admin.Exec(ctx, `DROP DATABASE IF EXISTS `+scratch+` WITH (FORCE)`); err != nil {
		t.Fatalf("drop stale scratch database: %v", err)
	}
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+scratch); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, `DROP DATABASE IF EXISTS `+scratch+` WITH (FORCE)`)
		_ = admin.Close(ctx)
	})
	u.Path = "/" + scratch

	for _, dims := range []int{8, 16} {
		// Opening at another width is refused unless the caller will switch it.
		st, err := postgres.Open(ctx, u.String(), dims, postgres.WithVectorResize())
		if err != nil {
			t.Fatalf("open at %d dims: %v", dims, err)
		}
		width, err := st.EmbeddingWidth(ctx)
		_ = st.Close()
		if err != nil {
			t.Fatalf("EmbeddingWidth: %v", err)
		}
		if width != 8 {
			t.Fatalf("opened at %d dims: EmbeddingWidth = %d, want the created width 8", dims, width)
		}
	}
}
