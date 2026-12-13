package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// Revisions returns the stored prior versions of one memory, newest first.
// store.ErrNotFound when the memory is absent or is a handoff the request may
// not read; empty when the store keeps none.
// The id is taken verbatim, as History takes it.
func (s *Service) Revisions(ctx context.Context, namespace, id string) ([]store.Revision, error) {
	m, err := s.store.Get(ctx, namespace, id)
	if err != nil {
		return nil, err
	}
	if !s.handoffVisible(ctx, m) {
		return nil, store.ErrNotFound
	}
	rs, ok := s.store.(store.RevisionStore)
	if !ok {
		return nil, nil
	}
	return rs.ListRevisions(ctx, namespace, id, 0)
}

// RevertInput names a revision to restore.
type RevertInput struct {
	Namespace string
	ID        string // full id, or a unique prefix of at least 8 hex characters, as Service.Validate takes
	Revision  int64  // store.Revision.Seq
	Home      string // forwarded to UpdateInput
	Author    string // forwarded to UpdateInput
}

// RevertTo restores a revision's content, summary, tags, importance and citations
// through Update. Authorship and the validation columns are not written: the row keeps
// whatever verdict and authorship it has now. Errors: store.ErrNotFound (no such id,
// prefix or revision), *AmbiguousIDError (the prefix matches two or more;
// errors.Is(err, store.ErrConflict)), ErrInvalidInput (Revision < 1),
// ErrUnsupported (the store keeps no revisions).
//
// Because the validation columns are kept, reverting to the text that was
// confirmed makes its confirmation date show again (the stored hash matches),
// and reverting an invalid memory restores its text but leaves it closed.
func (s *Service) RevertTo(ctx context.Context, in RevertInput) (*memory.Memory, error) {
	if in.Revision < 1 {
		return nil, invalidInputf("revert: revision must be at least 1, got %d", in.Revision)
	}
	rs, ok := s.store.(store.RevisionStore)
	if !ok {
		return nil, ErrUnsupported
	}
	cur, err := s.store.Get(ctx, in.Namespace, in.ID)
	if errors.Is(err, store.ErrNotFound) {
		cur, err = s.getByIDPrefix(ctx, in.Namespace, in.ID, err)
	}
	if err != nil {
		return nil, err
	}
	if !s.handoffVisible(ctx, cur) {
		return nil, store.ErrNotFound
	}
	rev, err := rs.GetRevision(ctx, in.Namespace, cur.ID, in.Revision)
	if err != nil {
		return nil, err
	}
	upd := UpdateInput{
		Namespace: in.Namespace, ID: cur.ID, Home: in.Home, Author: in.Author,
		Content: &rev.Content, Summary: &rev.Summary,
		// Non-nil so an empty set is restored as empty rather than kept.
		Tags:      append([]string{}, rev.Tags...),
		Citations: append([]memory.Citation{}, rev.Citations...),
	}
	// A non-nil Importance clears the LLM's assessment, so send it only when it
	// actually changes. Update cannot write 0 (its keep sentinel), so a revision
	// holding 0 leaves the stored importance as it is.
	if rev.Importance != cur.Importance && rev.Importance != 0 {
		imp := rev.Importance
		upd.Importance = &imp
	}
	ctx = s.withRevisionCause(ctx, store.RevisionRevert, fmt.Sprintf("revert to revision %d", in.Revision))
	return s.Update(ctx, upd)
}

// withRevisionCause returns ctx carrying cause with the request's actor and the
// service clock. A cause already on ctx wins, so an outer caller's label is kept.
func (s *Service) withRevisionCause(ctx context.Context, cause, reason string) context.Context {
	if _, ok := store.RevisionCauseFrom(ctx); ok {
		return ctx
	}
	a := actorFromContext(ctx)
	return store.WithRevisionCause(ctx, store.RevisionCause{
		Cause: cause, Actor: a.name, ActorKind: a.kind, Reason: reason, At: s.now(),
	})
}
