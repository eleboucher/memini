package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// Durable promotion.
//
// With a JobStore, Promote does not distill inline. It claims each batch of
// pending sources for a promote job by writing the job's key onto every
// source (metadata promote_job), and only then enqueues the job, so a worker
// can never claim a batch that is still being marked. The job distills the
// sources it still owns, saves the facts in its payload, and writes them one
// at a time, recording each in the payload as it goes. A retry resumes from
// the payload: it never distills again and never rewrites a fact it already
// applied, even one the user has since invalidated or forgotten. Before a
// pending fact is written, the sources it names are read again, and a fact
// whose source is gone, superseded, invalidated or closed is recorded as done
// without being written. Each fact
// carries promote_key ("<job key>:<index>"), which covers a crash between a
// write and the payload save that records it. Finally the sources are stamped
// with promoted_at, as the inline path does, and the job completes.
//
// A process that stops after marking sources but before enqueueing leaves
// them stranded: they carry a promote_job whose job does not exist. The next
// tick selects them again under a fresh key.

const (
	promoteJobKey = "promote_job" // metadata key on a source: the key of the job that owns it
	promoteKey    = "promote_key" // metadata key on a fact: "<job key>:<fact index>"
)

// promoteFact is the part of a RememberInput a promoted fact needs, in JSON
// form. The unexported automatic flag is not stored: every promoted fact is
// an automatic write, and input sets it.
type promoteFact struct {
	Content            string            `json:"content"`
	Authorship         memory.Authorship `json:"authorship,omitempty"`
	Summary            string            `json:"summary,omitempty"`
	Tier               memory.Tier       `json:"tier"`
	Level              memory.Level      `json:"level"`
	Tags               []string          `json:"tags,omitempty"`
	Metadata           map[string]any    `json:"metadata,omitempty"`
	Confidence         *float64          `json:"confidence,omitempty"`
	AssessedImportance *float64          `json:"assessed_importance,omitempty"`
	// CopyToHome is the capture home a personal preference is also copied
	// into after it is written (see copyToHome); "" for none.
	CopyToHome string `json:"copy_to_home,omitempty"`
}

// input is the Remember call that writes f into ns.
func (f promoteFact) input(ns string) RememberInput {
	return RememberInput{
		Namespace: ns, Content: f.Content, Summary: f.Summary, Tier: f.Tier, Level: f.Level,
		Tags: f.Tags, Metadata: f.Metadata, Confidence: f.Confidence,
		AssessedImportance: f.AssessedImportance, Authorship: f.Authorship, automatic: true,
	}
}

// promotePayload is a promote job's payload.
type promotePayload struct {
	SourceIDs []string      `json:"source_ids"`
	Distilled bool          `json:"distilled"`      // true once Facts is final, even when empty
	Done      []int         `json:"done,omitempty"` // indexes into Facts already applied; a retry never writes these again
	Facts     []promoteFact `json:"facts,omitempty"`
}

// claimPromoteBatches selects the pending sources among eps (listed from ns),
// marks each batch of up to promoteBatch with a fresh job key, and returns
// one job per batch that has at least one marked source. The jobs are not
// enqueued here: the caller enqueues them once every batch is marked.
//
// A source is pending when it has been recalled at least promoteMinAccess
// times (or a write-time distill of it failed, see releaseForRetry), carries
// no promoted_at (rows stamped by an older binary included),
// and carries no promote_job, or one whose job no longer exists (stranded).
func (s *Service) claimPromoteBatches(ctx context.Context, js store.JobStore, ns string, eps []*memory.Memory, now time.Time) []store.Job {
	exists := map[string]bool{}
	var pending []*memory.Memory
	for _, m := range eps {
		if (m.AccessCount < s.promoteMinAccess && distillAttempts(m) == 0) || alreadyPromoted(m) {
			continue
		}
		if key := promoteOwner(m); key != "" {
			live, seen := exists[key]
			if !seen {
				var err error
				if live, err = js.JobExists(ctx, store.JobPromote, key); err != nil {
					// Leave it for the next tick rather than risk two owners.
					slog.WarnContext(ctx, "promote: checking a source's job failed", "namespace", ns, "id", m.ID, "err", err)
					live = true
				}
				exists[key] = live
			}
			if live {
				continue
			}
		}
		pending = append(pending, m)
	}
	var jobs []store.Job
	for start := 0; start < len(pending); start += promoteBatch {
		batch := pending[start:min(start+promoteBatch, len(pending))]
		key := s.newID()
		marked := s.claimPromoteSources(ctx, batch, key, now)
		if len(marked) == 0 {
			continue
		}
		ids := make([]string, len(marked))
		for i, m := range marked {
			ids[i] = m.ID
		}
		payload, err := json.Marshal(promotePayload{SourceIDs: ids})
		if err != nil {
			// A struct of strings always marshals; the marked sources are
			// stranded and selected again next tick.
			slog.WarnContext(ctx, "promote: encoding the job payload failed", "namespace", ns, "err", err)
			continue
		}
		jobs = append(jobs, store.Job{Kind: store.JobPromote, Key: key, Namespace: ns, Payload: payload})
	}
	return jobs
}

