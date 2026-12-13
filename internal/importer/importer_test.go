package importer_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/importer"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

func TestImportPreservesIDAndTimestamps(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	recs := []importer.Record{
		{ID: "keep-1", Namespace: "proj", Tier: memory.TierSemantic,
			Content: "durable fact", Importance: 0.7, CreatedAt: created, UpdatedAt: created},
		{ID: "", Content: "", Tier: memory.TierSemantic}, // empty content -> skipped
		{ID: "no-ns", Content: "needs default ns", Tier: memory.TierSemantic},
	}

	rep, err := importer.NewLocal(st, embedtest.New(32)).Import(ctx, recs,
		importer.Options{DefaultNamespace: "fallback"})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if rep.Total != 3 || rep.Imported != 2 || rep.Skipped != 1 {
		t.Fatalf("report = %+v, want total=3 imported=2 skipped=1", rep)
	}

	got, err := st.Get(ctx, "proj", "keep-1")
	if err != nil {
		t.Fatalf("Get keep-1: %v", err)
	}
	if !got.CreatedAt.Equal(created) {
		t.Errorf("CreatedAt = %v, want preserved %v", got.CreatedAt, created)
	}
	if got.Importance != 0.7 || got.Tier != memory.TierSemantic {
		t.Errorf("fields not preserved: %+v", got)
	}

	// The no-namespace record should land in the fallback namespace.
	ms, err := st.List(ctx, "fallback", store.Filter{}, 0)
	if err != nil {
		t.Fatalf("List fallback: %v", err)
	}
	var found bool
	for _, m := range ms {
		if m.Content == "needs default ns" {
			found = true
		}
	}
	if !found {
		t.Error("default namespace not applied: record not in 'fallback'")
	}
}

func TestImportQualityGates(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	recs := []importer.Record{
		{ID: "keep", Namespace: "p", Content: "a substantial, useful memory", Importance: 0.5},
		{ID: "stub", Namespace: "p", Content: "  ok  ", Importance: 0.5},              // too short
		{ID: "weak", Namespace: "p", Content: "long enough content", Importance: 0.1}, // below importance floor
	}

	rep, err := importer.NewLocal(st, embedtest.New(32)).Import(ctx, recs,
		importer.Options{MinContentLen: 10, MinImportance: 0.3})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if rep.Imported != 1 || rep.Skipped != 2 {
		t.Fatalf("report = %+v, want imported=1 skipped=2", rep)
	}
	if _, err := st.Get(ctx, "p", "keep"); err != nil {
		t.Errorf("keep should be imported: %v", err)
	}
	if _, err := st.Get(ctx, "p", "stub"); err == nil {
		t.Error("stub should be skipped (too short)")
	}
	if _, err := st.Get(ctx, "p", "weak"); err == nil {
		t.Error("weak should be skipped (below importance floor)")
	}
}

func TestImportDropsRuntimeNoise(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	recs := []importer.Record{
		{ID: "cron", Namespace: "p", Importance: 0.5, Content: "User: [cron:abc watcher] check repos and post to Discord"},
		{ID: "meta", Namespace: "p", Importance: 0.5, Content: "Info (untrusted metadata):\n```json\n{\"chat_id\":1}\n```\nUser: real question"},
		// Metadata preamble stacked in front of a cron marker: strip-then-check drops it.
		{ID: "metacron", Namespace: "p", Importance: 0.5, Content: "Info (untrusted metadata):\n```json\n{}\n```\nUser: [cron:x] do it"},
		{ID: "clean", Namespace: "p", Importance: 0.5, Content: "a genuine memory worth keeping"},
	}

	rep, err := importer.NewLocal(st, embedtest.New(32)).Import(ctx, recs, importer.Options{})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if rep.Imported != 2 || rep.Skipped != 2 {
		t.Fatalf("report = %+v, want imported=2 skipped=2", rep)
	}
	if _, err := st.Get(ctx, "p", "cron"); err == nil {
		t.Error("cron framing record should be dropped")
	}
	if _, err := st.Get(ctx, "p", "metacron"); err == nil {
		t.Error("metadata-then-cron record should be dropped (strip then check)")
	}
	// The metadata preamble is peeled; the real message survives.
	m, err := st.Get(ctx, "p", "meta")
	if err != nil {
		t.Fatalf("meta should be imported (preamble stripped): %v", err)
	}
	if m.Content != "User: real question" {
		t.Errorf("meta content = %q, want %q", m.Content, "User: real question")
	}
}

