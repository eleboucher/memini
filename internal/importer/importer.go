// Package importer bulk-loads memories exported from other memory systems
// (agentmemory, mem0, mnemory) or memini's own format. The local backend embeds
// content and writes to the store, preserving source IDs and timestamps; the
// remote backend POSTs to a running memini's REST API.
package importer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/redact"
	"github.com/eleboucher/memini/internal/sanitize"
	"github.com/eleboucher/memini/internal/store"
)

// Record is the portable, source-agnostic shape every adapter produces.
type Record struct {
	ID         string
	Namespace  string
	Tier       memory.Tier
	Content    string
	Summary    string
	Tags       []string
	Metadata   map[string]any
	Importance float64
	CreatedAt  time.Time  // zero -> import time
	UpdatedAt  time.Time  // zero -> CreatedAt
	ExpiresAt  *time.Time // nil -> tier default measured from CreatedAt

	// The fields below are carried only by a memini restore (SourceMemini);
	// every other source stores AuthorshipImported and ignores them.
	Authorship    memory.Authorship
	Confidence    *float64 // nil -> Options.Confidence or the import seed
	Citations     []memory.Citation
	ValidatedAt   *time.Time
	ValidatedHash string
	Validation    memory.ValidationState
	ValidFrom     *time.Time // nil -> CreatedAt
	ValidTo       *time.Time // nil -> open, except on an invalid record (see toMemory)
}

// Options tune an import run.
type Options struct {
	// DefaultNamespace scopes records whose source carried no namespace.
	DefaultNamespace string
	// ForceNamespace, when set, overrides every record's namespace (the explicit
	// "merge everything into one pool" opt-in). The original namespace is
	// preserved in metadata["import_source_namespace"] so the merge is reversible
	// with `memini namespace split`.
	ForceNamespace string
	// Source names the export format, used to stamp a provenance tag
	// (import:<source>:<date>) and to seed deterministic record IDs.
	Source Source
	// DefaultImportance is applied to records whose source carried no importance
	// (reported as 0), so bulk imports rank below curated, source-scored
	// memories. 0 disables the floor.
	DefaultImportance float64
	// Confidence overrides the seed corroboration for durable imported facts
	// (e.g. a trusted re-import). nil uses the low default import seed.
	Confidence *float64
	// SkipExisting checks the store for a record's ID before writing and counts
	// it as a duplicate instead of clobbering an existing memory's access
	// counters. Combined with deterministic IDs this makes re-imports idempotent.
	// Only honored by the local backend.
	SkipExisting bool
	// DedupContent skips a record whose exact (redacted) content already exists
	// in the same namespace+tier — in the store or earlier in this batch — before
	// embedding, counting it as a duplicate. Catches cross-id exact repeats that
	// id-based SkipExisting misses. Only honored by the local backend.
	DedupContent bool
	// SkipDistill asks a remote server to store each record without write-time
	// fact building (skip_distill on POST /v1/memories). The local backend
	// writes straight to the store and never distils, so it ignores this.
	SkipDistill bool
	// DryRun resolves namespaces and runs the quality gates but writes nothing;
	// the Report's namespace histogram still reflects where records would land.
	DryRun bool
	// BatchSize bounds how many records are written per batch.
	BatchSize int
	// OnProgress is called after each batch with (processed, total).
	// It may be nil.
	OnProgress func(done, total int)
	// MinContentLen drops records whose trimmed content is shorter than this,
	// filtering out stubs from a low-quality bulk import. 0 disables the gate.
	MinContentLen int
	// MinImportance drops records below this importance. 0 disables the gate;
	// note sources that carry no importance report 0, so any positive value
	// skips them.
	MinImportance float64
}

// Report summarizes an import run.
type Report struct {
	Total      int            `json:"total"`
	Imported   int            `json:"imported"`
	Skipped    int            `json:"skipped"`              // dropped before write (failed a quality gate)
	Duplicates int            `json:"duplicates,omitempty"` // already present, left untouched (SkipExisting)
	Namespaces map[string]int `json:"namespaces,omitempty"` // records resolved per destination namespace
	Errors     []string       `json:"errors,omitempty"`
	// PinsNotCarried counts records a remote restore wrote without a pinned or
	// handoff tag, or with its importance capped, because the server applies
	// its automatic-write rules to captured and imported rows.
	PinsNotCarried int `json:"pins_not_carried,omitempty"`
	// ValidationNotCarried counts records whose validation fields or citations
	// a remote restore could not send.
	ValidationNotCarried int `json:"validation_not_carried,omitempty"`
}

// importIDNamespace seeds deterministic, content-addressed IDs for imported
// records that carry none, so re-importing the same export is idempotent
// instead of inserting duplicates with fresh random IDs.
var importIDNamespace = uuid.MustParse("6f9e4d2a-7c3b-4e15-9a8d-2b1c0f6e5a44")

