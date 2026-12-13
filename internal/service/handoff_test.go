package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/store/sqlitevec"

	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// longPrompt is a stand-in for a real handoff: far past the ~400-rune
// classification ceiling, so it exercises the tier cliff the feature exists to
// avoid rather than a toy string that would classify normally.
func longPrompt(title string) string {
	var b strings.Builder
	b.WriteString("# " + title + "\n\n")
	for range 60 {
		b.WriteString("Read the plan, seed the todo list in dependency order, keep the helper.\n")
	}
	return b.String()
}

// rememberHandoff writes one handoff and fails the test if the write is
// rejected or dropped.
func rememberHandoff(t *testing.T, svc *Service, ns, slot, title string) *memory.Memory {
	t.Helper()
	meta := map[string]any{"handoff_harness": "claude-code", "handoff_lines": 212}
	if slot != "" {
		meta[MetaHandoffSlot] = slot
	}
	m, err := svc.Remember(context.Background(), RememberInput{
		Namespace: ns,
		Content:   longPrompt(title),
		Summary:   title,
		Tags:      []string{maintenance.HandoffTag},
		Metadata:  meta,
	})
	if err != nil {
		t.Fatalf("remember handoff %q: %v", title, err)
	}
	if m == nil {
		t.Fatalf("remember handoff %q: write was dropped", title)
	}
	return m
}

// TestHandoffWriteNormalization pins the three stamps a handoff write must
// carry without the client asking: the procedural tier (so a prompt well past
// the classification ceiling does not land in the working tier and expire in
// 72 hours), the memory_type for the UI filter, and the default slot.
func TestHandoffWriteNormalization(t *testing.T) {
	svc, _ := newReadsetSvc(t)
	m := rememberHandoff(t, svc, "proj", "", "execute stage 4")

	if m.Tier != memory.TierProcedural {
		t.Errorf("tier = %q, want %q — a long prompt must not fall to the classification default",
			m.Tier, memory.TierProcedural)
	}
	if m.ExpiresAt != nil {
		t.Errorf("ExpiresAt = %v, want nil: a handoff must outlive the session that wrote it", m.ExpiresAt)
	}
	if got := m.Metadata["memory_type"]; got != HandoffMemoryType {
		t.Errorf("metadata[memory_type] = %v, want %q", got, HandoffMemoryType)
	}
	if got := m.Metadata[MetaHandoffSlot]; got != DefaultHandoffSlot {
		t.Errorf("metadata[%s] = %v, want %q", MetaHandoffSlot, got, DefaultHandoffSlot)
	}
	if got := m.Metadata[MetaHandoffMarker]; got != handoffMarkerValue {
		t.Errorf("metadata[%s] = %v, want %q — recall excludes on this key",
			MetaHandoffMarker, got, handoffMarkerValue)
	}
}

// TestHandoffExplicitTierWins checks the procedural default is a default, not
// an override: a caller that names a tier keeps it.
func TestHandoffExplicitTierWins(t *testing.T) {
	svc, _ := newReadsetSvc(t)
	m, err := svc.Remember(context.Background(), RememberInput{
		Namespace: "proj",
		Content:   longPrompt("scratch handoff"),
		Tier:      memory.TierEpisodic,
		Tags:      []string{maintenance.HandoffTag},
	})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	if m.Tier != memory.TierEpisodic {
		t.Errorf("tier = %q, want %q: an explicit tier must survive normalization", m.Tier, memory.TierEpisodic)
	}
}

// TestHandoffSupersedesWithinSlot is the core lifecycle guarantee: a second
// handoff in the same slot replaces the first, the first stays readable
// through history rather than being overwritten, and a different slot is
// untouched by either.
func TestHandoffSupersedesWithinSlot(t *testing.T) {
	svc, _ := newReadsetSvc(t)
	ctx := context.Background()

	first := rememberHandoff(t, svc, "proj", "", "stage 3")
	other := rememberHandoff(t, svc, "proj", "wt-polygons", "polygon work")
	second := rememberHandoff(t, svc, "proj", "", "stage 4")

	// The supersede runs in the background once the replacement is durably
	// stored; wait for it rather than racing it.
	svc.WaitBackground()

	got, err := svc.Get(ctx, "proj", first.ID)
	if err != nil {
		t.Fatalf("get superseded handoff: %v", err)
	}
	if got.SupersededBy == nil || *got.SupersededBy != second.ID {
		t.Errorf("first.SupersededBy = %v, want %q", got.SupersededBy, second.ID)
	}
	if !strings.Contains(got.Content, "stage 3") {
		t.Error("the superseded prompt's text was lost; supersession must preserve it, not overwrite")
	}

	sibling, err := svc.Get(ctx, "proj", other.ID)
	if err != nil {
		t.Fatalf("get sibling-slot handoff: %v", err)
	}
	if sibling.SupersededBy != nil {
		t.Errorf("a handoff in slot %q was superseded by a write to another slot", "wt-polygons")
	}
}

