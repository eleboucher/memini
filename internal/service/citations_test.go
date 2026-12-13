package service_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
)

func TestCitationsRoundTripAndUpdate(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	cs := []memory.Citation{{Path: "internal/store/store.go", LineStart: 249, Symbol: "MarkContradicted"}}
	m, err := svc.Remember(ctx, service.RememberInput{Namespace: "n", Content: "MarkContradicted stamps valid_to", Tier: memory.TierSemantic, Citations: cs})
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.Get(ctx, "n", m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Citations, cs) {
		t.Fatalf("stored citations = %+v", got.Citations)
	}
	// A tags-only update keeps them.
	got, err = svc.Update(ctx, service.UpdateInput{Namespace: "n", ID: m.ID, Tags: []string{"x"}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Citations, cs) {
		t.Errorf("tags-only update dropped citations: %+v", got.Citations)
	}
	// A non-nil slice replaces them.
	repl := []memory.Citation{{Path: "internal/store/sqlite/memories.go", LineStart: 10, LineEnd: 20}}
	got, err = svc.Update(ctx, service.UpdateInput{Namespace: "n", ID: m.ID, Citations: repl})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Citations, repl) {
		t.Errorf("replacement not stored: %+v", got.Citations)
	}
	// A non-nil empty slice clears them.
	got, err = svc.Update(ctx, service.UpdateInput{Namespace: "n", ID: m.ID, Citations: []memory.Citation{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Citations) != 0 {
		t.Errorf("empty slice did not clear: %+v", got.Citations)
	}
	// Invalid citations are rejected on both paths.
	_, err = svc.Remember(ctx, service.RememberInput{Namespace: "n", Content: "another durable fact here", Tier: memory.TierSemantic,
		Citations: []memory.Citation{{Path: "../secrets"}}})
	if !errors.Is(err, service.ErrInvalidInput) {
		t.Errorf("remember with traversal path: %v", err)
	}
	_, err = svc.Update(ctx, service.UpdateInput{Namespace: "n", ID: m.ID, Citations: []memory.Citation{{Path: "/abs"}}})
	if !errors.Is(err, service.ErrInvalidInput) {
		t.Errorf("update with absolute path: %v", err)
	}
}

// An edit hides the confirmation date, and restoring the confirmed text shows it again.
func TestValidatedDateFollowsTheText(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	const text = "The release branch is cut from main every Tuesday."
	m, err := svc.Remember(ctx, service.RememberInput{Namespace: "n", Content: text, Tier: memory.TierSemantic})
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationConfirmed})
	if err != nil || got.ShownValidatedAt() == nil {
		t.Fatalf("confirm: %+v err %v", got, err)
	}
	at := *got.ShownValidatedAt()
	edited := "The release branch is cut from main every Thursday."
	got, err = svc.Update(ctx, service.UpdateInput{Namespace: "n", ID: m.ID, Content: &edited})
	if err != nil || got.ShownValidatedAt() != nil || got.Validation != memory.ValidationConfirmed || got.ValidatedAt == nil {
		t.Fatalf("after edit: shown=%v state=%q stored=%v err %v", got.ShownValidatedAt(), got.Validation, got.ValidatedAt, err)
	}
	back := text
	got, err = svc.Update(ctx, service.UpdateInput{Namespace: "n", ID: m.ID, Content: &back})
	if err != nil || got.ShownValidatedAt() == nil || !got.ShownValidatedAt().Equal(at) {
		t.Fatalf("after restoring the text: shown=%v, want %v (err %v)", got.ShownValidatedAt(), at, err)
	}
}

// Remember by ID returns the struct it built; it must carry the stored verdict.
func TestRememberByIDReportsStoredVerdict(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	const text = "Deploys are frozen on the last Friday of each month."
	m, err := svc.Remember(ctx, service.RememberInput{Namespace: "n", Content: text, Tier: memory.TierSemantic})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Validate(ctx, service.ValidateInput{Namespace: "n", ID: m.ID, Verdict: memory.ValidationConfirmed}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Remember(ctx, service.RememberInput{Namespace: "n", ID: m.ID, Content: text, Tier: memory.TierSemantic, Tags: []string{"x"}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Validation != memory.ValidationConfirmed || got.ValidatedAt == nil || got.ShownValidatedAt() == nil {
		t.Errorf("remember by id dropped the verdict: state=%q at=%v hash=%q", got.Validation, got.ValidatedAt, got.ValidatedHash)
	}
}
