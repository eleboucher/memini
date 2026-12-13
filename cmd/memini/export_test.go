package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/importer"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// TestExportRoundTrip checks that a memory exported via toExportRecord parses
// back through `import --source memini` without losing fields, so an export is
// genuinely re-importable for backup/migration.
func TestExportRoundTrip(t *testing.T) {
	created := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 6, 2, 12, 30, 0, 0, time.UTC)
	expires := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	m := &memory.Memory{
		ID:         "m1",
		Namespace:  "demo",
		Tier:       memory.TierSemantic,
		Content:    "auth uses JWT tokens",
		Summary:    "auth design",
		Tags:       []string{"auth", "bug_fixes"},
		Metadata:   map[string]any{"category": "architecture_decisions"},
		Importance: 0.6,
		CreatedAt:  created,
		UpdatedAt:  updated,
		ExpiresAt:  &expires,
	}

	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(exportFile{Memories: []exportRecord{toExportRecord(m)}}); err != nil {
		t.Fatalf("encode: %v", err)
	}

	recs, err := importer.Parse(importer.SourceMemini, buf.Bytes())
	if err != nil {
		t.Fatalf("parse export: %v", err)
	}
	if len(recs) != 1 {
		t.Fatalf("want 1 record, got %d", len(recs))
	}
	got := recs[0]
	if got.ID != m.ID || got.Namespace != m.Namespace || got.Tier != m.Tier {
		t.Errorf("identity mismatch: %+v", got)
	}
	if got.Content != m.Content || got.Summary != m.Summary || got.Importance != m.Importance {
		t.Errorf("body mismatch: %+v", got)
	}
	if len(got.Tags) != 2 || got.Tags[0] != "auth" || got.Tags[1] != "bug_fixes" {
		t.Errorf("tags mismatch: %v", got.Tags)
	}
	if got.Metadata["category"] != "architecture_decisions" {
		t.Errorf("metadata mismatch: %v", got.Metadata)
	}
	if !got.CreatedAt.Equal(created) || !got.UpdatedAt.Equal(updated) {
		t.Errorf("timestamps mismatch: created=%v updated=%v", got.CreatedAt, got.UpdatedAt)
	}
	if got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) {
		t.Errorf("expires mismatch: %v", got.ExpiresAt)
	}
}

func TestParseMetaPairs(t *testing.T) {
	got, err := parseMetaPairs([]string{"category=bug_fixes", "k=a=b"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got["category"] != "bug_fixes" || got["k"] != "a=b" {
		t.Fatalf("unexpected map: %v", got)
	}
	if _, err := parseMetaPairs([]string{"noequals"}); err == nil {
		t.Fatal("expected error for missing '='")
	}
	if got := mustNil(t); got != nil {
		t.Fatalf("empty input should yield nil, got %v", got)
	}
}

func mustNil(t *testing.T) map[string]string {
	t.Helper()
	m, err := parseMetaPairs(nil)
	if err != nil {
		t.Fatalf("parse nil: %v", err)
	}
	return m
}

func TestExportRoundTripPreservesAuthorshipAndValidation(t *testing.T) {
	conf := 0.83
	validated := time.Date(2026, 6, 3, 9, 0, 0, 0, time.UTC)
	m := &memory.Memory{
		ID: "m1", Namespace: "demo", Tier: memory.TierSemantic, Content: "auth uses JWT tokens",
		Tags: []string{"pinned"}, Importance: 0.9, Confidence: &conf,
		Authorship:    memory.AuthorshipCaptured,
		Citations:     []memory.Citation{{Path: "internal/auth/jwt.go", LineStart: 10, LineEnd: 20, Symbol: "Verify"}},
		ValidatedAt:   &validated,
		ValidatedHash: memory.ValidationHash("auth uses JWT tokens", ""),
		Validation:    memory.ValidationConfirmed,
		CreatedAt:     validated, UpdatedAt: validated,
	}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(exportFile{Memories: []exportRecord{toExportRecord(m)}}); err != nil {
		t.Fatalf("encode: %v", err)
	}
	recs, err := importer.Parse(importer.SourceMemini, buf.Bytes())
	if err != nil || len(recs) != 1 {
		t.Fatalf("parse: %v (%d records)", err, len(recs))
	}
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "rt.db"), 32)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = st.Close() }()
	if _, err := importer.NewLocal(st, embedtest.New(32)).Import(context.Background(), recs,
		importer.Options{Source: importer.SourceMemini}); err != nil {
		t.Fatalf("import: %v", err)
	}
	got, err := st.Get(context.Background(), "demo", "m1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Authorship != memory.AuthorshipCaptured || got.Importance != 0.9 || !slices.Contains(got.Tags, "pinned") {
		t.Errorf("restore changed the row: authorship=%q importance=%v tags=%v", got.Authorship, got.Importance, got.Tags)
	}
	if got.Confidence == nil || *got.Confidence != 0.83 {
		t.Errorf("confidence = %v, want 0.83", got.Confidence)
	}
	if len(got.Citations) != 1 || got.Citations[0] != m.Citations[0] {
		t.Errorf("citations = %+v", got.Citations)
	}
	if got.Validation != memory.ValidationConfirmed || got.ValidatedHash != m.ValidatedHash ||
		got.ValidatedAt == nil || !got.ValidatedAt.Equal(validated) {
		t.Errorf("validation not preserved: %q %q %v", got.Validation, got.ValidatedHash, got.ValidatedAt)
	}
}