// TestHandoffExcludedFromRecall covers the reason handoffs are held out of the
// corpus: the prompt lexically matches project queries, so left in it would
// consume top-k slots that belong to real facts.
func TestHandoffExcludedFromRecall(t *testing.T) {
	svc, _ := newReadsetSvc(t)
	ctx := context.Background()
	h := rememberHandoff(t, svc, "proj", "", "execute stage 4")

	res, err := svc.Recall(ctx, RecallInput{Namespace: "proj", Query: "execute stage 4", Limit: 10})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	for _, r := range res {
		if r.Memory.ID == h.ID {
			t.Fatal("recall returned a handoff by default; it must be reached through the briefing pointer")
		}
	}

	opted, err := svc.Recall(ctx, RecallInput{
		Namespace: "proj", Query: "execute stage 4", Limit: 10, IncludeHandoffs: true,
	})
	if err != nil {
		t.Fatalf("recall with IncludeHandoffs: %v", err)
	}
	if !containsID(opted, h.ID) {
		t.Error("IncludeHandoffs did not bring the handoff back; the opt-in is the only way to search them")
	}
}

// TestRecallExcludeMetadataNotMutated guards the shared-map hazard: a
// long-lived client that reuses one options struct must not accumulate
// exclusions the server added on its behalf.
func TestRecallExcludeMetadataNotMutated(t *testing.T) {
	caller := map[string]string{"source": "turn_capture"}
	in := RecallInput{ExcludeMetadata: caller}

	merged := recallExcludeMetadata(in)
	if _, leaked := caller[MetaHandoffMarker]; leaked {
		t.Error("recallExcludeMetadata mutated the caller's map")
	}
	if merged["source"] != "turn_capture" {
		t.Error("the caller's own exclusion was lost in the merge")
	}
	if merged[MetaHandoffMarker] != handoffMarkerValue {
		t.Error("the handoff exclusion was not applied")
	}
}

// TestHandoffBriefingPointers checks the briefing surfaces handoffs as
// pointers only: one per slot, ordered by slot, never inside a content
// section, and carrying the metadata a reader needs to decide whether to pull
// the prompt.
func TestHandoffBriefingPointers(t *testing.T) {
	svc, _ := newReadsetSvc(t)
	ctx := context.Background()

	rememberHandoff(t, svc, "proj", "wt-polygons", "polygon work")
	stage4 := rememberHandoff(t, svc, "proj", "", "execute stage 4")

	b, err := svc.Briefing(ctx, "proj", BriefingOpts{})
	if err != nil {
		t.Fatalf("briefing: %v", err)
	}

	if len(b.Handoffs) != 2 {
		t.Fatalf("got %d handoff pointers, want 2 (one per slot)", len(b.Handoffs))
	}
	if b.Handoffs[0].Slot != DefaultHandoffSlot || b.Handoffs[1].Slot != "wt-polygons" {
		t.Errorf("pointers not ordered by slot name: got %q then %q",
			b.Handoffs[0].Slot, b.Handoffs[1].Slot)
	}
	main := b.Handoffs[0]
	if main.ID != stage4.ID {
		t.Errorf("main slot points at %q, want the newest handoff %q", main.ID, stage4.ID)
	}
	if main.Summary != "execute stage 4" || main.Harness != "claude-code" || main.Lines != 212 {
		t.Errorf("pointer lost its provenance: %+v", main)
	}

	for _, m := range b.Procedures {
		if isHandoff(m.Tags) {
			t.Fatal("a handoff was rendered into the How-to section; it must appear only as a pointer")
		}
	}
}