func TestImportPreservesSourceNamespaces(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	recs := []importer.Record{
		{Namespace: "alice", Content: "alice's durable fact about auth"},
		{Namespace: "bob", Content: "bob's durable fact about billing"},
		{Content: "no namespace, falls to default"},
	}
	rep, err := importer.NewLocal(st, embedtest.New(32)).Import(ctx, recs,
		importer.Options{DefaultNamespace: "fallback"})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	want := map[string]int{"alice": 1, "bob": 1, "fallback": 1}
	if len(rep.Namespaces) != len(want) {
		t.Fatalf("namespace histogram = %v, want %v", rep.Namespaces, want)
	}
	for ns, n := range want {
		if rep.Namespaces[ns] != n {
			t.Errorf("namespace %q = %d, want %d (histogram %v)", ns, rep.Namespaces[ns], n, rep.Namespaces)
		}
	}
	// Each mnemory tenant's memories are isolated in their own namespace.
	for ns := range want {
		ms, err := st.List(ctx, ns, store.Filter{}, 0)
		if err != nil {
			t.Fatalf("List %s: %v", ns, err)
		}
		if len(ms) != 1 {
			t.Errorf("namespace %q has %d memories, want 1", ns, len(ms))
		}
	}
}

func TestImportMergeIntoPreservesOriginalNamespace(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	recs := []importer.Record{
		{ID: "a", Namespace: "alice", Content: "alice's memory about auth"},
		{ID: "b", Namespace: "bob", Content: "bob's memory about billing"},
	}
	rep, err := importer.NewLocal(st, embedtest.New(32)).Import(ctx, recs,
		importer.Options{ForceNamespace: "pool", Source: importer.SourceMem0})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if rep.Namespaces["pool"] != 2 || len(rep.Namespaces) != 1 {
		t.Fatalf("histogram = %v, want all in 'pool'", rep.Namespaces)
	}
	got, err := st.Get(ctx, "pool", "a")
	if err != nil {
		t.Fatalf("Get a: %v", err)
	}
	if got.Metadata["import_source_namespace"] != "alice" {
		t.Errorf("import_source_namespace = %v, want alice (so a split can recover it)", got.Metadata["import_source_namespace"])
	}
	if got.Metadata["import_source"] != "mem0" {
		t.Errorf("import_source = %v, want mem0", got.Metadata["import_source"])
	}
}

func TestImportIdempotentReimport(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	// No source IDs: deterministic content-addressed IDs make re-import a no-op.
	recs := []importer.Record{
		{Namespace: "p", Content: "first imported memory"},
		{Namespace: "p", Content: "second imported memory"},
	}
	opts := importer.Options{Source: importer.SourceMnemory, SkipExisting: true}
	im := importer.NewLocal(st, embedtest.New(32))

	first, err := im.Import(ctx, recs, opts)
	if err != nil {
		t.Fatalf("first Import: %v", err)
	}
	if first.Imported != 2 || first.Duplicates != 0 {
		t.Fatalf("first run = %+v, want imported=2 duplicates=0", first)
	}
	second, err := im.Import(ctx, recs, opts)
	if err != nil {
		t.Fatalf("second Import: %v", err)
	}
	if second.Imported != 0 || second.Duplicates != 2 {
		t.Fatalf("second run = %+v, want imported=0 duplicates=2", second)
	}
}

