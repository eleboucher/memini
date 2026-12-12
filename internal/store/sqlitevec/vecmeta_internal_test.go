package sqlitevec

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	sqlitevec "github.com/asg017/sqlite-vec-go-bindings/ncruces"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

func vecPut(t *testing.T, s *Store, m *memory.Memory) {
	t.Helper()
	now := time.Now().UTC()
	m.CreatedAt, m.UpdatedAt, m.LastAccessedAt = now, now, now
	if m.Tier == "" {
		m.Tier = memory.TierSemantic
	}
	if err := s.Upsert(context.Background(), m); err != nil {
		t.Fatalf("upsert %s: %v", m.ID, err)
	}
}

func vecSearchIDs(t *testing.T, s *Store, ns string, vec []float32, f store.Filter, k int) []string {
	t.Helper()
	res, err := s.VectorSearch(context.Background(), ns, vec, f, k)
	if err != nil {
		t.Fatalf("vector search: %v", err)
	}
	ids := make([]string, len(res))
	for i, r := range res {
		ids[i] = r.Memory.ID
	}
	return ids
}

func migrateVec(t *testing.T, s *Store, withMeta bool) int64 {
	t.Helper()
	n, err := s.MigrateVecMetadata(context.Background(), withMeta, nil)
	if err != nil {
		t.Fatalf("migrate vec-metadata: %v", err)
	}
	return n
}

// assertVecMetaInSync fails when any vector row's metadata disagrees with its
// memory: the check Open repairs, run without repairing.
func assertVecMetaInSync(t *testing.T, s *Store, after string) {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), `SELECT count(*) FROM vec_memories v JOIN memories m ON m.rowid = v.rowid
		WHERE (v.tier, v.superseded, v.expires_at, v.valid_to) IS NOT (`+vecMetaValuesSQL+`)`).Scan(&n); err != nil {
		t.Fatalf("check: %v", err)
	}
	if n != 0 {
		t.Fatalf("after %s: %d vector rows disagree with their memory", after, n)
	}
}

// A store nobody migrated keeps the two-column vector table; migrating twice
// copies once, and --undo goes back to the original shape with the vectors.
func TestMigrateVecMetadataRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	s, err := Open(t.Context(), path, 4)
	if err != nil {
		t.Fatal(err)
	}
	if s.HasVecMetadata() {
		t.Fatal("a fresh store must not have the metadata columns")
	}
	vecPut(t, s, &memory.Memory{ID: "a", Namespace: "ns", Content: "a", Embedding: []float32{1, 0, 0, 0}})
	vecPut(t, s, &memory.Memory{ID: "b", Namespace: "ns", Content: "b"})
	if n := migrateVec(t, s, true); n != 1 || !s.HasVecMetadata() {
		t.Fatalf("migrate copied %d vectors, has=%v; want 1, true", n, s.HasVecMetadata())
	}
	if n := migrateVec(t, s, true); n != 0 {
		t.Fatalf("second migrate copied %d, want 0", n)
	}
	assertVecMetaInSync(t, s, "migrate")
	_ = s.Close()
	s, err = Open(t.Context(), path, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if !s.HasVecMetadata() {
		t.Fatal("reopen lost the migration")
	}
	if got := vecSearchIDs(t, s, "ns", []float32{1, 0, 0, 0}, store.Filter{}, 5); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("migrated search = %v", got)
	}
	if n := migrateVec(t, s, false); n != 1 || s.HasVecMetadata() {
		t.Fatalf("undo copied %d vectors, has=%v; want 1, false", n, s.HasVecMetadata())
	}
	if got := vecSearchIDs(t, s, "ns", []float32{1, 0, 0, 0}, store.Filter{}, 5); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("search after undo = %v", got)
	}
}

// More than sqlite-vec's largest window of tombstones and other-tier rows sit
// nearer the query than the one live semantic row. The post-filtered search
// cannot reach it; the migrated one skips them inside the scan.
func TestVecMetadataFindsTheLiveRowPastTheWindow(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "m.db"), 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	now := time.Now().UnixMilli()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	near, _ := sqlitevec.SerializeFloat32([]float32{1, 0, 0, 0})
	for i := range maxVecK + 100 {
		tier, sup := "semantic", any("x")
		if i%2 == 0 {
			tier, sup = "episodic", nil
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO memories(rowid, id, namespace, tier, content, created_at, updated_at, last_accessed_at, superseded_by)
			VALUES (?,?,?,?,?,?,?,?,?)`, i+1, fmt.Sprintf("d%05d", i), "ns", tier, "c", now, now, now, sup); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO vec_memories(rowid, namespace, embedding) VALUES (?,?,?)`, i+1, "ns", near); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	vecPut(t, s, &memory.Memory{ID: "live", Namespace: "ns", Content: "live", Embedding: []float32{0, 1, 0, 0}})

	f := store.Filter{Tiers: []memory.Tier{memory.TierSemantic}, Now: time.Now()}
	if got := vecSearchIDs(t, s, "ns", []float32{1, 0, 0, 0}, f, 1); len(got) != 0 {
		t.Fatalf("unmigrated search = %v; this test expects the window to miss the live row", got)
	}
	migrateVec(t, s, true)
	if got := vecSearchIDs(t, s, "ns", []float32{1, 0, 0, 0}, f, 1); !slices.Equal(got, []string{"live"}) {
		t.Fatalf("migrated search = %v, want [live]", got)
	}
}

