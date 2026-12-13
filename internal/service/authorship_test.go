package service_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
)

func TestRememberStampsAuthorship(t *testing.T) {
	turn := map[string]any{"format": "turn", "session_id": "s1"}
	cases := []struct {
		name string
		in   service.RememberInput
		want memory.Authorship
	}{
		{"agent write", service.RememberInput{Content: "the API listens on port 8080", Tier: memory.TierSemantic}, memory.AuthorshipAgent},
		{"turn capture", service.RememberInput{Content: "which port?\n\nThe API listens on port 8080.", Tier: memory.TierEpisodic, Metadata: turn}, memory.AuthorshipCaptured},
		{"precompact digest", service.RememberInput{ID: "precompact:s1", Content: "Pre-compaction checkpoint: edited main.go", Tier: memory.TierEpisodic}, memory.AuthorshipCaptured},
		{"client lowers to imported", service.RememberInput{Content: "imported note about ports", Tier: memory.TierSemantic, Authorship: memory.AuthorshipImported}, memory.AuthorshipImported},
		// The request the Stop hook sends for a scraped <memory> block.
		{"client lowers to captured", service.RememberInput{Content: "the deploy key lives in vault", Tier: memory.TierSemantic,
			Tags: []string{"inline-extract", "memini"}, Metadata: map[string]any{"source": "inline_extract", "session_id": "s1"},
			Authorship: memory.AuthorshipCaptured}, memory.AuthorshipCaptured},
		{"declared agent cannot raise a capture", service.RememberInput{Content: "which db?\n\nPostgres, for concurrent writes.", Tier: memory.TierEpisodic, Metadata: turn, Authorship: memory.AuthorshipAgent}, memory.AuthorshipCaptured},
		{"declared imported cannot raise a capture", service.RememberInput{ID: "stop:s1", Content: "Stop checkpoint: ran the test suite", Tier: memory.TierWorking, Authorship: memory.AuthorshipImported}, memory.AuthorshipCaptured},
	}
	for _, c := range cases {
		svc := newService(t)
		c.in.Namespace = "alice"
		m, err := svc.Remember(context.Background(), c.in)
		if err != nil || m == nil {
			t.Fatalf("%s: remember: m=%v err=%v", c.name, m, err)
		}
		if m.Authorship != c.want {
			t.Errorf("%s: authorship %q, want %q", c.name, m.Authorship, c.want)
		}
	}
	_, err := newService(t).Remember(context.Background(), service.RememberInput{
		Namespace: "alice", Content: "x", Tier: memory.TierSemantic, Authorship: "owner"})
	if !errors.Is(err, service.ErrInvalidInput) {
		t.Fatalf("invalid authorship: err = %v, want ErrInvalidInput", err)
	}
}

func TestAutomaticWriteCannotArriveElevated(t *testing.T) {
	ctx := context.Background()
	svc := newService(t)
	for _, in := range []service.RememberInput{
		{ID: "session-end:s1", Tier: memory.TierEpisodic, Content: "session digest: edited the deploy script"},
		{ID: "stop:s1", Tier: memory.TierWorking, Content: "stop checkpoint: ran the test suite"},
		{Tier: memory.TierEpisodic, Content: "which db?\n\nPostgres, for concurrent writes.", Metadata: map[string]any{"format": "turn"}},
		{Tier: memory.TierSemantic, Content: "a note imported from another tool", Authorship: memory.AuthorshipImported},
	} {
		in.Namespace, in.Tags, in.Importance = "alice", []string{"ops", "pinned", "handoff"}, 0.9
		conf := 0.7
		in.Confidence = &conf
		m, err := svc.Remember(ctx, in)
		if err != nil || m == nil {
			t.Fatalf("%q: m=%v err=%v", in.Content, m, err)
		}
		if !slices.Equal(m.Tags, []string{"ops"}) {
			t.Errorf("%q: tags %v, want [ops]", in.Content, m.Tags)
		}
		if m.Importance != 0.74 {
			t.Errorf("%q: importance %v, want 0.74", in.Content, m.Importance)
		}
		if m.Tier != in.Tier {
			t.Errorf("%q: tier %q, want %q (a stripped handoff tag must not re-tier)", in.Content, m.Tier, in.Tier)
		}
		if m.Tier.Term() == memory.LongTerm && (m.Confidence == nil || *m.Confidence != 0.7) {
			t.Errorf("%q: confidence %v, want 0.7 untouched", in.Content, m.Confidence)
		}
	}
	// An ordinary agent write is not limited.
	m, err := svc.Remember(ctx, service.RememberInput{Namespace: "alice", Tier: memory.TierSemantic,
		Content: "never force-push to main", Tags: []string{"pinned"}, Importance: 0.9})
	if err != nil || !slices.Contains(m.Tags, "pinned") || m.Importance != 0.9 {
		t.Fatalf("agent write was limited: %+v err=%v", m, err)
	}
}