// TestHandoffBriefingHidesSuperseded checks a replaced handoff stops being
// advertised: a slot advertises exactly one prompt, the current one.
func TestHandoffBriefingHidesSuperseded(t *testing.T) {
	svc, _ := newReadsetSvc(t)
	ctx := context.Background()

	rememberHandoff(t, svc, "proj", "", "stage 3")
	second := rememberHandoff(t, svc, "proj", "", "stage 4")
	svc.WaitBackground()

	b, err := svc.Briefing(ctx, "proj", BriefingOpts{})
	if err != nil {
		t.Fatalf("briefing: %v", err)
	}
	if len(b.Handoffs) != 1 {
		t.Fatalf("got %d pointers for one slot, want 1", len(b.Handoffs))
	}
	if b.Handoffs[0].ID != second.ID {
		t.Errorf("slot advertises %q, want the current handoff %q", b.Handoffs[0].ID, second.ID)
	}
}

// TestHandoffPointersAreNamespaceLocal checks a handoff never travels the
// inheritance cascade. An ancestor's handoff would tell this session to resume
// work in another project.
func TestHandoffPointersAreNamespaceLocal(t *testing.T) {
	svc, st := newReadsetSvc(t)
	ctx := context.Background()

	rememberHandoff(t, svc, "acme", "", "org-level work")
	seedNamespace(t, st, "acme/phoenix")

	b, err := svc.Briefing(ctx, "acme/phoenix", BriefingOpts{Home: "personal"})
	if err != nil {
		t.Fatalf("briefing: %v", err)
	}
	if len(b.Handoffs) != 0 {
		t.Errorf("inherited %d handoff pointer(s) from an ancestor namespace", len(b.Handoffs))
	}
}

// TestHandoffSurvivesDemotionSweep pins the retention guarantee: a handoff is
// never recalled, so it never accrues an access count, which is exactly the
// profile DemoteStale exists to sweep away.
func TestHandoffSurvivesDemotionSweep(t *testing.T) {
	svc, st := newReadsetSvc(t)
	ctx := context.Background()
	h := rememberHandoff(t, svc, "proj", "", "execute stage 4")

	now := svc.now()
	n, err := maintenance.DemoteStale(ctx, st, now.Add(time.Hour), now.Add(time.Hour), nil)
	if err != nil {
		t.Fatalf("demote sweep: %v", err)
	}
	got, err := svc.Get(ctx, "proj", h.ID)
	if err != nil {
		t.Fatalf("get after sweep: %v", err)
	}
	if got.Tier != memory.TierProcedural {
		t.Errorf("handoff demoted to %q by a sweep that touched %d memories", got.Tier, n)
	}
}

func containsID(res []store.Scored, id string) bool {
	for _, r := range res {
		if r.Memory.ID == id {
			return true
		}
	}
	return false
}

// TestHandoffSlotValidation pins the reason a malformed slot fails the write
// instead of falling back to "main": the fallback would make this write
// supersede the main slot's handoff, destroying an unrelated lane's prompt.
// Failing is recoverable; guessing is not.
func TestHandoffSlotValidation(t *testing.T) {
	svc, _ := newReadsetSvc(t)
	ctx := context.Background()

	// A real branch name well past the old 64-byte cap must be accepted, not
	// silently collapsed — that collapse was the data-loss path.
	longBranch := "feature/PROJ-1234-add-a-long-but-entirely-reasonable-branch-name-for-clarity"
	m, err := svc.Remember(ctx, RememberInput{
		Namespace: "proj", Content: longPrompt("branch work"),
		Tags:     []string{maintenance.HandoffTag},
		Metadata: map[string]any{MetaHandoffSlot: longBranch},
	})
	if err != nil {
		t.Fatalf("a %d-char branch slot was rejected: %v", len(longBranch), err)
	}
	if got := m.Metadata[MetaHandoffSlot]; got != longBranch {
		t.Errorf("slot = %v, want the branch name — a silent collapse to main would clobber it", got)
	}

	for name, slot := range map[string]any{
		"over the limit": strings.Repeat("x", maxHandoffSlot+1),
		"not a string":   42,
		"blank":          "   ",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.Remember(ctx, RememberInput{
				Namespace: "proj", Content: longPrompt("bad slot"),
				Tags:     []string{maintenance.HandoffTag},
				Metadata: map[string]any{MetaHandoffSlot: slot},
			})
			if err == nil {
				t.Fatal("write accepted; it must fail rather than fall back to the main slot")
			}
		})
	}
}