func TestImportContentDedup(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Same content under two different ids, plus a distinct record. DedupContent
	// skips the exact repeat before embedding — something id-based SkipExisting
	// can't catch (different ids).
	recs := []importer.Record{
		{Namespace: "p", ID: "a", Content: "the cache is a write-through LRU"},
		{Namespace: "p", ID: "b", Content: "the cache is a write-through LRU"},
		{Namespace: "p", ID: "c", Content: "a wholly different memory"},
	}
	im := importer.NewLocal(st, embedtest.New(32))

	first, err := im.Import(ctx, recs, importer.Options{Source: importer.SourceMnemory, DedupContent: true})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if first.Imported != 2 || first.Duplicates != 1 {
		t.Fatalf("first run = %+v, want imported=2 duplicates=1 (b dups a within the batch)", first)
	}

	// Re-import: a and c are already stored and b still dups a → all duplicates.
	second, err := im.Import(ctx, recs, importer.Options{Source: importer.SourceMnemory, DedupContent: true})
	if err != nil {
		t.Fatalf("reimport: %v", err)
	}
	if second.Imported != 0 || second.Duplicates != 3 {
		t.Fatalf("second run = %+v, want imported=0 duplicates=3", second)
	}
}

func TestImportDefaultImportanceFloor(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	recs := []importer.Record{
		{ID: "unscored", Namespace: "p", Content: "an unscored bulk import record"},
		{ID: "scored", Namespace: "p", Content: "a source-scored record", Importance: 0.8},
	}
	if _, err := importer.NewLocal(st, embedtest.New(32)).Import(ctx, recs,
		importer.Options{DefaultImportance: 0.25}); err != nil {
		t.Fatalf("Import: %v", err)
	}
	unscored, err := st.Get(ctx, "p", "unscored")
	if err != nil {
		t.Fatalf("Get unscored: %v", err)
	}
	if unscored.Importance != 0.25 {
		t.Errorf("unscored importance = %v, want 0.25 floor", unscored.Importance)
	}
	scored, err := st.Get(ctx, "p", "scored")
	if err != nil {
		t.Fatalf("Get scored: %v", err)
	}
	if scored.Importance != 0.74 {
		t.Errorf("scored importance = %v, want 0.74 (capped for an import from another system)", scored.Importance)
	}
}

func TestImportDryRunWritesNothing(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	recs := []importer.Record{
		{ID: "a", Namespace: "alice", Content: "alice's memory"},
		{ID: "b", Namespace: "bob", Content: "bob's memory"},
	}
	rep, err := importer.NewLocal(st, embedtest.New(32)).Import(ctx, recs,
		importer.Options{DryRun: true})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if rep.Imported != 0 {
		t.Errorf("dry-run imported = %d, want 0", rep.Imported)
	}
	if rep.Namespaces["alice"] != 1 || rep.Namespaces["bob"] != 1 {
		t.Errorf("dry-run histogram = %v, want it to still report destinations", rep.Namespaces)
	}
	if _, err := st.Get(ctx, "alice", "a"); err == nil {
		t.Error("dry-run should not have written 'a'")
	}
}

func TestImportUntypedDefaultsToEpisodic(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	// No tier set -> should default to episodic (decaying), not durable semantic.
	recs := []importer.Record{{ID: "u", Namespace: "p", Content: "an untyped imported memory"}}
	if _, err := importer.NewLocal(st, embedtest.New(32)).Import(ctx, recs, importer.Options{}); err != nil {
		t.Fatalf("Import: %v", err)
	}

	got, err := st.Get(ctx, "p", "u")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Tier != memory.TierEpisodic {
		t.Fatalf("untyped import tier = %q, want episodic", got.Tier)
	}
	if got.ExpiresAt == nil {
		t.Fatal("episodic import should carry a TTL, got none")
	}
}

// recordingEmbedder captures every text sent for embedding.
type recordingEmbedder struct {
	*embedtest.Fake
	texts []string
}

func (e *recordingEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	e.texts = append(e.texts, texts...)
	return e.Fake.Embed(ctx, texts)
}