// deterministicID derives a stable UUIDv5 from the source, destination
// namespace and content, so the same record imported twice yields the same ID.
func deterministicID(src Source, ns, content string) string {
	return uuid.NewSHA1(importIDNamespace, []byte(string(src)+"\x00"+ns+"\x00"+content)).String()
}

const defaultBatchSize = 64

// writeResult is one batch's outcome. A non-nil error from batchWriter aborts
// the run (a failure that would recur for every record, e.g. embedding or auth);
// per-record failures are collected in errs instead.
type writeResult struct {
	imported             int
	duplicates           int
	pinsNotCarried       int
	validationNotCarried int
	errs                 []string
}

// batchWriter persists a batch of records.
type batchWriter func(ctx context.Context, recs []Record, opts Options) (writeResult, error)

// Importer bulk-loads records via a configured backend.
type Importer struct {
	write     batchWriter
	batchSize int
	now       func() time.Time
}

// NewLocal builds an Importer that embeds and writes directly to the store.
func NewLocal(st store.Store, e embed.Embedder) *Importer {
	lw := &localWriter{store: st, embedder: e, now: time.Now}
	return &Importer{write: lw.write, batchSize: defaultBatchSize, now: time.Now}
}

// NewRemote builds an Importer that POSTs records to a remote memini server.
func NewRemote(c *RemoteClient) *Importer {
	return &Importer{write: c.write, batchSize: 32, now: time.Now}
}

// Import writes records, skipping those that fail the quality gates (empty or
// below MinContentLen/MinImportance) and continuing past per-record failures
// (collected in the Report).
func (im *Importer) Import(ctx context.Context, recs []Record, opts Options) (Report, error) {
	rep := Report{Total: len(recs)}
	batch := opts.BatchSize
	if batch <= 0 {
		batch = im.batchSize
	}
	if batch <= 0 {
		batch = defaultBatchSize
	}

	clean := make([]Record, 0, len(recs))
	for _, r := range recs {
		// Drop runtime plumbing that isn't knowledge: peel an untrusted-metadata
		// preamble off the front, then skip the turn whole if what remains is
		// cron/subagent framing. Order (strip then check) mirrors the OpenClaw
		// plugin's capture-time filter so re-importing content captured before that
		// fix doesn't reintroduce it.
		r.Content = stripRuntimePreambles(r.Content)
		if isNoiseFraming(r.Content) {
			rep.Skipped++
			continue
		}
		if len(strings.TrimSpace(r.Content)) < max(1, opts.MinContentLen) {
			rep.Skipped++
			continue
		}
		if r.Importance < opts.MinImportance {
			rep.Skipped++
			continue
		}
		clean = append(clean, r)
	}

	// Resolve final namespaces, stamp provenance, apply the importance floor and
	// deterministic IDs once — before any backend write, and so the namespace
	// histogram reflects exactly where records land (or would, under DryRun).
	rep.Namespaces = finalizeRecords(clean, opts, im.now().UTC())

	if opts.DryRun {
		if opts.OnProgress != nil {
			opts.OnProgress(rep.Total, rep.Total)
		}
		return rep, nil
	}

	if opts.OnProgress != nil {
		opts.OnProgress(rep.Skipped, rep.Total)
	}

	for start := 0; start < len(clean); start += batch {
		end := min(start+batch, len(clean))
		res, err := im.write(ctx, clean[start:end], opts)
		rep.Imported += res.imported
		rep.Duplicates += res.duplicates
		rep.PinsNotCarried += res.pinsNotCarried
		rep.ValidationNotCarried += res.validationNotCarried
		rep.Errors = append(rep.Errors, res.errs...)
		if opts.OnProgress != nil {
			opts.OnProgress(min(end, len(clean))+rep.Skipped, rep.Total)
		}
		if err != nil {
			return rep, err
		}
	}
	return rep, nil
}

// finalizeRecords resolves each record's destination namespace, stamps import
// provenance (a dated tag plus source metadata), preserves any namespace a merge
// would erase, applies the importance floor to unscored records and assigns a
// deterministic ID to records that carry none. It mutates recs in place and
// returns the per-namespace histogram.
func finalizeRecords(recs []Record, opts Options, now time.Time) map[string]int {
	hist := make(map[string]int, 4)
	today := now.Format("2006-01-02")
	for i := range recs {
		r := &recs[i]
		orig := r.Namespace
		ns := resolveNamespace(r.Namespace, opts.DefaultNamespace)
		if opts.ForceNamespace != "" {
			ns = opts.ForceNamespace
		}
		r.Namespace = ns
		hist[ns]++

		if opts.Source != "" {
			r.Tags = appendUnique(r.Tags, fmt.Sprintf("import:%s:%s", opts.Source, today))
			r.Metadata = withMeta(r.Metadata, "import_source", string(opts.Source))
		}
		// A merge that discards a real source namespace records it so the
		// move/split recovery tool can reconstruct the original scoping.
		if ns != orig && orig != "" {
			r.Metadata = withMeta(r.Metadata, "import_source_namespace", orig)
		}
		if r.Importance == 0 && opts.DefaultImportance > 0 {
			r.Importance = opts.DefaultImportance
		}
		if r.ID == "" {
			r.ID = deterministicID(opts.Source, ns, r.Content)
		}
	}
	return hist
}