// TestHandoffSupersedesStrays covers the concurrency aftermath: a race can
// leave two live handoffs in one slot with neither superseding the other, and
// the older is then invisible to the briefing and unreachable through history.
// The next write to that slot must reconcile both, not layer a third on top.
func TestHandoffSupersedesStrays(t *testing.T) {
	svc, st := newReadsetSvc(t)
	ctx := context.Background()

	// Two live handoffs in one slot, as a lost supersede would leave them.
	meta := map[string]any{
		MetaHandoffSlot:   DefaultHandoffSlot,
		MetaHandoffMarker: handoffMarkerValue,
		"memory_type":     HandoffMemoryType,
	}
	now := svc.now()
	for _, id := range []string{"stray-a", "stray-b"} {
		if err := st.Upsert(ctx, &memory.Memory{
			ID: id, Namespace: "proj", Tier: memory.TierProcedural,
			Content: longPrompt(id), Tags: []string{maintenance.HandoffTag}, Metadata: meta,
			CreatedAt: now, UpdatedAt: now, LastAccessedAt: now,
		}); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}

	next := rememberHandoff(t, svc, "proj", "", "the reconciling write")
	svc.WaitBackground()

	for _, id := range []string{"stray-a", "stray-b"} {
		got, err := svc.Get(ctx, "proj", id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if got.SupersededBy == nil || *got.SupersededBy != next.ID {
			t.Errorf("%s.SupersededBy = %v, want %q — a stray must not stay live and invisible",
				id, got.SupersededBy, next.ID)
		}
	}
	b, err := svc.Briefing(ctx, "proj", BriefingOpts{})
	if err != nil {
		t.Fatalf("briefing: %v", err)
	}
	if len(b.Handoffs) != 1 || b.Handoffs[0].ID != next.ID {
		t.Errorf("slot advertises %+v, want only %q", b.Handoffs, next.ID)
	}
}

// TestHandoffPointerCaps bounds the one block no token budget trims.
func TestHandoffPointerCaps(t *testing.T) {
	svc, _ := newReadsetSvc(t)
	ctx := context.Background()

	for i := range maxHandoffPointers + 3 {
		rememberHandoff(t, svc, "proj", fmt.Sprintf("slot-%02d", i), "work")
	}
	long, err := svc.Remember(ctx, RememberInput{
		Namespace: "proj", Content: longPrompt("verbose"),
		Summary: strings.Repeat("s", maxHandoffSummary*2),
		Tags:    []string{maintenance.HandoffTag},
	})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}

	b, err := svc.Briefing(ctx, "proj", BriefingOpts{})
	if err != nil {
		t.Fatalf("briefing: %v", err)
	}
	if len(b.Handoffs) > maxHandoffPointers {
		t.Errorf("briefing listed %d pointers, over the %d cap", len(b.Handoffs), maxHandoffPointers)
	}
	for _, p := range b.Handoffs {
		if p.ID != long.ID {
			continue
		}
		if n := len([]rune(p.Summary)); n > maxHandoffSummary+1 {
			t.Errorf("summary is %d runes, over the %d cap", n, maxHandoffSummary)
		}
	}
}