// claimPromoteSources re-reads each listed source and marks the ones still
// promotable and unchanged in ownership with promote_job = key, returning the
// marked ones. Like stampPromoted, the re-read keeps a row closed or claimed
// since the listing from being promoted. Best-effort: a source that fails to
// be marked is not in the job and stays eligible.
func (s *Service) claimPromoteSources(ctx context.Context, listed []*memory.Memory, key string, now time.Time) []*memory.Memory {
	batch := make([]*memory.Memory, 0, len(listed))
	for _, m := range listed {
		cur, err := s.store.Get(ctx, m.Namespace, m.ID)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				slog.WarnContext(ctx, "promote: re-read source", "id", m.ID, "err", err)
			}
			continue
		}
		if !promotable(cur, now) || promoteOwner(cur) != promoteOwner(m) {
			continue
		}
		batch = append(batch, cur)
	}
	marked, _ := s.markSources(ctx, batch, promoteJobKey, key, now)
	return marked
}

// runPromoteJobs enqueues the jobs Promote just claimed sources for, in one
// call, then drains every due promote job. It returns the facts written,
// counting jobs that then failed.
func (s *Service) runPromoteJobs(ctx context.Context, js store.JobStore, jobs []store.Job) (int, error) {
	if len(jobs) > 0 {
		if _, err := js.EnqueueJobs(ctx, jobs); err != nil {
			// Their sources are stranded and selected again next tick.
			slog.WarnContext(ctx, "promote: enqueueing jobs failed", "jobs", len(jobs), "err", err)
		}
	}
	_, written, err := s.drainJobs(ctx, store.JobPromote)
	return written, err
}

// runPromoteJob is the promote job handler. written is the number of facts
// this run stored.
func (s *Service) runPromoteJob(ctx context.Context, job store.Job) (written int, err error) {
	js, ok := s.jobStore()
	if !ok {
		return 0, errors.New("promote job without a job store")
	}
	var p promotePayload
	if err := json.Unmarshal(job.Payload, &p); err != nil {
		return 0, fmt.Errorf("decode promote payload: %w", err)
	}
	now := s.now()
	if !p.Distilled {
		kept, err := s.loadPromoteSources(ctx, job, p.SourceIDs, now)
		if err != nil || len(kept) == 0 {
			return 0, err
		}
		var facts []promoteFact
		if s.distiller != nil {
			if facts, err = s.distillFacts(ctx, job.Namespace, kept, now); err != nil {
				return 0, err
			}
		} else {
			facts = s.heuristicFacts(kept)
		}
		ids := make([]string, len(kept))
		for i, m := range kept {
			ids[i] = m.ID
		}
		p = promotePayload{SourceIDs: ids, Distilled: true, Facts: facts}
		if owned, err := saveJobPayload(ctx, js, job, p); !owned || err != nil {
			return 0, err
		}
	}

	if pending := len(p.Facts) - len(p.Done); pending > 0 {
		// The job's namespace no longer holds any of its sources (they were
		// moved or removed since the distill step): write nothing.
		anyReadable, err := s.anyPromoteSourceReadable(ctx, job.Namespace, p.SourceIDs)
		if err != nil {
			return 0, err
		}
		if !anyReadable {
			slog.InfoContext(ctx, "promote: no source of the job is readable in its namespace; writing nothing",
				"namespace", job.Namespace, "key", job.Key)
			return 0, nil
		}
	}

	failed := 0
	for i, f := range p.Facts {
		if slices.Contains(p.Done, i) {
			continue
		}
		key := job.Key + ":" + strconv.Itoa(i)
		found, err := s.store.List(ctx, job.Namespace, store.Filter{
			Metadata: map[string]string{promoteKey: key}, IncludeSuperseded: true, IncludeExpired: true,
		}, 1)
		if err != nil {
			return written, fmt.Errorf("look up promoted fact %s: %w", key, err)
		}
		if len(found) == 0 {
			// A source closed since the distill step (forgotten, superseded,
			// invalidated or past its valid_to) must not come back as a fact.
			live, err := s.promoteFactSourcesLive(ctx, job.Namespace, f, p.SourceIDs, now)
			if err != nil {
				return written, err
			}
			if !live {
				p.Done = append(p.Done, i)
				if owned, err := saveJobPayload(ctx, js, job, p); !owned || err != nil {
					return written, err
				}
				continue
			}
			in := f.input(job.Namespace)
			in.Metadata = withPromoteKey(in.Metadata, key)
			stored, err := s.Remember(ctx, in)
			if err != nil {
				slog.WarnContext(ctx, "promote: store fact", "namespace", job.Namespace, "key", key, "err", err)
				failed++
				continue
			}
			written++
			s.copyFactToHome(ctx, f, job.Namespace, stored, in)
		}
		p.Done = append(p.Done, i)
		if owned, err := saveJobPayload(ctx, js, job, p); !owned || err != nil {
			return written, err
		}
	}
	if failed > 0 {
		return written, fmt.Errorf("%d of %d promoted facts failed to store", failed, len(p.Facts))
	}
	return written, s.stampPromoteSources(ctx, job, p.SourceIDs, now)
}