// appendUnique appends tag to tags unless it is already present.
func appendUnique(tags []string, tag string) []string {
	if slices.Contains(tags, tag) {
		return tags
	}
	return append(tags, tag)
}

// localWriter embeds a batch and upserts each record into the store.
type localWriter struct {
	store    store.Store
	embedder embed.Embedder
	now      func() time.Time
}

func (lw *localWriter) write(ctx context.Context, recs []Record, opts Options) (writeResult, error) {
	var res writeResult
	// Scrub before anything reads the text: the embedder is often a remote
	// service, so a secret must be gone before the embed call, not just before
	// the row is stored.
	scrubbed := make([]Record, 0, len(recs))
	for _, r := range recs {
		r = scrubRecord(r)
		if r.Content == "" {
			res.errs = append(res.errs, fmt.Sprintf("%s: content is empty after sanitization", r.ID))
			continue
		}
		scrubbed = append(scrubbed, r)
	}
	recs = scrubbed
	// Filter before the (expensive) embed call: a re-import of an already-stored
	// record (by id, SkipExisting) or an exact-content repeat (by fingerprint,
	// DedupContent) costs a lookup, not an embed plus upsert the post-import
	// dedup pass would later have to tombstone.
	pending := recs
	if opts.SkipExisting || opts.DedupContent {
		var seen map[string]struct{} // (namespace, tier, fingerprint) seen earlier in this batch
		if opts.DedupContent {
			seen = make(map[string]struct{}, len(recs))
		}
		pending = make([]Record, 0, len(recs))
		for _, r := range recs {
			if opts.SkipExisting {
				switch _, err := lw.store.Get(ctx, r.Namespace, r.ID); {
				case err == nil:
					res.duplicates++
					continue
				case errors.Is(err, store.ErrNotFound): // genuinely new by id
				default:
					// A transient store error must not fall through to a blind
					// upsert that would clobber the record we couldn't verify.
					res.errs = append(res.errs, fmt.Sprintf("%s: existence check: %v", r.ID, err))
					continue
				}
			}
			if opts.DedupContent {
				tier := effectiveTier(r)
				fp := memory.Fingerprint(r.Content)
				key := r.Namespace + "\x00" + string(tier) + "\x00" + fp
				if _, dup := seen[key]; dup {
					res.duplicates++
					continue
				}
				switch _, err := lw.store.GetByFingerprint(ctx, r.Namespace, tier, fp, lw.now()); {
				case err == nil:
					res.duplicates++
					continue
				case errors.Is(err, store.ErrNotFound):
					seen[key] = struct{}{}
				default:
					res.errs = append(res.errs, fmt.Sprintf("%s: fingerprint check: %v", r.ID, err))
					continue
				}
			}
			pending = append(pending, r)
		}
	}
	if len(pending) == 0 {
		return res, nil
	}

	texts := make([]string, len(pending))
	for i, r := range pending {
		texts[i] = r.Content
	}
	vecs, err := lw.embedder.Embed(embed.WithBackground(ctx), texts)
	if err != nil {
		return res, fmt.Errorf("import: embed: %w", err)
	}
	for i, r := range pending {
		m := lw.toMemory(r, opts)
		m.Embedding = vecs[i]
		if err := lw.keepElevation(ctx, m, opts); err != nil {
			res.errs = append(res.errs, fmt.Sprintf("%s: existing row check: %v", m.ID, err))
			continue
		}
		if err := lw.store.Upsert(ctx, m); err != nil {
			res.errs = append(res.errs, fmt.Sprintf("%s: %v", m.ID, err))
			continue
		}
		res.imported++
	}
	return res, nil
}

// scrubRecord redacts credentials from a record and strips corrupted bytes from
// its text, in the order the service write path applies them.
func scrubRecord(r Record) Record {
	r.Content = sanitize.Clean(redact.Secrets(r.Content))
	r.Summary = sanitize.Clean(redact.Secrets(r.Summary))
	r.Metadata = redact.Metadata(r.Metadata)
	if len(r.Tags) > 0 {
		tags := make([]string, len(r.Tags))
		for i, t := range r.Tags {
			tags[i] = redact.Secrets(t)
		}
		r.Tags = tags
	}
	return r
}