// An invalidated memory stays out of recall after an export and a local
// restore: its validity window travels with it, and a record that lost it
// (an older export) gets one closed at its verdict time.
func TestExportRoundTripKeepsInvalidRowsOutOfRecall(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 6, 3, 9, 0, 0, 0, time.UTC)
	from := at.Add(-48 * time.Hour)
	invalid := &memory.Memory{
		ID: "bad", Namespace: "demo", Tier: memory.TierSemantic, Content: "the API listens on port 9000",
		Importance: 0.6, CreatedAt: from, UpdatedAt: at, ValidFrom: &from, ValidTo: &at,
		Validation: memory.ValidationInvalid, ValidatedAt: &at,
		ValidatedHash: memory.ValidationHash("the API listens on port 9000", ""),
	}
	live := &memory.Memory{
		ID: "good", Namespace: "demo", Tier: memory.TierSemantic, Content: "the API listens on port 8080",
		Importance: 0.6, CreatedAt: at, UpdatedAt: at,
	}
	rec := toExportRecord(invalid)
	if rec.ValidFrom == "" || rec.ValidTo == "" {
		t.Fatalf("export dropped the validity window: %+v", rec)
	}
	legacy := toExportRecord(invalid) // an export from before valid_to was carried
	legacy.ID, legacy.ValidTo = "bad-legacy", ""
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(exportFile{Memories: []exportRecord{rec, legacy, toExportRecord(live)}}); err != nil {
		t.Fatalf("encode: %v", err)
	}
	recs, err := importer.Parse(importer.SourceMemini, buf.Bytes())
	if err != nil || len(recs) != 3 {
		t.Fatalf("parse: %v (%d records)", err, len(recs))
	}
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "rt.db"), 32)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = st.Close() }()
	if _, err := importer.NewLocal(st, embedtest.New(32)).Import(ctx, recs,
		importer.Options{Source: importer.SourceMemini}); err != nil {
		t.Fatalf("import: %v", err)
	}
	got, err := st.Get(ctx, "demo", "bad")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ValidTo == nil || !got.ValidTo.Equal(at) || got.ValidFrom == nil || !got.ValidFrom.Equal(from) {
		t.Fatalf("restored window = %v..%v, want %v..%v", got.ValidFrom, got.ValidTo, from, at)
	}
	if got, _ := st.Get(ctx, "demo", "bad-legacy"); got == nil || got.ValidTo == nil || !got.ValidTo.Equal(at) {
		t.Fatalf("a restored invalid record without valid_to must be closed at its verdict time: %+v", got)
	}
	listed, err := st.List(ctx, "demo", store.Filter{}, 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != "good" {
		ids := make([]string, len(listed))
		for i, m := range listed {
			ids[i] = m.ID
		}
		t.Fatalf("List = %v, want only the live row", ids)
	}
}

func TestParseMeminiDropsUnknownAuthorshipAndValidation(t *testing.T) {
	recs, err := importer.Parse(importer.SourceMemini, []byte(
		`[{"id":"x","namespace":"demo","tier":"semantic","content":"c","authorship":"root","validation":"maybe"}]`))
	if err != nil || len(recs) != 1 {
		t.Fatalf("parse: %v (%d records)", err, len(recs))
	}
	if recs[0].Authorship != "" || recs[0].Validation != "" {
		t.Fatalf("unknown values kept: authorship=%q validation=%q", recs[0].Authorship, recs[0].Validation)
	}
}