// TestHandoffNotADedupCandidate covers the mirror of the write-time guards: it
// is not enough that a handoff never TRIGGERS dedup, it must never be picked as
// another write's near-duplicate either, or an ordinary procedural write could
// tombstone a session's prompt as a side effect.
func TestHandoffNotADedupCandidate(t *testing.T) {
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "dedup.db"), readsetTestDims)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := New(st, embedtest.New(readsetTestDims),
		WithClock(func() time.Time { return time.Unix(1_700_000_000, 0).UTC() }),
		WithWriteDedup(0.01, WriteDedupSupersede))
	ctx := context.Background()

	h := rememberHandoff(t, svc, "proj", "", "execute stage 4")

	// A procedural write with identical prose: at a 0.0 threshold every
	// candidate clears the bar, so only the candidate-set exclusion can save
	// the handoff here.
	if _, err := svc.Remember(ctx, RememberInput{
		Namespace: "proj", Content: longPrompt("execute stage 4") + "\nand one more line",
		Tier: memory.TierProcedural,
	}); err != nil {
		t.Fatalf("remember neighbour: %v", err)
	}
	svc.WaitBackground()

	got, err := svc.Get(ctx, "proj", h.ID)
	if err != nil {
		t.Fatalf("get handoff: %v", err)
	}
	if got.SupersededBy != nil {
		t.Errorf("an unrelated procedural write tombstoned the handoff (superseded_by=%v)", *got.SupersededBy)
	}
}

// TestHandoffNotInChildRollup covers the briefing path one level removed from
// bucket(): a parent's rollup ships whole memories, so a handoff reaching it
// would dump the entire prompt into the parent's briefing.
func TestHandoffNotInChildRollup(t *testing.T) {
	svc, st := newReadsetSvc(t)
	ctx := context.Background()

	seedNamespace(t, st, "acme")
	h := rememberHandoff(t, svc, "acme/phoenix", "", "child work")

	b, err := svc.Briefing(ctx, "acme", BriefingOpts{})
	if err != nil {
		t.Fatalf("briefing: %v", err)
	}
	for _, c := range b.Children {
		for _, m := range append(append([]*memory.Memory{}, c.Pinned...), c.Recent...) {
			if m.ID == h.ID {
				t.Fatalf("a handoff surfaced in the %s rollup, prompt content and all", c.NS)
			}
		}
	}
}

// handoffAs writes a handoff under the given request identity.
func handoffAs(t *testing.T, svc *Service, name, kind string, meta map[string]any) *memory.Memory {
	t.Helper()
	m, err := svc.Remember(WithActor(context.Background(), name, kind), RememberInput{
		Namespace: "proj", Content: longPrompt("resume"), Summary: "resume",
		Tags: []string{maintenance.HandoffTag}, Metadata: meta,
	})
	if err != nil || m == nil {
		t.Fatalf("remember handoff as %q/%q: m=%v err=%v", name, kind, m, err)
	}
	return m
}

// TestHandoffAuthorStamp pins that a handoff records the authenticated writer
// in keys the caller cannot set, and that the briefing pointer says whether
// the reader is that writer.
func TestHandoffAuthorStamp(t *testing.T) {
	svc, _ := newReadsetSvc(t)
	m := handoffAs(t, svc, "alice", "key", map[string]any{
		MetaHandoffAuthor: "mallory", MetaHandoffAuthorKind: "env", "author": "mallory",
	})
	if got := m.Metadata[MetaHandoffAuthor]; got != "alice" {
		t.Errorf("%s = %v, want alice: a caller-supplied value must not win", MetaHandoffAuthor, got)
	}
	if got := m.Metadata[MetaHandoffAuthorKind]; got != "key" {
		t.Errorf("%s = %v, want key", MetaHandoffAuthorKind, got)
	}

	for _, tc := range []struct {
		name, kind string
		want       bool
	}{
		{"alice", "key", true},
		{"bob", "key", false},
		{"", "env", false},
		{"", "none", false},
		{"", "", false},
	} {
		ctx := WithActor(context.Background(), tc.name, tc.kind)
		b, err := svc.Briefing(ctx, "proj", BriefingOpts{})
		if err != nil {
			t.Fatalf("briefing: %v", err)
		}
		if len(b.Handoffs) != 1 {
			t.Fatalf("handoffs = %d, want 1", len(b.Handoffs))
		}
		p := b.Handoffs[0]
		if p.Author != "alice" || p.AuthorKind != "key" {
			t.Errorf("pointer author = %q/%q, want alice/key", p.Author, p.AuthorKind)
		}
		if p.AuthorIsCaller != tc.want {
			t.Errorf("reader %q/%q: AuthorIsCaller = %v, want %v", tc.name, tc.kind, p.AuthorIsCaller, tc.want)
		}
	}
}

