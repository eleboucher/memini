package bench

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/postgres"
)

// OpenPostgres opens the Postgres+VectorChord store for a benchmark run. It
// works in a scratch database created next to the one dsn names and dropped by
// cleanup, so a run starts from an empty store and leaves nothing behind in a
// database that other runs or tests share. dsn must be URL-form
// (postgres://...) and its role must be allowed to create databases.
func OpenPostgres(ctx context.Context, dsn string, dims int, opts ...postgres.Option) (st store.Store, cleanup func(), err error) {
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		return nil, nil, fmt.Errorf("bench: postgres DSN must be URL-form to derive a scratch database")
	}
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, nil, fmt.Errorf("bench: postgres connect: %w", err)
	}
	scratch := fmt.Sprintf("memini_bench_%d", time.Now().UnixNano())
	drop := func() {
		_, _ = admin.Exec(ctx, `DROP DATABASE IF EXISTS `+scratch+` WITH (FORCE)`)
		_ = admin.Close(ctx)
	}
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+scratch); err != nil {
		_ = admin.Close(ctx)
		return nil, nil, fmt.Errorf("bench: create scratch database: %w", err)
	}
	u.Path = "/" + scratch
	pg, err := postgres.Open(ctx, u.String(), dims, opts...)
	if err != nil {
		drop()
		return nil, nil, err
	}
	return pg, func() {
		_ = pg.Close()
		drop()
	}, nil
}
