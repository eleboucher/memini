package service_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/llm"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

// scopedDistiller returns a fixed set of facts and records whether it was
// asked to mark their scope.
type scopedDistiller struct {
	facts []llm.Fact
	mu    sync.Mutex
	asked []bool
}

func (d *scopedDistiller) Distill(_ context.Context, in llm.DistillInput) ([]llm.Fact, error) {
	d.mu.Lock()
	d.asked = append(d.asked, in.PersonalScope)
	d.mu.Unlock()
	return d.facts, nil
}

func scopedFacts() []llm.Fact {
	return []llm.Fact{
		{Content: "the user prefers short commit messages", Category: "preference", Scope: "personal"},
		{Content: "this repo pins Go 1.27 in go.mod", Category: "fact", Scope: "personal"},
		{Content: "the user wants tabs in this repo's Makefile", Category: "preference", Scope: "project"},
	}
}

func contents(t *testing.T, st store.Store, ns string) map[string]*memory.Memory {
	t.Helper()
	ms, err := st.List(context.Background(), ns, store.Filter{}, 0)
	if err != nil {
		t.Fatalf("list %s: %v", ns, err)
	}
	out := map[string]*memory.Memory{}
	for _, m := range ms {
		out[m.Content] = m
	}
	return out
}

func newHomeService(t *testing.T, on bool, d llm.Distiller) (*service.Service, store.Store) {
	t.Helper()
	st := openTestStore(t)
	var since time.Time
	if on {
		since = time.Now().Add(-time.Minute)
	}
	return service.New(st, embedtest.New(dims), service.WithSyncReinforce(),
		service.WithDistiller(d), service.WithDistillOnWrite(true),
		service.WithPersonalFactsToHome(since)), st
}

// Only a fact that is both a preference and personal is copied to the home;
// every fact is still stored in the project.
func TestPersonalPreferenceCopiedToHome(t *testing.T) {
	ctx := context.Background()
	d := &scopedDistiller{facts: scopedFacts()}
	svc, st := newHomeService(t, true, d)
	if _, err := svc.Remember(ctx, service.RememberInput{
		Namespace: "acme/app", Home: "people/alice", Tier: memory.TierEpisodic,
		Content: "user: keep commit messages short please\nassistant: will do",
	}); err != nil {
		t.Fatal(err)
	}
	svc.WaitBackground()

	if len(d.asked) != 1 || !d.asked[0] {
		t.Fatalf("distiller asked for scope = %v, want one call with PersonalScope", d.asked)
	}
	project := contents(t, st, "acme/app")
	for _, f := range scopedFacts() {
		if project[f.Content] == nil {
			t.Errorf("project lacks %q", f.Content)
		}
	}
	home := contents(t, st, "people/alice")
	if len(home) != 1 {
		t.Fatalf("home holds %d memories, want only the personal preference: %v", len(home), home)
	}
	cp := home["the user prefers short commit messages"]
	if cp == nil {
		t.Fatalf("home lacks the personal preference: %v", home)
	}
	if cp.Metadata["copied_from_namespace"] != "acme/app" ||
		cp.Metadata["copied_from_id"] != project["the user prefers short commit messages"].ID {
		t.Errorf("copy metadata = %v, want it to name the project fact", cp.Metadata)
	}
}

// Off, nothing is stamped, the distiller is not asked for scope and nothing
// reaches the home.
func TestPersonalToHomeOff(t *testing.T) {
	ctx := context.Background()
	d := &scopedDistiller{facts: scopedFacts()}
	svc, st := newHomeService(t, false, d)
	src, err := svc.Remember(ctx, service.RememberInput{
		Namespace: "acme/app", Home: "people/alice", Tier: memory.TierEpisodic,
		Content: "user: keep commit messages short please\nassistant: will do",
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.WaitBackground()
	if _, ok := src.Metadata[service.MetaCaptureHome]; ok {
		t.Errorf("capture stamped with the option off: %v", src.Metadata)
	}
	if len(d.asked) != 1 || d.asked[0] {
		t.Errorf("distiller asked for scope = %v, want one call without it", d.asked)
	}
	if n := len(contents(t, st, "people/alice")); n != 0 {
		t.Errorf("home holds %d memories with the option off", n)
	}
}

// A caller cannot choose the home a capture's facts are copied to: a
// capture_home it sends is replaced by its own home, or dropped when it has
// none.
func TestCaptureHomeIsSetByTheServer(t *testing.T) {
	ctx := context.Background()
	d := &scopedDistiller{facts: scopedFacts()}
	svc, st := newHomeService(t, true, d)
	forged := map[string]any{service.MetaCaptureHome: "people/bob"}
	m, err := svc.Remember(ctx, service.RememberInput{
		Namespace: "acme/app", Tier: memory.TierEpisodic, Metadata: forged,
		Content: "user: keep commit messages short please\nassistant: will do",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Metadata[service.MetaCaptureHome]; ok {
		t.Errorf("a caller-sent capture_home survived: %v", m.Metadata)
	}
	m, err = svc.Remember(ctx, service.RememberInput{
		Namespace: "acme/app", Home: "people/alice", Tier: memory.TierEpisodic, Metadata: forged,
		Content: "user: and use conventional commit prefixes\nassistant: noted",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Metadata[service.MetaCaptureHome]; got != "people/alice" {
		t.Errorf("capture_home = %v, want the caller's own home people/alice", got)
	}
	svc.WaitBackground()
	if n := len(contents(t, st, "people/bob")); n != 0 {
		t.Errorf("the forged home people/bob received %d memories", n)
	}
	// An update cannot set it either.
	if _, err := svc.Update(ctx, service.UpdateInput{
		Namespace: "acme/app", ID: m.ID, Metadata: map[string]any{service.MetaCaptureHome: "people/bob"},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get(ctx, "acme/app", m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if h := got.Metadata[service.MetaCaptureHome]; h == "people/bob" {
		t.Errorf("an update set capture_home to %v", h)
	}
}

// The home copy is a derived fact like the project one: a captured source
// makes both captured, so copying never launders a capture into an agent fact.
func TestPersonalHomeCopyKeepsCapturedAuthorship(t *testing.T) {
	ctx := context.Background()
	d := &scopedDistiller{facts: scopedFacts()}
	svc, st := newHomeService(t, true, d)
	if _, err := svc.Remember(ctx, service.RememberInput{
		Namespace: "acme/app", Home: "people/alice", Tier: memory.TierEpisodic,
		Metadata: map[string]any{"format": "turn"},
		Content:  "user: keep commit messages short please\nassistant: will do",
	}); err != nil {
		t.Fatal(err)
	}
	svc.WaitBackground()
	const pref = "the user prefers short commit messages"
	for ns, m := range map[string]*memory.Memory{
		"acme/app":     contents(t, st, "acme/app")[pref],
		"people/alice": contents(t, st, "people/alice")[pref],
	} {
		if m == nil {
			t.Fatalf("%s lacks the preference", ns)
		}
		if m.Authorship != memory.AuthorshipCaptured {
			t.Errorf("%s: authorship %q, want captured", ns, m.Authorship)
		}
	}
}