// loadPromoteSources reads the job's sources in payload order and keeps the
// ones it still owns: present, marked with this job's key, not stamped, not
// superseded and not invalidated or closed. A source that is gone was
// forgotten, expired or evicted while the job waited; one never marked was
// left by a process that stopped mid-claim and is selected again later.
func (s *Service) loadPromoteSources(ctx context.Context, job store.Job, ids []string, now time.Time) ([]*memory.Memory, error) {
	var kept []*memory.Memory
	for _, id := range ids {
		m, err := s.store.Get(ctx, job.Namespace, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("load promote source %s: %w", id, err)
		}
		if promoteOwner(m) != job.Key || !promotable(m, now) {
			continue
		}
		kept = append(kept, m)
	}
	return kept, nil
}

// factSourceIDs returns the sources a promoted fact names: metadata
// source_ids (distilled facts), else promoted_from, else the whole batch.
// source_ids is a []string when the fact was just distilled and a []any once
// it has been through the job payload's JSON.
func factSourceIDs(f promoteFact, batch []string) []string {
	var ids []string
	switch v := f.Metadata["source_ids"].(type) {
	case []string:
		ids = v
	case []any:
		for _, x := range v {
			if id, ok := x.(string); ok && id != "" {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) > 0 {
		return ids
	}
	if id, ok := f.Metadata["promoted_from"].(string); ok && id != "" {
		return []string{id}
	}
	return batch
}

// promoteFactSourcesLive reports whether every source f names is still in ns,
// not superseded and not invalidated or closed. A read error other than
// not-found fails the attempt.
func (s *Service) promoteFactSourcesLive(ctx context.Context, ns string, f promoteFact, batch []string, now time.Time) (bool, error) {
	for _, id := range factSourceIDs(f, batch) {
		m, err := s.store.Get(ctx, ns, id)
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("re-read promote source %s: %w", id, err)
		}
		if m.SupersededBy != nil || invalidOrClosed(m, now) {
			return false, nil
		}
	}
	return true, nil
}

// anyPromoteSourceReadable reports whether ns still holds at least one of ids.
func (s *Service) anyPromoteSourceReadable(ctx context.Context, ns string, ids []string) (bool, error) {
	for _, id := range ids {
		_, err := s.store.Get(ctx, ns, id)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return false, fmt.Errorf("re-read promote source %s: %w", id, err)
		}
	}
	return false, nil
}

// stampPromoteSources stamps the job's sources with promoted_at, skipping any
// gone, closed, already stamped or owned by another job since.
func (s *Service) stampPromoteSources(ctx context.Context, job store.Job, ids []string, now time.Time) error {
	batch, err := s.loadPromoteSources(ctx, job, ids, now)
	if err != nil {
		return err
	}
	if _, err := s.markSources(ctx, batch, "promoted_at", now.UTC().Format(time.RFC3339), now); err != nil {
		return fmt.Errorf("stamp promoted sources: %w", err)
	}
	return nil
}

// saveJobPayload stores p as the job's payload. false means a later claim
// owns the job and this attempt stops.
func saveJobPayload(ctx context.Context, js store.JobStore, job store.Job, p promotePayload) (bool, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return false, fmt.Errorf("encode promote payload: %w", err)
	}
	owned, err := js.SaveJobPayload(ctx, job.ID, job.Claim, raw)
	if err != nil {
		return false, fmt.Errorf("save promote payload: %w", err)
	}
	return owned, nil
}

// withPromoteKey returns a copy of meta with promote_key set, leaving the
// payload's map untouched.
func withPromoteKey(meta map[string]any, key string) map[string]any {
	out := make(map[string]any, len(meta)+1)
	maps.Copy(out, meta)
	out[promoteKey] = key
	return out
}

// promoteOwner is the key of the promote job that claimed m, or "".
func promoteOwner(m *memory.Memory) string {
	key, _ := m.Metadata[promoteJobKey].(string)
	return key
}