// The /memini:pin command (plugin/commands/pin.md) is a tags-only memory_update.
func TestUpdatePinsCapturedRow(t *testing.T) {
	ctx := context.Background()
	svc := newService(t)
	for _, seed := range []service.RememberInput{
		{ID: "session-end:s1", Tier: memory.TierEpisodic, Content: "session digest: migrated the queue to NATS", Tags: []string{"session-marker"}},
		{Tier: memory.TierEpisodic, Content: "which queue?\n\nNATS, because of the fan-out.", Tags: []string{"turn-capture"}, Metadata: map[string]any{"format": "turn"}},
	} {
		seed.Namespace = "alice"
		m, err := svc.Remember(ctx, seed)
		if err != nil || m == nil {
			t.Fatalf("seed: m=%v err=%v", m, err)
		}
		imp := 0.9
		got, err := svc.Update(ctx, service.UpdateInput{Namespace: "alice", ID: m.ID,
			Tags: append(slices.Clone(m.Tags), "pinned"), Importance: &imp})
		if err != nil {
			t.Fatalf("update: %v", err)
		}
		if !slices.Contains(got.Tags, "pinned") || got.Importance != 0.9 {
			t.Errorf("pin did not stick: tags=%v importance=%v", got.Tags, got.Importance)
		}
		if got.Authorship != memory.AuthorshipCaptured {
			t.Errorf("update changed authorship to %q", got.Authorship)
		}
	}
	// An update never re-authors: an agent row stays agent, and Update takes no authorship.
	a := seedForUpdate(t, svc)
	got, err := svc.Update(ctx, service.UpdateInput{Namespace: "alice", ID: a.ID, Metadata: map[string]any{"format": "turn"}})
	if err != nil || got.Authorship != memory.AuthorshipAgent {
		t.Fatalf("agent row after update: %q err=%v", got.Authorship, err)
	}
}

