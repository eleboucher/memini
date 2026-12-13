package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// validateEvidenceMaxRunes caps the free-text evidence a verdict may carry.
const validateEvidenceMaxRunes = 1000

// Reasons an invalid verdict may give.
const (
	invalidReasonRefuted  = "refuted"
	invalidReasonOutdated = "outdated"
)

// ValidateInput is a validation verdict on one memory.
type ValidateInput struct {
	Namespace string
	// ID is the full id, or a unique prefix of at least 8 hex characters,
	// resolved as Get resolves it.
	ID      string
	Verdict memory.ValidationState // ValidationConfirmed or ValidationInvalid
	// Reason is "refuted" or "outdated": required when the verdict is invalid,
	// and must be empty when it is confirmed.
	Reason string
	// Evidence is optional free text, at most 1000 runes.
	Evidence string
}

// Validate records a verdict on a memory and returns the stored row, always
// under its full id.
//
// A confirmation stamps validated_at and the hash of the confirmed content and
// summary, and raises a long-term fact's confidence by the corroboration step
// when the row has not been touched within corroborateCooldown. Confirming a
// row a verdict or contradiction closed reopens it and restores the confidence
// it had before it was closed, without growing it. An invalid verdict closes
// validity the way a contradiction does.
//
// Errors: ErrInvalidInput for bad input or a superseded row, store.ErrNotFound
// for no such id or prefix (or a handoff the request may not read), and *AmbiguousIDError (errors.Is store.ErrConflict)
// when a prefix matches two or more memories.
func (s *Service) Validate(ctx context.Context, in ValidateInput) (*memory.Memory, error) {
	if err := checkValidateInput(in); err != nil {
		return nil, err
	}
	m, err := s.store.Get(ctx, in.Namespace, in.ID)
	if errors.Is(err, store.ErrNotFound) {
		m, err = s.getByIDPrefix(ctx, in.Namespace, in.ID, err)
	}
	if err != nil {
		return nil, err
	}
	if !s.handoffVisible(ctx, m) {
		return nil, store.ErrNotFound
	}
	if m.SupersededBy != nil {
		return nil, invalidInputf("validate: memory %q is superseded by %q; validate its successor", m.ID, *m.SupersededBy)
	}
	now := s.now()
	v := store.Verdict{State: in.Verdict, Reason: in.Reason, At: now, Confidence: verdictConfidence(m, in.Verdict, now)}
	if in.Verdict == memory.ValidationConfirmed {
		v.Hash = memory.ValidationHash(m.Content, m.Summary)
	}
	// Once the verdict is stored, the re-read and the event run on the durable
	// context too: a client that disconnects mid-call must not leave a stored
	// verdict without its activity record.
	vctx, vcancel := store.DurableCtx(ctx)
	defer vcancel()
	if err := s.store.ApplyVerdict(vctx, in.Namespace, m.ID, v); err != nil {
		return nil, err
	}
	got, err := s.store.Get(vctx, in.Namespace, m.ID)
	s.logMemoryEvent(vctx, store.EventValidate, in.Namespace, m, validateDetail(in, m, got))
	if err != nil {
		return nil, err
	}
	return got, nil
}

// checkValidateInput rejects a verdict the store must never see.
func checkValidateInput(in ValidateInput) error {
	if strings.TrimSpace(in.ID) == "" {
		return invalidInputf("validate: id is required")
	}
	switch in.Verdict {
	case memory.ValidationConfirmed:
		if in.Reason != "" {
			return invalidInputf("validate: reason %q is only for verdict %q", in.Reason, memory.ValidationInvalid)
		}
	case memory.ValidationInvalid:
		if in.Reason != invalidReasonRefuted && in.Reason != invalidReasonOutdated {
			return invalidInputf("validate: verdict %q needs reason %q or %q, got %q",
				memory.ValidationInvalid, invalidReasonRefuted, invalidReasonOutdated, in.Reason)
		}
	default:
		return invalidInputf("validate: verdict %q: want %q or %q",
			in.Verdict, memory.ValidationConfirmed, memory.ValidationInvalid)
	}
	if n := utf8.RuneCountInString(in.Evidence); n > validateEvidenceMaxRunes {
		return invalidInputf("validate: evidence is %d characters, at most %d allowed", n, validateEvidenceMaxRunes)
	}
	return nil
}

// verdictConfidence is the confidence a verdict writes, nil to leave the
// stored value (or, when a confirmation reopens a closed row, to let the store
// restore the confidence saved when it was closed). Only a long-term row with
// a confidence has one to write.
func verdictConfidence(m *memory.Memory, verdict memory.ValidationState, now time.Time) *float64 {
	if m.Tier.Term() != memory.LongTerm || m.Confidence == nil {
		return nil
	}
	if verdict == memory.ValidationInvalid {
		c := invalidatedConfidence(m, now)
		return &c
	}
	if closedAt(m, now) || now.Sub(m.UpdatedAt) < corroborateCooldown {
		return nil
	}
	c := memory.GrowConfidence(m.EffectiveConfidence(now))
	return &c
}

// closedAt reports whether m's validity has ended by now.
func closedAt(m *memory.Memory, now time.Time) bool {
	return m.ValidTo != nil && !m.ValidTo.After(now)
}

// invalidOrClosed reports whether m is out of live recall by an invalid
// verdict or a validity window that has ended by now. Background paths check
// it on a fresh read before acting on a row they selected earlier.
func invalidOrClosed(m *memory.Memory, now time.Time) bool {
	return m.Validation == memory.ValidationInvalid || closedAt(m, now)
}

// validateDetail is the validate event's detail: verdict always, reason for an
// invalid verdict, evidence when given, and reopened when a confirmation
// reopened a closed row. after is nil when the post-verdict re-read failed.
func validateDetail(in ValidateInput, before, after *memory.Memory) map[string]any {
	d := map[string]any{"verdict": string(in.Verdict)}
	if in.Verdict == memory.ValidationInvalid {
		d["reason"] = in.Reason
	}
	if in.Evidence != "" {
		d["evidence"] = in.Evidence
	}
	if in.Verdict == memory.ValidationConfirmed && before.ValidTo != nil && after != nil && after.ValidTo == nil {
		d["reopened"] = true
	}
	return d
}

// rejectValidToOnInvalid returns ErrInvalidInput when existing is invalid and
// in.ValidTo is non-nil and differs from existing.ValidTo. A nil in.ValidTo, or
// one equal to the stored value (what Update re-sends), passes. Only a
// confirmation reopens an invalid row.
func rejectValidToOnInvalid(in RememberInput, existing *memory.Memory) error {
	if existing == nil || existing.Validation != memory.ValidationInvalid || in.ValidTo == nil {
		return nil
	}
	if existing.ValidTo != nil && in.ValidTo.Equal(*existing.ValidTo) {
		return nil
	}
	return invalidInputf(`remember: memory %q is marked invalid; valid_to cannot be changed. `+
		`Confirm it with memory_validate (verdict "confirmed") to reopen it`, existing.ID)
}