// keepElevation carries a pin, handoff tag or elevated importance from the
// stored row onto m when an import from another system overwrites it: the
// upsert replaces tags wholesale, and a person's pin must survive an automatic
// re-send. A restore (SourceMemini) writes the row as the export recorded it,
// and with SkipExisting an existing id never reaches here, so neither reads
// the store.
func (lw *localWriter) keepElevation(ctx context.Context, m *memory.Memory, opts Options) error {
	if opts.Source == SourceMemini || opts.SkipExisting {
		return nil
	}
	existing, err := lw.store.Get(ctx, m.Namespace, m.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil
	case err != nil:
		return err
	}
	m.Tags, m.Importance = maintenance.KeepElevation(m.Tags, m.Importance, existing)
	return nil
}

// effectiveTier is the tier a record is stored under. Untyped imports default
// to episodic (90d TTL) rather than durable semantic: bulk imports of unknown
// quality should age out unless recall reinforces them, not live forever. Used
// both by toMemory and by the content-dedup fingerprint lookup, so the dedup
// check is scoped to the same (namespace, tier) the store indexes.
func effectiveTier(r Record) memory.Tier {
	if r.Tier.Valid() {
		return r.Tier
	}
	return memory.TierEpisodic
}

// toMemory maps a finalized, scrubbed Record (namespace, ID, importance already
// resolved by finalizeRecords) to a stored memory, applying tier and timestamp defaults.
func (lw *localWriter) toMemory(r Record, opts Options) *memory.Memory {
	now := lw.now().UTC()
	created := r.CreatedAt
	if created.IsZero() {
		created = now
	}
	updated := r.UpdatedAt
	if updated.IsZero() {
		updated = created
	}
	tier := effectiveTier(r)
	validFrom := created
	tags, importance := r.Tags, min(max(r.Importance, 0), 1)
	if opts.Source != SourceMemini {
		tags, importance = maintenance.LimitAutomaticWrite(tags, importance)
	}
	m := &memory.Memory{
		ID:             r.ID,
		Namespace:      r.Namespace,
		Tier:           tier,
		Content:        r.Content,
		Summary:        r.Summary,
		Tags:           tags,
		Metadata:       r.Metadata,
		Importance:     importance,
		CreatedAt:      created,
		UpdatedAt:      updated,
		LastAccessedAt: updated,
		ValidFrom:      &validFrom,
	}
	if r.ExpiresAt != nil {
		m.ExpiresAt = r.ExpiresAt
	} else if ttl := tier.DefaultTTL(); ttl > 0 {
		exp := created.Add(ttl)
		m.ExpiresAt = &exp
	}
	m.Confidence = importConfidence(r, opts, tier)
	if opts.Source == SourceMemini {
		// A restore keeps what the export recorded, including an empty
		// authorship (a row written before authorship existed).
		m.Authorship = r.Authorship
		m.Citations = r.Citations
		m.ValidatedAt = r.ValidatedAt
		m.ValidatedHash = r.ValidatedHash
		m.Validation = r.Validation
		if r.ValidFrom != nil {
			m.ValidFrom = r.ValidFrom
		}
		m.ValidTo = r.ValidTo
		if m.Validation == memory.ValidationInvalid && m.ValidTo == nil {
			// An invalid row is out of recall by its closed window; an export
			// that did not carry valid_to must not bring it back.
			closed := updated
			if r.ValidatedAt != nil {
				closed = *r.ValidatedAt
			}
			m.ValidTo = &closed
		}
	} else {
		m.Authorship = memory.AuthorshipImported
	}
	return m
}

// importConfidence is the confidence an imported record is stored with: a
// caller-supplied value (a trusted import) first, then the value a restore
// recorded, then the low import seed for durable tiers. Durable imports start
// uncorroborated: a bulk-imported "fact" must earn trust through
// recall/re-observation before it outranks facts the agent established itself.
// Short-term tiers carry none unless a restore recorded one.
func importConfidence(r Record, opts Options, tier memory.Tier) *float64 {
	var c float64
	switch {
	case opts.Confidence != nil && tier.Term() == memory.LongTerm:
		c = *opts.Confidence
	case opts.Source == SourceMemini && r.Confidence != nil:
		c = *r.Confidence
	case tier.Term() == memory.LongTerm:
		c = memory.ConfidenceSeedImported
	default:
		return nil
	}
	return &c
}

// resolveNamespace picks the record's namespace, the run default, or "default".
func resolveNamespace(ns, fallback string) string {
	if ns != "" {
		return ns
	}
	if fallback != "" {
		return fallback
	}
	return "default"
}