// TestHandoffAuthorKinds covers the writers that have no key name: the admin
// env key and an unauthenticated session match a reader of the same kind, and
// a write with no request identity at all is unknown to everyone.
func TestHandoffAuthorKinds(t *testing.T) {
	for _, tc := range []struct {
		writerKind, readerKind string
		want                   bool
	}{
		{"env", "env", true},
		{"none", "none", true},
		{"env", "none", false},
		{"", "", false},
		{"", "none", false},
	} {
		svc, _ := newReadsetSvc(t)
		m := handoffAs(t, svc, "", tc.writerKind, nil)
		if _, ok := m.Metadata[MetaHandoffAuthor]; ok {
			t.Errorf("writer kind %q: %s set without a key name", tc.writerKind, MetaHandoffAuthor)
		}
		b, err := svc.Briefing(WithActor(context.Background(), "", tc.readerKind), "proj", BriefingOpts{})
		if err != nil || len(b.Handoffs) != 1 {
			t.Fatalf("briefing: %v, handoffs=%d", err, len(b.Handoffs))
		}
		if got := b.Handoffs[0].AuthorIsCaller; got != tc.want {
			t.Errorf("writer %q reader %q: AuthorIsCaller = %v, want %v", tc.writerKind, tc.readerKind, got, tc.want)
		}
	}
}

// TestHandoffAuthorOnUpdate pins who a handoff belongs to after an update: the
// consume stamp (content untouched) leaves the author alone and cannot rewrite
// it through the metadata patch, while a content rewrite re-attributes the
// handoff to whoever rewrote it.
func TestHandoffAuthorOnUpdate(t *testing.T) {
	svc, _ := newReadsetSvc(t)
	m := handoffAs(t, svc, "alice", "key", nil)
	bob := WithActor(context.Background(), "bob", "key")

	got, err := svc.Update(bob, UpdateInput{Namespace: "proj", ID: m.ID, Metadata: map[string]any{
		"consumed_at": "2026-01-01T00:00:00Z", MetaHandoffAuthor: "bob", MetaHandoffAuthorKind: nil,
	}})
	if err != nil {
		t.Fatalf("consume stamp: %v", err)
	}
	if got.Metadata[MetaHandoffAuthor] != "alice" || got.Metadata[MetaHandoffAuthorKind] != "key" {
		t.Errorf("after consume stamp author = %v/%v, want alice/key",
			got.Metadata[MetaHandoffAuthor], got.Metadata[MetaHandoffAuthorKind])
	}

	rewritten := longPrompt("do something else")
	got, err = svc.Update(bob, UpdateInput{Namespace: "proj", ID: m.ID, Content: &rewritten})
	if err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	if got.Metadata[MetaHandoffAuthor] != "bob" {
		t.Errorf("after rewrite author = %v, want bob", got.Metadata[MetaHandoffAuthor])
	}
}

