package sqlitevec

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

func ftsPut(t *testing.T, s *Store, ns, id, content string) {
	t.Helper()
	now := time.Now().UTC()
	if err := s.Upsert(context.Background(), &memory.Memory{
		ID: id, Namespace: ns, Tier: memory.TierSemantic, Content: content,
		CreatedAt: now, UpdatedAt: now, LastAccessedAt: now,
	}); err != nil {
		t.Fatalf("upsert %s: %v", id, err)
	}
}

func ftsSearchIDs(t *testing.T, s *Store, ns, query string) []string {
	t.Helper()
	res, err := s.KeywordSearch(context.Background(), ns, query, store.Filter{}, 50)
	if err != nil {
		t.Fatalf("keyword search: %v", err)
	}
	ids := make([]string, len(res))
	for i, r := range res {
		ids[i] = r.Memory.ID
	}
	sort.Strings(ids)
	return ids
}

// ftsMatchedIDs returns the ids of the rows the FTS index itself yields for a
// MATCH expression, with no join to memories narrowing them afterwards.
func ftsMatchedIDs(t *testing.T, s *Store, match string) []string {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(),
		`SELECT id FROM memories WHERE rowid IN (SELECT rowid FROM fts_memories WHERE fts_memories MATCH ?) ORDER BY id`, match)
	if err != nil {
		t.Fatalf("match: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan: %v", err)
		}
		ids = append(ids, id)
	}
	return ids
}

