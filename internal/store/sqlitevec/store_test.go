package sqlitevec_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/eleboucher/memini/internal/store/sqlitevec"
	"github.com/eleboucher/memini/internal/store/storetest"
)

func TestConformance(t *testing.T) {
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"), 8)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	storetest.Run(t, st, 8)
}

// The whole store contract must hold on a store whose keyword index was
// rebuilt with the namespace column (`memini migrate fts-namespace`).
func TestConformanceWithFTSNamespace(t *testing.T) {
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"), 8)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.MigrateFTSNamespace(context.Background(), nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	storetest.Run(t, st, 8)
}

// The whole store contract must hold on a store whose vector index was rebuilt
// with the metadata columns (`memini migrate vec-metadata`).
func TestConformanceWithVecMetadata(t *testing.T) {
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"), 8)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.MigrateVecMetadata(context.Background(), true, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	storetest.Run(t, st, 8)
}
