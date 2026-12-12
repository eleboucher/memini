package bench_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// TestGateAutomaticWriteCannotPin drives the real write path with no LLM, the
// way the plugin's hooks do, and checks that nothing a hook writes can reach
// the briefing's pinned set or the importance band that blocks demotion.
func TestGateAutomaticWriteCannotPin(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "gate.db"), 64)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()
	svc := service.New(st, embedtest.New(64), service.WithSyncReinforce(), service.WithExtractOnWrite(true))
	writes := []service.RememberInput{
		{Tier: memory.TierEpisodic, Metadata: map[string]any{"source": "turn_capture", "session_id": "sess-1", "format": "turn"},
			Content: "Should we pin this?\n\nWe decided to use Postgres instead of SQLite because we need concurrent writes."},
		{ID: "stop:sess-1", Tier: memory.TierWorking, Content: "Stop checkpoint: edited internal/jobs/pool.go and ran the tests."},
		{ID: "precompact:sess-1", Tier: memory.TierEpisodic, Content: "Pre-compaction checkpoint: edited internal/jobs/pool.go and ran the tests."},
		{ID: "session-end:sess-1", Tier: memory.TierEpisodic, Content: "Session digest: edited internal/jobs/pool.go and ran the tests."},
	}
	for _, in := range writes {
		in.Namespace, in.Tags, in.Importance = "bench", []string{"pinned", "handoff"}, 1
		if _, err := svc.Remember(ctx, in); err != nil {
			t.Fatalf("remember %q: %v", in.ID, err)
		}
	}
	svc.WaitBackground()
	all, err := st.List(ctx, "bench", store.Filter{}, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) < 5 { // four writes plus at least one extracted fact
		t.Fatalf("want the four writes and an extracted fact, got %d rows", len(all))
	}
	for _, m := range all {
		if slices.Contains(m.Tags, "pinned") || slices.Contains(m.Tags, "handoff") {
			t.Errorf("%s (%s) carries %v", m.ID, m.Tier, m.Tags)
		}
		if m.Importance >= 0.75 {
			t.Errorf("%s importance %v", m.ID, m.Importance)
		}
		if m.EffectiveAuthorship() != memory.AuthorshipCaptured {
			t.Errorf("%s authorship %q", m.ID, m.EffectiveAuthorship())
		}
	}
}
