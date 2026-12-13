package service_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/extract"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/service/recalltest"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// runFixedWith seeds a fresh fixed corpus and runs its queries under opts. A
// fresh store per run matters: recall reinforces what it returns, so a second
// run on the same store would rank differently for that reason alone.
func runFixedWith(t *testing.T, opts ...service.Option) map[string]string {
	t.Helper()
	st, err := sqlitevec.Open(t.Context(), filepath.Join(t.TempDir(), "x.db"), recalltest.Dims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	recalltest.SeedFixed(t, st)
	return recalltest.RunFixed(t, recalltest.NewService(st, opts...))
}

func sortedIDs(s string) string {
	ids := strings.Fields(s)
	slices.Sort(ids)
	return strings.Join(ids, " ")
}

func TestExperimentsOffLeaveFixedCorpusUnchanged(t *testing.T) {
	base := runFixedWith(t)
	off := runFixedWith(t, service.WithMMR(0), service.WithFactKeys(false), service.WithChunkHeaders(false))
	for _, q := range recalltest.FixedQueries {
		if off[q.Name] != base[q.Name] {
			t.Errorf("%s: got %q, want %q", q.Name, off[q.Name], base[q.Name])
		}
	}
}

func TestMMROnReordersWithoutChangingMembership(t *testing.T) {
	base := runFixedWith(t)
	on := runFixedWith(t, service.WithMMR(0.3))
	changed := false
	for _, q := range recalltest.FixedQueries {
		if sortedIDs(on[q.Name]) != sortedIDs(base[q.Name]) {
			t.Errorf("%s: membership changed: got %q, want the ids of %q", q.Name, on[q.Name], base[q.Name])
		}
		if first := strings.Fields(base[q.Name]); len(first) > 0 && !strings.HasPrefix(on[q.Name], first[0]) {
			t.Errorf("%s: top result moved: got %q, base %q", q.Name, on[q.Name], base[q.Name])
		}
		// The corpus's vectorless rows keep their slots.
		for _, id := range []string{"m08", "m13", "m19"} {
			if b, o := slices.Index(strings.Fields(base[q.Name]), id), slices.Index(strings.Fields(on[q.Name]), id); b != o {
				t.Errorf("%s: vectorless %s moved from %d to %d", q.Name, id, b, o)
			}
		}
		changed = changed || on[q.Name] != base[q.Name]
	}
	if !changed {
		t.Fatal("MMR on reordered no query of the fixed corpus")
	}
}

func rememberFactKeyed(t *testing.T, opts ...service.Option) (sent []string, recalled string) {
	t.Helper()
	st, err := sqlitevec.Open(t.Context(), filepath.Join(t.TempDir(), "fk.db"), recalltest.Dims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rec := &recordingEmbedder{Embedder: embedtest.New(recalltest.Dims)}
	svc := service.New(st, rec, append([]service.Option{service.WithSyncReinforce()}, opts...)...)
	if _, err := svc.Remember(t.Context(), service.RememberInput{
		Namespace: "alice", Tier: memory.TierSemantic, Content: factKeyContent,
	}); err != nil {
		t.Fatalf("remember: %v", err)
	}
	sent = rec.texts
	got, err := svc.Recall(t.Context(), service.RecallInput{Namespace: "alice", Query: "postgres replicas", Limit: 1})
	if err != nil || len(got) != 1 {
		t.Fatalf("recall: %v (%d hits)", err, len(got))
	}
	return sent, got[0].Memory.Content
}

const factKeyContent = "notes from the call\n\n" +
	"We decided to use Postgres instead of SQLite because we need concurrent writes from multiple replicas."

func TestFactKeysOffEmbedsContent(t *testing.T) {
	sent, recalled := rememberFactKeyed(t)
	if len(sent) != 1 || sent[0] != factKeyContent {
		t.Fatalf("embedder got %q, want the content alone", sent)
	}
	if recalled != factKeyContent {
		t.Fatalf("recall returned %q", recalled)
	}
}

func TestFactKeysOnEmbedsContentPlusFactsAndReturnsContent(t *testing.T) {
	sent, recalled := rememberFactKeyed(t, service.WithFactKeys(true))
	want := extract.IndexText(factKeyContent, false)
	if want == factKeyContent {
		t.Fatal("fixture has no extractable fact")
	}
	if len(sent) != 1 || sent[0] != want {
		t.Fatalf("embedder got %q, want %q", sent, want)
	}
	if recalled != factKeyContent {
		t.Fatalf("recall returned %q, want the stored content", recalled)
	}
}