// A pin a person added must survive the hook re-sending the same id. A re-send
// that replaces the tags wholesale would lose the pin.
func TestAutomaticResendKeepsDeliberatePin(t *testing.T) {
	ctx := context.Background()
	for _, id := range []string{"stop:s1", "session-end:s1", "precompact:s1"} {
		svc := newService(t)
		digest := service.RememberInput{Namespace: "alice", ID: id, Tier: memory.TierEpisodic,
			Content: "session digest: migrated the queue to NATS", Tags: []string{"session-marker", "alice"}}
		m, err := svc.Remember(ctx, digest)
		if err != nil || m == nil {
			t.Fatalf("%s: seed: m=%v err=%v", id, m, err)
		}
		imp := 0.9
		if _, err := svc.Update(ctx, service.UpdateInput{Namespace: "alice", ID: id,
			Tags: append(slices.Clone(m.Tags), "pinned"), Importance: &imp}); err != nil {
			t.Fatalf("%s: pin: %v", id, err)
		}
		// The hook fires again: new content, its own tags, no importance.
		digest.Content = "session digest: migrated the queue to NATS and added a dead-letter topic"
		got, err := svc.Remember(ctx, digest)
		if err != nil || got == nil {
			t.Fatalf("%s: re-send: m=%v err=%v", id, got, err)
		}
		if !slices.Equal(got.Tags, []string{"session-marker", "alice", "pinned"}) || got.Importance != 0.9 {
			t.Errorf("%s: re-send lost the pin: tags=%v importance=%v", id, got.Tags, got.Importance)
		}
		if got.Content != digest.Content || got.Authorship != memory.AuthorshipCaptured {
			t.Errorf("%s: content=%q authorship=%q", id, got.Content, got.Authorship)
		}
		// A re-send that itself carries the tag and a high importance adds nothing
		// to a row that was never elevated, and does not lower one that was.
		digest.Tags, digest.Importance = []string{"session-marker", "pinned", "handoff"}, 1
		if got, _ = svc.Remember(ctx, digest); !slices.Equal(got.Tags, []string{"session-marker", "pinned"}) || got.Importance != 0.9 {
			t.Errorf("%s: elevated re-send: tags=%v importance=%v, want [session-marker pinned] 0.9", id, got.Tags, got.Importance)
		}
		fresh, _ := svc.Remember(ctx, service.RememberInput{Namespace: "alice", ID: id + "-b", Tier: memory.TierEpisodic,
			Content: "session digest: reviewed the deploy script"})
		digest.ID, digest.Content = fresh.ID, "session digest: reviewed the deploy script twice"
		if got, _ = svc.Remember(ctx, digest); slices.Contains(got.Tags, "pinned") || got.Importance >= 0.75 {
			t.Errorf("%s: an automatic re-send elevated an unpinned row: tags=%v importance=%v", id, got.Tags, got.Importance)
		}
	}
}

// An upsert by id (POST /v1/memories or memory_remember with an id) can lower a
// row's authorship and can never raise it. A legacy row that nothing lowers keeps "".
func TestUpsertByIDNeverRaisesAuthorship(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	svc := service.New(st, embedtest.New(dims), service.WithSyncReinforce())
	put := func(in service.RememberInput) *memory.Memory {
		t.Helper()
		in.Namespace, in.Tier = "alice", memory.TierSemantic
		m, err := svc.Remember(ctx, in)
		if err != nil || m == nil {
			t.Fatalf("remember %q: m=%v err=%v", in.Content, m, err)
		}
		return m
	}
	imp := put(service.RememberInput{Content: "imported convention: tabs", Authorship: memory.AuthorshipImported})
	for _, declared := range []memory.Authorship{memory.AuthorshipAgent, ""} {
		got := put(service.RememberInput{ID: imp.ID, Content: "imported convention: tabs, width 4", Authorship: declared})
		if got.Authorship != memory.AuthorshipImported {
			t.Errorf("declared %q over an imported row: got %q, want imported", declared, got.Authorship)
		}
	}
	// Captured content sent to an agent row's id lowers the row, whatever it declares.
	agent := put(service.RememberInput{Content: "the API listens on port 8080"})
	got := put(service.RememberInput{ID: agent.ID, Content: "which port?\n\nIt moved to 8081 last week.",
		Metadata: map[string]any{"format": "turn"}, Authorship: memory.AuthorshipAgent})
	if got.Authorship != memory.AuthorshipCaptured {
		t.Errorf("turn content over an agent row: got %q, want captured", got.Authorship)
	}
	// A row written before the column existed keeps "" when the upsert does not lower it.
	legacy := put(service.RememberInput{Content: "the staging cluster has three nodes"})
	legacy.Authorship = ""
	if err := st.Upsert(ctx, legacy); err != nil {
		t.Fatalf("blank the legacy row: %v", err)
	}
	got = put(service.RememberInput{ID: legacy.ID, Content: "the staging cluster has five nodes"})
	if got.Authorship != "" || got.EffectiveAuthorship() != memory.AuthorshipAgent {
		t.Errorf("legacy row: stored %q effective %q, want \"\" and agent", got.Authorship, got.EffectiveAuthorship())
	}
}