// Every write that changes a memory's tier or liveness keeps the vector row's
// metadata in step, and the search follows it.
func TestVecMetadataFollowsEveryWrite(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "m.db"), 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	migrateVec(t, s, true)
	q := []float32{1, 0, 0, 0}
	live := func() []string { return vecSearchIDs(t, s, "ns", q, store.Filter{Now: time.Now()}, 5) }
	semantic := func() []string {
		return vecSearchIDs(t, s, "ns", q, store.Filter{Tiers: []memory.Tier{memory.TierSemantic}, Now: time.Now()}, 5)
	}

	vecPut(t, s, &memory.Memory{ID: "a", Namespace: "ns", Content: "a", Embedding: q})
	assertVecMetaInSync(t, s, "insert")
	if err := s.SetSuperseded(ctx, "ns", "a", "b"); err != nil {
		t.Fatal(err)
	}
	assertVecMetaInSync(t, s, "SetSuperseded")
	if got := live(); len(got) != 0 {
		t.Fatalf("tombstoned row returned: %v", got)
	}
	if err := s.Restore(ctx, "ns", "a"); err != nil {
		t.Fatal(err)
	}
	assertVecMetaInSync(t, s, "Restore")
	if got := live(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("restored row missing: %v", got)
	}
	past := time.Now().Add(-time.Hour)
	if err := s.Retier(ctx, "ns", "a", memory.TierEpisodic, &past); err != nil {
		t.Fatal(err)
	}
	assertVecMetaInSync(t, s, "Retier")
	if got := vecSearchIDs(t, s, "ns", q, store.Filter{IncludeExpired: true}, 5); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("expired row with IncludeExpired: %v", got)
	}
	if got := live(); len(got) != 0 {
		t.Fatalf("expired row returned: %v", got)
	}
	future := time.Now().Add(time.Hour)
	if err := s.Reinforce(ctx, "ns", []string{"a"}, time.Now(), &future); err != nil {
		t.Fatal(err)
	}
	assertVecMetaInSync(t, s, "Reinforce")
	if got := live(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("reinforced row missing: %v", got)
	}
	if got := semantic(); len(got) != 0 {
		t.Fatalf("episodic row returned for a semantic filter: %v", got)
	}
	if err := s.Retier(ctx, "ns", "a", memory.TierSemantic, nil); err != nil {
		t.Fatal(err)
	}
	if got := semantic(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("retiered row missing: %v", got)
	}
	if err := s.MarkContradicted(ctx, "ns", "a", "c", 0.1, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	assertVecMetaInSync(t, s, "MarkContradicted")
	if got := live(); len(got) != 0 {
		t.Fatalf("contradicted row returned: %v", got)
	}
	if got := vecSearchIDs(t, s, "ns", q, store.Filter{AsOf: time.Now().Add(-2 * time.Minute)}, 5); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("time-travel search lost the contradicted row: %v", got)
	}
	if err := s.ApplyVerdict(ctx, "ns", "a", store.Verdict{State: memory.ValidationConfirmed, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	assertVecMetaInSync(t, s, "ApplyVerdict confirm")
	if got := live(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("confirmed row missing: %v", got)
	}
	if err := s.ApplyVerdict(ctx, "ns", "a", store.Verdict{State: memory.ValidationInvalid, Reason: "wrong", At: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	assertVecMetaInSync(t, s, "ApplyVerdict invalid")
	if got := live(); len(got) != 0 {
		t.Fatalf("invalidated row returned: %v", got)
	}
	if err := s.ApplyVerdict(ctx, "ns", "a", store.Verdict{State: memory.ValidationConfirmed, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	assertVecMetaInSync(t, s, "ApplyVerdict reopen")
	if got := live(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("reopened row missing: %v", got)
	}
	if _, err := s.Reassign(ctx, "ns", []string{"a"}, "other"); err != nil {
		t.Fatal(err)
	}
	assertVecMetaInSync(t, s, "Reassign")
	vecPut(t, s, &memory.Memory{ID: "a", Namespace: "other", Content: "a2", Embedding: q})
	assertVecMetaInSync(t, s, "update")
	if got := vecSearchIDs(t, s, "other", q, store.Filter{Now: time.Now()}, 5); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("updated row missing: %v", got)
	}
	vecPut(t, s, &memory.Memory{ID: "v", Namespace: "other", Content: "vectorless", EmbedState: string(store.RepairPending)})
	if ok, err := s.SetEmbeddingIfUnchanged(ctx, "other", "v", memory.Fingerprint("vectorless"), q, store.RepairNone); err != nil || !ok {
		t.Fatalf("repair embedding: ok=%v err=%v", ok, err)
	}
	assertVecMetaInSync(t, s, "SetEmbeddingIfUnchanged")
}

// A release that predates the columns can still tombstone, restore, retier
// and slide the expiry of a memory in a migrated store. The trigger queues
// each change, and the next Open (or the next write of this release) copies it
// onto the vector row. That release cannot insert a vector at all.
func TestVecMetadataAndAnOlderRelease(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "m.db")
	s, err := Open(ctx, path, 4)
	if err != nil {
		t.Fatal(err)
	}
	q := []float32{1, 0, 0, 0}
	vecPut(t, s, &memory.Memory{ID: "a", Namespace: "ns", Content: "a", Embedding: q})
	if err := s.SetSuperseded(ctx, "ns", "a", "b"); err != nil {
		t.Fatal(err)
	}
	migrateVec(t, s, true)
	// The statements an older release's Restore, Retier and Reinforce run.
	for _, stmt := range []string{
		`UPDATE memories SET superseded_by=NULL, valid_to=NULL WHERE id='a'`,
		`UPDATE memories SET tier='episodic', expires_at=1 WHERE id='a'`,
		fmt.Sprintf(`UPDATE memories SET access_count = access_count + 1, last_accessed_at = 1,
			expires_at = CASE WHEN expires_at IS NOT NULL THEN %d ELSE expires_at END WHERE id='a'`,
			time.Now().Add(time.Hour).UnixMilli()),
	} {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	blob, _ := sqlitevec.SerializeFloat32(q)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO vec_memories(rowid, namespace, embedding) VALUES (99, 'ns', ?)`, blob); err == nil {
		t.Fatal("an insert without the metadata columns succeeded; the upgrading notes say it fails")
	}
	episodic := store.Filter{Tiers: []memory.Tier{memory.TierEpisodic}, Now: time.Now()}
	if got := vecSearchIDs(t, s, "ns", q, episodic, 5); len(got) != 0 {
		t.Fatalf("the queued change reached the vector row before a drain: %v", got)
	}
	_ = s.Close()
	s, err = Open(ctx, path, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	assertVecMetaInSync(t, s, "reopen")
	if got := vecSearchIDs(t, s, "ns", q, episodic, 5); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("after reopen = %v, want [a]", got)
	}
}

// On a partition larger than sqlite-vec's largest window, the migrated search
// returns the same memories as the unmigrated one for every filter recall
// sends, including the ones the columns cover fully (scan window k).
func TestVecMetadataSameResultsAsPostFilter(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "m.db"), 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	rng := rand.New(rand.NewPCG(3, 4))
	randVec := func() []float32 {
		v := make([]float32, 8)
		for i := range v {
			v[i] = float32(rng.NormFloat64())
		}
		return v
	}
	now := time.Now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	tiers := []string{"episodic", "episodic", "semantic", "procedural", "working"}
	for i := range maxVecK + 1000 {
		var sup, exp, vto any
		switch i % 7 {
		case 1:
			sup = "x"
		case 2:
			exp = now.Add(-time.Hour).UnixMilli()
		case 3:
			vto = now.Add(-time.Minute).UnixMilli()
		case 4:
			exp = now.Add(time.Hour).UnixMilli()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO memories(rowid, id, namespace, tier, content, metadata, created_at, updated_at, last_accessed_at, superseded_by, expires_at, valid_to)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, i+1, fmt.Sprintf("r%05d", i), "ns", tiers[i%len(tiers)], "c",
			fmt.Sprintf(`{"session":"s%d"}`, i%3), now.UnixMilli(), now.UnixMilli(), now.UnixMilli(), sup, exp, vto); err != nil {
			t.Fatal(err)
		}
		blob, _ := sqlitevec.SerializeFloat32(randVec())
		if _, err := tx.ExecContext(ctx, `INSERT INTO vec_memories(rowid, namespace, embedding) VALUES (?,?,?)`, i+1, "ns", blob); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	filters := []store.Filter{
		{Now: now},
		{Now: now, Tiers: []memory.Tier{memory.TierSemantic, memory.TierProcedural}},
		{Now: now, Tiers: []memory.Tier{memory.TierWorking}},
		{Now: now, IncludeExpired: true},
		{Now: now, IncludeSuperseded: true},
		{Now: now, ExcludeMetadata: map[string]string{"session": "s1"}},
		{Now: now, AsOf: now.Add(-2 * time.Minute)},
	}
	queries := make([][]float32, 5)
	for i := range queries {
		queries[i] = randVec()
	}
	before := make([][]string, 0, len(filters)*len(queries))
	for _, f := range filters {
		for _, q := range queries {
			before = append(before, vecSearchIDs(t, s, "ns", q, f, 50))
		}
	}
	migrateVec(t, s, true)
	i := 0
	for fi, f := range filters {
		for _, q := range queries {
			if got := vecSearchIDs(t, s, "ns", q, f, 50); !slices.Equal(got, before[i]) {
				t.Errorf("filter %d: migrated %v, unmigrated %v", fi, got, before[i])
			}
			i++
		}
	}
}

// TestMeasureVecMetadataMigration times the migration, the open-time check and
// a vector query on a selective filter before and after. It is a measurement,
// not a check, so it runs only when MEMINI_VEC_MEASURE_ROWS says how many rows
// to generate in one namespace (MEMINI_VEC_MEASURE_DIMS wide, 64 when unset):
// 1 in 100 rows semantic, the rest episodic, 1 in 5 tombstoned.
//
//	MEMINI_VEC_MEASURE_ROWS=100000 go test ./internal/store/sqlitevec -run TestMeasureVecMetadataMigration -v -timeout 60m
func TestMeasureVecMetadataMigration(t *testing.T) {
	total, _ := strconv.Atoi(os.Getenv("MEMINI_VEC_MEASURE_ROWS"))
	if total <= 0 {
		t.Skip("set MEMINI_VEC_MEASURE_ROWS to run")
	}
	dims := 64
	if v := os.Getenv("MEMINI_VEC_MEASURE_DIMS"); v != "" {
		dims, _ = strconv.Atoi(v)
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "measure.db")
	s, err := Open(ctx, path, dims)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	rng := rand.New(rand.NewPCG(1, 2))
	randVec := func() []float32 {
		v := make([]float32, dims)
		for i := range v {
			v[i] = float32(rng.NormFloat64())
		}
		return v
	}
	nowMs := time.Now().UnixMilli()
	for from := 0; from < total; from += 10000 {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := from; i < min(from+10000, total); i++ {
			tier := "episodic"
			if i%100 == 0 {
				tier = "semantic"
			}
			var sup any
			if i%5 == 1 {
				sup = "x"
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO memories(rowid, id, namespace, tier, content, created_at, updated_at, last_accessed_at, superseded_by)
				VALUES (?,?,?,?,?,?,?,?,?)`, i+1, fmt.Sprintf("m%08d", i), "ns", tier, "c", nowMs, nowMs, nowMs, sup); err != nil {
				t.Fatal(err)
			}
			blob, _ := sqlitevec.SerializeFloat32(randVec())
			if _, err := tx.ExecContext(ctx, `INSERT INTO vec_memories(rowid, namespace, embedding) VALUES (?,?,?)`, i+1, "ns", blob); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	queries := make([][]float32, 5)
	for i := range queries {
		queries[i] = randVec()
	}
	timeQueries := func(f store.Filter) (median time.Duration, rows int) {
		ds := make([]time.Duration, 0, 3*len(queries))
		for range 3 {
			for _, q := range queries {
				st := time.Now()
				res, err := s.VectorSearch(ctx, "ns", q, f, 50)
				if err != nil {
					t.Fatal(err)
				}
				ds = append(ds, time.Since(st))
				rows += len(res)
			}
		}
		slices.Sort(ds)
		return ds[len(ds)/2], rows
	}
	filters := []struct {
		name string
		f    store.Filter
	}{
		{"semantic only", store.Filter{Tiers: []memory.Tier{memory.TierSemantic}, Now: time.Now()}},
		{"all tiers", store.Filter{Now: time.Now()}},
	}
	for _, fl := range filters {
		med, n := timeQueries(fl.f)
		t.Logf("before: %s: median %v, %d rows over 15 queries (k=50)", fl.name, med, n)
	}
	start := time.Now()
	n, err := s.MigrateVecMetadata(ctx, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("rows=%d dims=%d: migration copied %d vectors in %v", total, dims, n, time.Since(start).Round(time.Millisecond))
	for _, fl := range filters {
		med, n := timeQueries(fl.f)
		t.Logf("after: %s: median %v, %d rows over 15 queries (k=50)", fl.name, med, n)
	}
	start = time.Now()
	if err := s.openVecMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("open-time step on the migrated store: %v", time.Since(start))
	start = time.Now()
	if err := s.Reinforce(ctx, "ns", []string{"m00000000", "m00000002", "m00000004"}, time.Now(), new(time.Now().Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	t.Logf("reinforce of 3 memories with an expiry slide: %v", time.Since(start))
}
