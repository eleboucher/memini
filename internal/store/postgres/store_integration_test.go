//go:build integration

package postgres_test

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eleboucher/memini/internal/store/postgres"
	"github.com/eleboucher/memini/internal/store/storetest"
)

// TestConformance runs the shared store conformance suite against a real
// Postgres+VectorChord instance. Set MEMINI_TEST_POSTGRES_DSN to enable it
// (CI provides a vchord-postgres service); it skips otherwise.
func TestConformance(t *testing.T) {
	dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MEMINI_TEST_POSTGRES_DSN to run Postgres integration tests")
	}
	st, err := postgres.Open(context.Background(), dsn, 8)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	storetest.Run(t, st, 8)
}

// TestMigrateRenamesProjectMapToPins seeds a scratch database with the
// pre-rename project_map table and checks Open renames it in place: the
// seeded row is readable through GetPins (the table is not recreated empty
// next to a stray), the index is renamed, and no project_map remains. It
// runs in its own database because the shared test database has already
// been migrated, which would mask the rename path.
func TestMigrateRenamesProjectMapToPins(t *testing.T) {
	dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MEMINI_TEST_POSTGRES_DSN to run Postgres integration tests")
	}
	ctx := context.Background()

	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		t.Fatalf("this test needs a URL-form DSN to derive a scratch database, got %q", dsn)
	}
	const scratch = "memini_test_pins_rename"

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
	scratchDSN := u.String()

	seedConn, err := pgx.Connect(ctx, scratchDSN)
	if err != nil {
		t.Fatalf("connect scratch: %v", err)
	}
	seed := []string{
		`CREATE TABLE project_map (
			key        text PRIMARY KEY,
			namespace  text NOT NULL,
			note       text NOT NULL DEFAULT '',
			created_by text NOT NULL DEFAULT '',
			created_at timestamptz NOT NULL,
			updated_at timestamptz NOT NULL
		)`,
		`CREATE INDEX idx_project_map_ns ON project_map(namespace)`,
		`INSERT INTO project_map (key, namespace, note, created_by, created_at, updated_at)
		 VALUES ('remote:github.com/acme/phoenix', 'acme/phoenix', 'seeded before rename', 'kit',
			'2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
	}
	for _, q := range seed {
		if _, err := seedConn.Exec(ctx, q); err != nil {
			t.Fatalf("seed %q: %v", q, err)
		}
	}
	if err := seedConn.Close(ctx); err != nil {
		t.Fatalf("close seed conn: %v", err)
	}

	st, err := postgres.Open(ctx, scratchDSN, 8)
	if err != nil {
		t.Fatalf("open pre-rename database: %v", err)
	}
	defer func() { _ = st.Close() }()

	got, err := st.GetPins(ctx, []string{"remote:github.com/acme/phoenix"})
	if err != nil {
		t.Fatalf("GetPins: %v", err)
	}
	if len(got) != 1 || got[0].Namespace != "acme/phoenix" || got[0].CreatedBy != "kit" {
		t.Fatalf("GetPins = %+v, want the seeded pre-rename row", got)
	}

	check, err := pgx.Connect(ctx, scratchDSN)
	if err != nil {
		t.Fatalf("connect for schema checks: %v", err)
	}
	defer func() { _ = check.Close(ctx) }()
	for name, wantPresent := range map[string]bool{
		"project_map": false, "pins": true,
		"idx_project_map_ns": false, "idx_pins_ns": true,
	} {
		var reg *string
		if err := check.QueryRow(ctx, `SELECT to_regclass($1)::text`, name).Scan(&reg); err != nil {
			t.Fatalf("to_regclass(%s): %v", name, err)
		}
		if present := reg != nil; present != wantPresent {
			t.Errorf("relation %q present = %v, want %v", name, present, wantPresent)
		}
	}

	// Rollback window: an old binary re-creates project_map next to pins and
	// writes into it. The next Open folds the stray's rows into pins — the
	// stray wins on a key conflict (the later write, PutPins' last-write-wins
	// rule) while created_at/created_by keep the pins row's values — and
	// drops the stray, so no pin silently vanishes.
	stray := []string{
		`CREATE TABLE project_map (
			key        text PRIMARY KEY,
			namespace  text NOT NULL,
			note       text NOT NULL DEFAULT '',
			created_by text NOT NULL DEFAULT '',
			created_at timestamptz NOT NULL,
			updated_at timestamptz NOT NULL
		)`,
		`INSERT INTO project_map VALUES ('remote:github.com/acme/phoenix', 'acme/phoenix2',
			'rollback re-pin', 'alex', '2026-02-01T00:00:00Z', '2026-02-01T00:00:00Z')`,
		`INSERT INTO project_map VALUES ('path:/home/kit/dev/widgets', 'acme/widgets',
			'rollback new pin', 'alex', '2026-02-01T00:00:00Z', '2026-02-01T00:00:00Z')`,
	}
	for _, q := range stray {
		if _, err := check.Exec(ctx, q); err != nil {
			t.Fatalf("seed stray %q: %v", q, err)
		}
	}

	st2, err := postgres.Open(ctx, scratchDSN, 8)
	if err != nil {
		t.Fatalf("re-open with stray project_map: %v", err)
	}
	defer func() { _ = st2.Close() }()

	got2, err := st2.GetPins(ctx, []string{"remote:github.com/acme/phoenix", "path:/home/kit/dev/widgets"})
	if err != nil {
		t.Fatalf("GetPins after fold: %v", err)
	}
	if len(got2) != 2 {
		t.Fatalf("GetPins after fold returned %d pins, want 2: %+v", len(got2), got2)
	}
	for _, p := range got2 {
		switch p.Key {
		case "remote:github.com/acme/phoenix":
			if p.Namespace != "acme/phoenix2" || p.Note != "rollback re-pin" {
				t.Errorf("conflicting key = %+v, want the stray's later write to win", p)
			}
			if p.CreatedBy != "kit" {
				t.Errorf("conflicting key created_by = %q, want the pins row's provenance preserved", p.CreatedBy)
			}
		case "path:/home/kit/dev/widgets":
			if p.Namespace != "acme/widgets" {
				t.Errorf("new stray key = %+v, want folded in", p)
			}
		}
	}
	var reg *string
	if err := check.QueryRow(ctx, `SELECT to_regclass('project_map')::text`).Scan(&reg); err != nil {
		t.Fatalf("to_regclass(project_map) after fold: %v", err)
	}
	if reg != nil {
		t.Error("stray project_map still exists after migrate; want it folded and dropped")
	}
}

// TestOpenAddsProvenanceColumns opens a database whose memories table predates
// the provenance columns and checks Open adds them and old rows read back with
// zero values. It runs in its own database because the shared test database has
// already been migrated.
func TestOpenAddsProvenanceColumns(t *testing.T) {
	dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MEMINI_TEST_POSTGRES_DSN to run Postgres integration tests")
	}
	ctx := context.Background()

	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		t.Fatalf("this test needs a URL-form DSN to derive a scratch database, got %q", dsn)
	}
	const scratch = "memini_test_provenance_columns"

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
	scratchDSN := u.String()

	st, err := postgres.Open(ctx, scratchDSN, 8)
	if err != nil {
		t.Fatalf("open scratch database: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close scratch database: %v", err)
	}

	conn, err := pgx.Connect(ctx, scratchDSN)
	if err != nil {
		t.Fatalf("connect scratch: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	for _, col := range []string{"authorship", "citations", "validated_at", "validated_hash", "validation_state"} {
		if _, err := conn.Exec(ctx, `ALTER TABLE memories DROP COLUMN `+col); err != nil {
			t.Fatalf("drop %s: %v", col, err)
		}
	}
	if _, err := conn.Exec(ctx, `INSERT INTO memories
		(id, namespace, tier, content, created_at, updated_at, last_accessed_at)
		VALUES ('m1', 'team', 'semantic', 'written before provenance columns',
			'2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}
	st2, err := postgres.Open(ctx, scratchDSN, 8)
	if err != nil {
		t.Fatalf("open pre-provenance database: %v", err)
	}
	defer func() { _ = st2.Close() }()
	storetest.AssertLegacyMemory(t, st2, "team", "m1")
}

func TestMigrateWaitsForAdvisoryLock(t *testing.T) {
	dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MEMINI_TEST_POSTGRES_DSN to run Postgres integration tests")
	}
	ctx := context.Background()
	holder, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = holder.Close(ctx) }()
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_lock($1)`, postgres.MigrateLockKey); err != nil {
		t.Fatalf("take lock: %v", err)
	}

	type result struct {
		st  *postgres.Store
		err error
	}
	done := make(chan result, 1)
	go func() {
		st, err := postgres.Open(ctx, dsn, 8)
		done <- result{st, err}
	}()

	select {
	case r := <-done:
		if r.st != nil {
			_ = r.st.Close()
		}
		t.Fatalf("Open returned (err=%v) while another session held the migrate lock", r.err)
	case <-time.After(500 * time.Millisecond):
	}

	if _, err := holder.Exec(ctx, `SELECT pg_advisory_unlock($1)`, postgres.MigrateLockKey); err != nil {
		t.Fatalf("release lock: %v", err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("Open after release: %v", r.err)
		}
		defer func() { _ = r.st.Close() }()
	case <-time.After(30 * time.Second):
		t.Fatal("Open did not finish after the lock was released")
	}

	// Open must not leave the lock held. Other packages' Open calls on the same
	// database can briefly hold it, so retry for a few seconds.
	var free bool
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := holder.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, postgres.MigrateLockKey).Scan(&free); err != nil {
			t.Fatalf("try lock: %v", err)
		}
		if free || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !free {
		t.Fatal("lock still held after Open returned")
	}
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_unlock($1)`, postgres.MigrateLockKey); err != nil {
		t.Fatalf("release lock: %v", err)
	}
}