func TestImportScrubsBeforeEmbedding(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	emb := &recordingEmbedder{Fake: embedtest.New(32)}
	recs := []importer.Record{
		{Namespace: "p", ID: "a", Content: "deploy with DEPLOY_TOKEN=s3cr3t-value\x00 on fridays"},
		{Namespace: "p", ID: "b", Content: "\x00\x01\x02"},
	}
	rep, err := importer.NewLocal(st, emb).Import(ctx, recs, importer.Options{})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if rep.Imported != 1 || len(rep.Errors) != 1 {
		t.Fatalf("report = %+v, want imported=1 and one error for the record that is empty once cleaned", rep)
	}
	const want = "deploy with DEPLOY_TOKEN=[REDACTED] on fridays"
	if len(emb.texts) != 1 || emb.texts[0] != want {
		t.Errorf("embedder saw %q, want only %q", emb.texts, want)
	}
	got, err := st.Get(ctx, "p", "a")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Content != want {
		t.Errorf("stored content = %q, want %q", got.Content, want)
	}
}

func TestImportFromAnotherSystemIsImportedAndLimited(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()
	recs := []importer.Record{{ID: "x1", Namespace: "p", Tier: memory.TierSemantic,
		Content: "a pinned note exported by another tool", Tags: []string{"pinned", "handoff", "keep"},
		Importance: 1, Authorship: memory.AuthorshipAgent, Validation: memory.ValidationConfirmed}}
	for _, src := range []importer.Source{importer.SourceMem0, importer.SourceClaudeCode, ""} {
		recs[0].ID = "x-" + string(src)
		if _, err := importer.NewLocal(st, embedtest.New(32)).Import(ctx, recs, importer.Options{Source: src}); err != nil {
			t.Fatalf("%q: import: %v", src, err)
		}
		got, err := st.Get(ctx, "p", recs[0].ID)
		if err != nil {
			t.Fatalf("%q: get: %v", src, err)
		}
		if got.Authorship != memory.AuthorshipImported || got.Importance != 0.74 || got.Validation != memory.ValidationNone {
			t.Errorf("%q: authorship=%q importance=%v validation=%q", src, got.Authorship, got.Importance, got.Validation)
		}
		if slices.Contains(got.Tags, "pinned") || slices.Contains(got.Tags, "handoff") || !slices.Contains(got.Tags, "keep") {
			t.Errorf("%q: tags = %v", src, got.Tags)
		}
	}
}