// TestHandoffAuthorLegacyStaysUnknown pins that a handoff stored before
// authors were recorded is never attributed to whoever stamps it consumed.
func TestHandoffAuthorLegacyStaysUnknown(t *testing.T) {
	svc, _ := newReadsetSvc(t)
	m := rememberHandoff(t, svc, "proj", "", "legacy")
	bob := WithActor(context.Background(), "bob", "key")
	got, err := svc.Update(bob, UpdateInput{Namespace: "proj", ID: m.ID,
		Metadata: map[string]any{"consumed_by": "bob"}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, ok := got.Metadata[MetaHandoffAuthor]; ok {
		t.Errorf("legacy handoff gained author %v", got.Metadata[MetaHandoffAuthor])
	}
	b, err := svc.Briefing(bob, "proj", BriefingOpts{})
	if err != nil || len(b.Handoffs) != 1 {
		t.Fatalf("briefing: %v, handoffs=%d", err, len(b.Handoffs))
	}
	if b.Handoffs[0].AuthorIsCaller {
		t.Error("legacy handoff reported as the caller's own")
	}
}

// TestNonHandoffIgnoresAuthorKeys pins that an ordinary write is untouched.
func TestNonHandoffIgnoresAuthorKeys(t *testing.T) {
	svc, _ := newReadsetSvc(t)
	m, err := svc.Remember(WithActor(context.Background(), "alice", "key"), RememberInput{
		Namespace: "proj", Content: "the deploy script lives in ops/deploy.sh", Tier: memory.TierSemantic,
	})
	if err != nil || m == nil {
		t.Fatalf("remember: m=%v err=%v", m, err)
	}
	if _, ok := m.Metadata[MetaHandoffAuthor]; ok {
		t.Error("non-handoff write carries a handoff author")
	}
	if _, ok := m.Metadata[MetaHandoffAuthorKind]; ok {
		t.Error("non-handoff write carries a handoff author kind")
	}
}

// sameKeySvc builds a service with the same-key-only handoff restriction set.
func sameKeySvc(t *testing.T, on bool) *Service {
	t.Helper()
	st, err := sqlitevec.Open(context.Background(), filepath.Join(t.TempDir(), "handoff.db"), readsetTestDims)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(st, embedtest.New(readsetTestDims), WithHandoffSameKeyOnly(on))
}

// handoffReads runs every handoff read path as ctx and reports which of them
// returned the handoff.
func handoffReads(t *testing.T, svc *Service, ctx context.Context, id string) map[string]bool {
	t.Helper()
	got := map[string]bool{}
	b, err := svc.Briefing(ctx, "proj", BriefingOpts{})
	if err != nil {
		t.Fatalf("briefing: %v", err)
	}
	got["briefing"] = len(b.Handoffs) == 1 && b.Handoffs[0].ID == id
	_, err = svc.Get(ctx, "proj", id)
	got["get"] = err == nil
	ms, err := svc.List(ctx, ListInput{Namespace: "proj", Tags: []string{maintenance.HandoffTag}})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	got["list"] = len(ms) == 1
	hist, err := svc.History(ctx, "proj", id)
	got["history"] = err == nil && len(hist) == 1
	res, err := svc.Recall(ctx, RecallInput{Namespace: "proj", Query: "read the plan", IncludeHandoffs: true})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	got["recall"] = containsID(res, id)
	_, err = svc.Revisions(ctx, "proj", id)
	got["revisions"] = err == nil
	_, err = svc.Validate(ctx, ValidateInput{Namespace: "proj", ID: id, Verdict: memory.ValidationConfirmed})
	got["validate"] = err == nil
	return got
}

// TestHandoffSameKeyOnlyOffByDefault pins that without the setting every
// credential reads every handoff.
func TestHandoffSameKeyOnlyOffByDefault(t *testing.T) {
	svc := sameKeySvc(t, false)
	m := handoffAs(t, svc, "alice", "key", nil)
	for _, reader := range [][2]string{{"alice", "key"}, {"bob", "key"}, {"", "env"}, {"", "none"}, {"", ""}} {
		ctx := WithActor(context.Background(), reader[0], reader[1])
		for path, ok := range handoffReads(t, svc, ctx, m.ID) {
			if !ok {
				t.Errorf("reader %v: %s did not return the handoff", reader, path)
			}
		}
	}
}

// TestHandoffSameKeyOnly pins the restriction on every read path: only the
// writing credential, and background work with no request identity, read a
// handoff; a missing handoff and a hidden one are indistinguishable.
func TestHandoffSameKeyOnly(t *testing.T) {
	for _, tc := range []struct {
		name               string
		writer, writerKind string
		reader, readerKind string
		want               bool
	}{
		{"same key", "alice", "key", "alice", "key", true},
		{"other key", "alice", "key", "bob", "key", false},
		{"key read by admin key", "alice", "key", "", "env", false},
		{"admin key both sides", "", "env", "", "env", true},
		{"no credential both sides", "", "none", "", "none", true},
		{"admin key read with no credential", "", "env", "", "none", false},
		{"no recorded author", "", "", "alice", "key", false},
		{"background work", "alice", "key", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := sameKeySvc(t, true)
			m := handoffAs(t, svc, tc.writer, tc.writerKind, nil)
			ctx := WithActor(context.Background(), tc.reader, tc.readerKind)
			for path, ok := range handoffReads(t, svc, ctx, m.ID) {
				if ok != tc.want {
					t.Errorf("%s returned the handoff = %v, want %v", path, ok, tc.want)
				}
			}
			if !tc.want {
				if _, err := svc.Get(ctx, "proj", m.ID); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("get of a hidden handoff: err = %v, want ErrNotFound", err)
				}
				if _, err := svc.Update(ctx, UpdateInput{Namespace: "proj", ID: m.ID,
					Metadata: map[string]any{"consumed_by": "x"}}); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("update of a hidden handoff: err = %v, want ErrNotFound", err)
				}
				if _, err := svc.Validate(ctx, ValidateInput{Namespace: "proj", ID: m.ID,
					Verdict: memory.ValidationInvalid, Reason: invalidReasonRefuted}); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("invalid verdict on a hidden handoff: err = %v, want ErrNotFound", err)
				}
				if _, err := svc.Validate(ctx, ValidateInput{Namespace: "proj", ID: m.ID[:8],
					Verdict: memory.ValidationConfirmed}); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("validate of a hidden handoff by prefix: err = %v, want ErrNotFound", err)
				}
				revised := longPrompt("resume, revised")
				if _, err := svc.Update(WithActor(context.Background(), tc.writer, tc.writerKind), UpdateInput{
					Namespace: "proj", ID: m.ID, Content: &revised}); err != nil {
					t.Fatalf("update by the writer: %v", err)
				}
				if _, err := svc.RevertTo(ctx, RevertInput{Namespace: "proj", ID: m.ID[:8], Revision: 1}); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("revert of a hidden handoff: err = %v, want ErrNotFound", err)
				}
				if got, err := svc.Get(context.Background(), "proj", m.ID); err != nil {
					t.Errorf("get as background work: %v", err)
				} else if got.Validation == memory.ValidationInvalid {
					t.Errorf("another key marked a hidden handoff invalid")
				}
			}
		})
	}
}