// An exact restatement stores nothing (fingerprint dedup is on by default): the
// existing row comes back with its own authorship and tags, neither raised nor lowered.
func TestExactRestatementKeepsStoredAuthorship(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ first, second, want memory.Authorship }{
		{memory.AuthorshipAgent, memory.AuthorshipCaptured, memory.AuthorshipAgent},
		{memory.AuthorshipCaptured, memory.AuthorshipAgent, memory.AuthorshipCaptured},
	} {
		svc := newService(t)
		in := service.RememberInput{Namespace: "alice", Tier: memory.TierSemantic,
			Content: "the API listens on port 8080", Authorship: c.first}
		a, err := svc.Remember(ctx, in)
		if err != nil || a == nil {
			t.Fatalf("first write: m=%v err=%v", a, err)
		}
		in.Authorship, in.Tags, in.Importance = c.second, []string{"pinned"}, 0.9
		b, err := svc.Remember(ctx, in)
		if err != nil || b == nil {
			t.Fatalf("restatement: m=%v err=%v", b, err)
		}
		if b.ID != a.ID || b.Authorship != c.want || slices.Contains(b.Tags, "pinned") || b.Importance >= 0.75 {
			t.Errorf("%q then %q: id=%s authorship=%q tags=%v importance=%v, want the first row as %q, unpinned",
				c.first, c.second, b.ID, b.Authorship, b.Tags, b.Importance, c.want)
		}
	}
}

func TestMetadataAuthorStampedFromKey(t *testing.T) {
	cases := []struct {
		name   string
		author string
		admin  bool
		client any
		want   any
	}{
		{"non-admin key overrides a client value", "bot", false, "forged", "bot"},
		{"non-admin key stamps when none supplied", "bot", false, nil, "bot"},
		{"admin key keeps its own value", "ops", true, "original", "original"},
		{"admin key stamps when none supplied", "ops", true, nil, "ops"},
		{"no key keeps a client value", "", false, "original", "original"},
		{"no key stamps nothing", "", false, nil, nil},
	}
	for i, c := range cases {
		svc := newService(t)
		md := map[string]any{}
		if c.client != nil {
			md["author"] = c.client
		}
		m, err := svc.Remember(context.Background(), service.RememberInput{
			Namespace: "alice", Content: "the API listens on port 8080 " + string(rune('a'+i)), Tier: memory.TierSemantic,
			Metadata: md, Author: c.author, AuthorAdmin: c.admin,
		})
		if err != nil || m == nil {
			t.Fatalf("%s: remember: m=%v err=%v", c.name, m, err)
		}
		if m.Metadata["author"] != c.want {
			t.Errorf("%s: author %v, want %v", c.name, m.Metadata["author"], c.want)
		}
	}
}

func TestUpdateKeepsAuthorForNonAdminKey(t *testing.T) {
	svc := newService(t)
	m, err := svc.Remember(context.Background(), service.RememberInput{
		Namespace: "alice", Content: "the API listens on port 8080", Tier: memory.TierSemantic,
		Author: "bot",
	})
	if err != nil || m == nil {
		t.Fatalf("remember: m=%v err=%v", m, err)
	}
	patch := map[string]any{"author": "someone-else", "reviewed": "yes"}
	u, err := svc.Update(context.Background(), service.UpdateInput{Namespace: "alice", ID: m.ID, Author: "other-bot", Metadata: patch})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if u.Metadata["author"] != "bot" || u.Metadata["reviewed"] != "yes" {
		t.Fatalf("non-admin update: %v", u.Metadata)
	}
	if patch["author"] != "someone-else" {
		t.Fatalf("caller's patch was mutated: %v", patch)
	}
	u, err = svc.Update(context.Background(), service.UpdateInput{Namespace: "alice", ID: m.ID, Author: "ops", AuthorAdmin: true, Metadata: map[string]any{"author": "renamed"}})
	if err != nil || u.Metadata["author"] != "renamed" {
		t.Fatalf("admin update: err=%v md=%v", err, u.Metadata)
	}
}