// A re-import over an id a person has pinned keeps the pin (SkipExisting is off here;
// the CLI turns it on and never reaches this path).
func TestReimportKeepsDeliberatePin(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "reimport.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()
	im := importer.NewLocal(st, embedtest.New(32))
	rec := func(content string) []importer.Record {
		return []importer.Record{{ID: "x1", Namespace: "p", Tier: memory.TierSemantic, Content: content, Tags: []string{"keep"}, Importance: 0.4}}
	}
	if _, err := im.Import(ctx, rec("a note from another tool"), importer.Options{Source: importer.SourceMem0}); err != nil {
		t.Fatalf("import: %v", err)
	}
	row, err := st.Get(ctx, "p", "x1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	row.Tags, row.Importance = append(row.Tags, "pinned"), 0.9 // what memory_update stores
	if err := st.Upsert(ctx, row); err != nil {
		t.Fatalf("pin: %v", err)
	}
	if _, err := im.Import(ctx, rec("a note from another tool, revised"), importer.Options{Source: importer.SourceMem0}); err != nil {
		t.Fatalf("re-import: %v", err)
	}
	got, _ := st.Get(ctx, "p", "x1")
	if got.Content != "a note from another tool, revised" || !slices.Contains(got.Tags, "pinned") ||
		!slices.Contains(got.Tags, "keep") || got.Importance != 0.9 || got.Authorship != memory.AuthorshipImported {
		t.Fatalf("re-import: content=%q tags=%v importance=%v authorship=%q", got.Content, got.Tags, got.Importance, got.Authorship)
	}
}

// A restore of an export taken before this change has no authorship field.
func TestRestoreOfOldExportKeepsAuthorshipEmpty(t *testing.T) {
	recs, err := importer.Parse(importer.SourceMemini,
		[]byte(`{"memories":[{"id":"old","namespace":"p","tier":"semantic","content":"an old exported fact","tags":["pinned"],"importance":0.8}]}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "old.db"), 32)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()
	if _, err := importer.NewLocal(st, embedtest.New(32)).Import(ctx, recs, importer.Options{Source: importer.SourceMemini}); err != nil {
		t.Fatalf("import: %v", err)
	}
	got, _ := st.Get(ctx, "p", "old")
	if got.Authorship != "" || got.EffectiveAuthorship() != memory.AuthorshipAgent || got.Importance != 0.8 || !slices.Contains(got.Tags, "pinned") {
		t.Fatalf("old export restore: %+v", got)
	}
}

// recordingServer answers every POST with status and records each body.
func recordingServer(t *testing.T, status int) (*httptest.Server, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(bodies)
	}
}

func TestRemotePutSendsAuthorship(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name       string
		source     importer.Source
		authorship memory.Authorship
		want       any // nil: key absent
	}{
		{"foreign source", importer.SourceMem0, memory.AuthorshipAgent, "imported"},
		{"restore keeps the recorded value", importer.SourceMemini, memory.AuthorshipCaptured, "captured"},
		{"restore of an empty value omits it", importer.SourceMemini, "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, bodies := recordingServer(t, http.StatusCreated)
			recs := []importer.Record{{ID: "r1", Namespace: "p", Tier: memory.TierSemantic,
				Content: "a remote record", Authorship: tc.authorship}}
			if _, err := importer.NewRemote(importer.NewRemoteClient(srv.URL, "", "")).Import(ctx, recs,
				importer.Options{Source: tc.source}); err != nil {
				t.Fatalf("import: %v", err)
			}
			got := bodies()
			if len(got) != 1 {
				t.Fatalf("posts = %d, want 1", len(got))
			}
			v, ok := got[0]["authorship"]
			if tc.want == nil {
				if ok {
					t.Fatalf("authorship = %v, want the key absent", v)
				}
				return
			}
			if v != tc.want {
				t.Fatalf("authorship = %v, want %v", v, tc.want)
			}
		})
	}
}

func TestRemoteRestoreReportsWhatItCouldNotCarry(t *testing.T) {
	ctx := context.Background()
	recs := func() []importer.Record {
		return []importer.Record{
			{ID: "a", Content: "agent pinned fact", Authorship: memory.AuthorshipAgent, Tags: []string{"pinned"}, Importance: 0.9},
			{ID: "b", Content: "captured pinned turn", Authorship: memory.AuthorshipCaptured, Tags: []string{"pinned"}},
			{ID: "c", Content: "imported important fact", Authorship: memory.AuthorshipImported, Importance: 0.9},
			{ID: "stop:s1", Content: "a stop checkpoint", Tags: []string{"handoff"}, Validation: memory.ValidationConfirmed},
			{ID: "e", Content: "agent fact with a citation", Authorship: memory.AuthorshipAgent,
				Citations: []memory.Citation{{Path: "a.go"}}},
		}
	}
	run := func(status int, src importer.Source) importer.Report {
		t.Helper()
		srv, _ := recordingServer(t, status)
		rep, err := importer.NewRemote(importer.NewRemoteClient(srv.URL, "", "")).Import(ctx, recs(),
			importer.Options{Source: src, DefaultNamespace: "p"})
		if err != nil {
			t.Fatalf("import: %v", err)
		}
		return rep
	}

	rep := run(http.StatusCreated, importer.SourceMemini)
	if rep.Imported != 5 || rep.PinsNotCarried != 3 || rep.ValidationNotCarried != 2 {
		t.Fatalf("restore: imported=%d pins=%d validation=%d, want 5, 3, 2",
			rep.Imported, rep.PinsNotCarried, rep.ValidationNotCarried)
	}
	if rep := run(http.StatusCreated, importer.SourceMem0); rep.PinsNotCarried != 0 || rep.ValidationNotCarried != 0 {
		t.Fatalf("foreign import reported loss: %+v", rep)
	}
	if rep := run(http.StatusInternalServerError, importer.SourceMemini); rep.PinsNotCarried != 0 || rep.ValidationNotCarried != 0 {
		t.Fatalf("failed writes counted: %+v", rep)
	}
}