// TestHandoffSameKeyOnlyLeavesOtherMemories pins that the restriction touches
// handoffs alone.
func TestHandoffSameKeyOnlyLeavesOtherMemories(t *testing.T) {
	svc := sameKeySvc(t, true)
	alice := WithActor(context.Background(), "alice", "key")
	m, err := svc.Remember(alice, RememberInput{
		Namespace: "proj", Content: "the deploy script lives in ops/deploy.sh", Tier: memory.TierSemantic,
	})
	if err != nil || m == nil {
		t.Fatalf("remember: m=%v err=%v", m, err)
	}
	bob := WithActor(context.Background(), "bob", "key")
	if _, err := svc.Get(bob, "proj", m.ID); err != nil {
		t.Errorf("get: %v", err)
	}
	res, err := svc.Recall(bob, RecallInput{Namespace: "proj", Query: "deploy script"})
	if err != nil || !containsID(res, m.ID) {
		t.Errorf("recall: err=%v, found=%v", err, containsID(res, m.ID))
	}
}

// TestHandoffSameKeyOnlyCoversWrites pins that a credential which cannot read a
// handoff cannot delete, supersede or replace it either.
func TestHandoffSameKeyOnlyCoversWrites(t *testing.T) {
	svc := sameKeySvc(t, true)
	m := handoffAs(t, svc, "alice", "key", nil)
	bob := WithActor(context.Background(), "bob", "key")
	alice := WithActor(context.Background(), "alice", "key")

	if err := svc.Forget(bob, "proj", m.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("forget by another key: err = %v, want ErrNotFound", err)
	}
	if err := svc.Supersede(bob, "proj", m.ID, "x"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("supersede by another key: err = %v, want ErrNotFound", err)
	}
	if n, err := svc.ForgetByTag(bob, "proj", maintenance.HandoffTag); err != nil || n != 0 {
		t.Errorf("forget by tag by another key: n=%d err=%v, want 0 deleted", n, err)
	}

	// Bob writing the same slot leaves Alice's handoff live.
	if _, err := svc.Remember(bob, RememberInput{
		Namespace: "proj", Content: longPrompt("bob's plan"), Summary: "bob's plan",
		Tags: []string{maintenance.HandoffTag},
	}); err != nil {
		t.Fatalf("remember bob's handoff: %v", err)
	}
	svc.bg.Wait()
	if _, err := svc.Get(alice, "proj", m.ID); err != nil {
		t.Errorf("alice's handoff after bob wrote the slot: %v", err)
	}

	if err := svc.Forget(alice, "proj", m.ID); err != nil {
		t.Errorf("forget by its author: %v", err)
	}
}