func openFTSStore(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(context.Background(), path, 4)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// A store nobody migrated keeps the three-column index and the statements that
// go with it.
func TestKeywordIndexHasNoNamespaceUntilMigrated(t *testing.T) {
	s := openFTSStore(t, filepath.Join(t.TempDir(), "m.db"))
	if s.HasFTSNamespace() {
		t.Fatal("a fresh store reports the namespace column")
	}
	ftsPut(t, s, "alpha", "a1", "blue green rollouts")
	var cols int
	if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info('fts_memories')`).Scan(&cols); err != nil {
		t.Fatalf("columns: %v", err)
	}
	if cols != 3 {
		t.Fatalf("fts_memories has %d columns, want 3", cols)
	}
}

// The point of the migration: before it the index matches a query in every
// namespace and the join discards the rest; after it the index itself yields
// only the asked namespace's rows. Search results are the same rows either way.
func TestMigrateFTSNamespaceKeepsResultsAndStopsMatchingOtherNamespaces(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m.db")
	s := openFTSStore(t, path)
	ftsPut(t, s, "alpha", "a1", "the deploy pipeline uses blue green rollouts")
	ftsPut(t, s, "alpha", "a2", "postgres pool is capped at forty")
	ftsPut(t, s, "alpha/sub", "s1", "blue green rollouts in the sub project")
	ftsPut(t, s, "beta", "b1", "blue green rollouts for the beta service")
	ftsPut(t, s, "", "e1", "blue green rollouts with no namespace")

	const query = "blue green rollouts"
	namespaces := []string{"alpha", "alpha/sub", "beta", ""}
	before := map[string][]string{}
	for _, ns := range namespaces {
		before[ns] = ftsSearchIDs(t, s, ns, query)
	}
	if got := ftsMatchedIDs(t, s, ftsQuery(query, false)); len(got) != 4 {
		t.Fatalf("unmigrated index matched %v, want the rows of all four namespaces", got)
	}

	var progressed int64
	n, err := s.MigrateFTSNamespace(ctx, func(done, _ int64) { progressed = done })
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if n != 5 || progressed != 5 {
		t.Fatalf("migrated %d rows (progress %d), want 5", n, progressed)
	}
	if again, err := s.MigrateFTSNamespace(ctx, nil); err != nil || again != 0 {
		t.Fatalf("second migrate = %d, %v; want a no-op", again, err)
	}

	check := func(s *Store) {
		t.Helper()
		for _, ns := range namespaces {
			if got := ftsSearchIDs(t, s, ns, query); !slices.Equal(got, before[ns]) {
				t.Errorf("namespace %q: results %v after the migration, want %v", ns, got, before[ns])
			}
			if got := ftsMatchedIDs(t, s, ftsNamespaceMatch(ns, ftsQuery(query, false))); !slices.Equal(got, before[ns]) {
				t.Errorf("namespace %q: the index matched %v, want only %v", ns, got, before[ns])
			}
		}
	}
	check(s)

	// Writes and moves keep the column right.
	ftsPut(t, s, "beta", "b2", "more blue green rollouts")
	if _, err := s.Reassign(ctx, "alpha", []string{"a1"}, "beta"); err != nil {
		t.Fatalf("reassign: %v", err)
	}
	before["beta"] = []string{"a1", "b1", "b2"}
	before["alpha"] = nil
	check(s)

	_ = s.Close()
	reopened := openFTSStore(t, path)
	if !reopened.HasFTSNamespace() {
		t.Fatal("reopened store does not report the namespace column")
	}
	check(reopened)
}

// The namespace token carries a weight of zero, so narrowing the match adds
// nothing to a row's score: it is what the same table gives the bare query.
func TestFTSNamespaceFilterDoesNotChangeTheScore(t *testing.T) {
	ctx := context.Background()
	s := openFTSStore(t, filepath.Join(t.TempDir(), "m.db"))
	ftsPut(t, s, "alpha", "a1", "the deploy pipeline uses blue green rollouts")
	ftsPut(t, s, "alpha", "a2", "green tea and blue cheese and a good many more words than the other one")
	ftsPut(t, s, "beta", "b1", "blue whales")
	if _, err := s.MigrateFTSNamespace(ctx, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	res, err := s.KeywordSearch(ctx, "alpha", "blue green", store.Filter{}, 10)
	if err != nil || len(res) != 2 {
		t.Fatalf("search: %d results, %v", len(res), err)
	}
	for _, r := range res {
		var bare float64
		if err := s.db.QueryRowContext(ctx, `SELECT -bm25(fts_memories) FROM fts_memories
			WHERE fts_memories MATCH ? AND rowid = (SELECT rowid FROM memories WHERE id = ?)`,
			ftsQuery("blue green", false), r.Memory.ID).Scan(&bare); err != nil {
			t.Fatalf("bare score: %v", err)
		}
		if r.Score != bare {
			t.Errorf("%s: score %v with the namespace filter, %v without", r.Memory.ID, r.Score, bare)
		}
	}
}

// A binary that does not know the column still writes to a migrated store: its
// inserts leave the token empty and its moves leave the old one. Opening the
// store repairs both, so the filtered query finds those rows.
func TestOpenRepairsNamespaceTokensAnOlderBinaryLeft(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m.db")
	s := openFTSStore(t, path)
	ftsPut(t, s, "alpha", "a1", "blue green rollouts")
	if _, err := s.MigrateFTSNamespace(ctx, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	s.ftsNamespace = false // write the way an older binary does
	ftsPut(t, s, "alpha", "a2", "more blue green rollouts")
	if _, err := s.Reassign(ctx, "alpha", []string{"a1"}, "beta"); err != nil {
		t.Fatalf("reassign: %v", err)
	}
	s.ftsNamespace = true
	if got := ftsSearchIDs(t, s, "alpha", "rollouts"); len(got) != 0 {
		t.Fatalf("precondition: the unrepaired row was found: %v", got)
	}
	_ = s.Close()

	reopened := openFTSStore(t, path)
	if got := ftsSearchIDs(t, reopened, "alpha", "rollouts"); !slices.Equal(got, []string{"a2"}) {
		t.Errorf("alpha after reopening = %v, want [a2]", got)
	}
	if got := ftsSearchIDs(t, reopened, "beta", "rollouts"); !slices.Equal(got, []string{"a1"}) {
		t.Errorf("beta after reopening = %v, want [a1]", got)
	}
	if n, err := reopened.syncFTSNamespace(ctx); err != nil || n != 0 {
		t.Errorf("second repair fixed %d rows (%v), want nothing left", n, err)
	}
}

// TestMeasureFTSNamespaceMigration times the migration and the keyword query
// on a generated store. It is a measurement, not a check, so it runs only when
// MEMINI_FTS_MEASURE_ROWS says how many rows to generate, spread evenly over
// MEMINI_FTS_MEASURE_NAMESPACES namespaces (100 when unset):
//
//	MEMINI_FTS_MEASURE_ROWS=100000 go test ./internal/store/sqlitevec -run TestMeasureFTSNamespaceMigration -v -timeout 60m
func TestMeasureFTSNamespaceMigration(t *testing.T) {
	rowsEnv := os.Getenv("MEMINI_FTS_MEASURE_ROWS")
	if rowsEnv == "" {
		t.Skip("set MEMINI_FTS_MEASURE_ROWS to run")
	}
	total, err := strconv.Atoi(rowsEnv)
	if err != nil || total <= 0 {
		t.Fatalf("MEMINI_FTS_MEASURE_ROWS=%q", rowsEnv)
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "measure.db")
	s := openFTSStore(t, path)

	// Namespaces of equal size; 40 words a row from a 5000-word vocabulary,
	// drawn with a skew so some words are common and most are rare.
	const wordsPerRow, vocab = 40, 5000
	namespaces := 100
	if v := os.Getenv("MEMINI_FTS_MEASURE_NAMESPACES"); v != "" {
		if namespaces, err = strconv.Atoi(v); err != nil || namespaces <= 0 {
			t.Fatalf("MEMINI_FTS_MEASURE_NAMESPACES=%q", v)
		}
	}
	rng := rand.New(rand.NewPCG(1, 2))
	zipf := rand.NewZipf(rng, 1.1, 8, vocab-1)
	word := func() string { return "w" + strconv.FormatUint(zipf.Uint64(), 36) + "x" }
	start := time.Now()
	nowMs := time.Now().UnixMilli()
	for from := 0; from < total; from += 10000 {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := from; i < min(from+10000, total); i++ {
			var b strings.Builder
			for w := range wordsPerRow {
				if w > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(word())
			}
			ns := fmt.Sprintf("team/project-%04d", i%namespaces)
			res, err := tx.ExecContext(ctx, `INSERT INTO memories
				(id, namespace, tier, content, created_at, updated_at, last_accessed_at)
				VALUES (?,?,?,?,?,?,?)`, fmt.Sprintf("m%08d", i), ns, "semantic", b.String(), nowMs, nowMs, nowMs)
			if err != nil {
				t.Fatal(err)
			}
			rowID, _ := res.LastInsertId()
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO fts_memories(rowid, content, summary, tags) VALUES (?,?,?,?)`, rowID, b.String(), "", ""); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("rows=%d namespaces=%d generated in %v", total, namespaces, time.Since(start).Round(time.Millisecond))

	queries := make([]string, 20)
	for i := range queries {
		queries[i] = word() + " " + word() + " " + word() + " " + word() + " " + word()
	}
	timeQueries := func(s *Store) (median, worst time.Duration) {
		ds := make([]time.Duration, 0, 3*len(queries))
		for range 3 {
			for _, q := range queries {
				st := time.Now()
				if _, err := s.KeywordSearch(ctx, "team/project-0007", q, store.Filter{Now: time.Now()}, 50); err != nil {
					t.Fatalf("search: %v", err)
				}
				ds = append(ds, time.Since(st))
			}
		}
		slices.Sort(ds)
		return ds[len(ds)/2], ds[len(ds)-1]
	}
	med, worst := timeQueries(s)
	t.Logf("keyword query before migration: median %v, slowest %v (5 terms, 60 runs)", med, worst)

	size := func(p string) int64 {
		fi, err := os.Stat(p)
		if err != nil {
			return 0
		}
		return fi.Size()
	}
	if _, err := s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	dbBefore := size(path)
	start = time.Now()
	n, err := s.MigrateFTSNamespace(ctx, nil)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Logf("migration: %d rows in %v; database file %d MiB before, write-ahead log %d MiB after",
		n, time.Since(start).Round(time.Millisecond), dbBefore>>20, size(path+"-wal")>>20)

	med, worst = timeQueries(s)
	t.Logf("keyword query after migration: median %v, slowest %v", med, worst)

	start = time.Now()
	fixed, err := s.syncFTSNamespace(ctx)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	t.Logf("open-time namespace check on the migrated store: %v (%d rows fixed)", time.Since(start).Round(time.Millisecond), fixed)
}
