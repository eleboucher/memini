package sqlitevec

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	sqlitevec "github.com/asg017/sqlite-vec-go-bindings/ncruces"
	_ "github.com/ncruces/go-sqlite3/driver" // registers the database/sql "sqlite3" driver

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// overFetch multiplies k for vector search so post-filtering (expiry,
// supersession, tier) still leaves roughly k live results.
const overFetch = 4

// maxVecK is the largest k sqlite-vec accepts in a vec0 KNN query
// (SQLITE_VEC_VEC0_K_MAX); a larger value is an error, not a clamp.
const maxVecK = 4096

// memoryColumns is the canonical column order for scanning a memory row.
const memoryColumns = `id, namespace, tier, content, summary, metadata, tags, importance,
	created_at, updated_at, last_accessed_at, access_count, expires_at, superseded_by,
	valid_from, valid_to, confidence, assessed_importance, level, linked_memory_ids, embed_state,
	authorship, citations, validated_at, validated_hash, validation_state`

// Store is a sqlite-vec backed store.Store.
type Store struct {
	db      *sql.DB
	dims    int
	metrics store.Metrics
	// dropStopwords makes KeywordSearch leave stopwords out of its query.
	dropStopwords bool
	// allowVecResize lets Open accept a vector table of another width; the
	// caller then switches it with ResizeVectors (see vecarchive.go).
	allowVecResize bool
	// ftsNamespace is whether the keyword index has the namespace column (see
	// ftsns.go). False keeps the statements of a store that was never migrated.
	ftsNamespace bool
	// vecMetadata is whether the vector index has the tier and liveness
	// columns (see vecmeta.go).
	vecMetadata bool
	// revisionCap is the per-memory revision cap Upsert enforces (<= 0: none).
	// Atomic because SetRevisionCap may run while writes are in flight.
	revisionCap atomic.Int64
}

// Option configures a Store at Open.
type Option func(*Store)

// WithStopwordFilter makes KeywordSearch drop English stopwords from the query
// before matching, as the Postgres backend's text search already does. Without
// it every word of the query is searched, so "the" and "is" match most rows. A
// query made only of stopwords is searched as it is.
func WithStopwordFilter() Option { return func(s *Store) { s.dropStopwords = true } }

// WithVectorResize makes Open accept a vector table created with a width other
// than dims instead of failing, so the caller can archive its vectors and
// resize it (MEMINI_EMBED_KEEP_RETIRED). Until then the store cannot write
// vectors.
func WithVectorResize() Option { return func(s *Store) { s.allowVecResize = true } }

var _ store.Store = (*Store)(nil)

// SetMetrics installs an observability sink. Passing nil disables metrics.
func (s *Store) SetMetrics(m store.Metrics) {
	if m == nil {
		s.metrics = store.NopMetrics()
		return
	}
	s.metrics = m
}

// Open opens (creating if needed) the sqlite database at path and ensures the
// schema exists for the given embedding dimensionality.
func Open(ctx context.Context, path string, dims int, opts ...Option) (*Store, error) {
	if dims <= 0 {
		return nil, fmt.Errorf("sqlitevec: dims must be positive, got %d", dims)
	}
	// openDSN (dims_migrate.go) carries the _txlock=immediate and pragma setup
	// every writer of this database shares.
	db, err := sql.Open("sqlite3", openDSN(path))
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: open: %w", err)
	}
	s := &Store{db: db, dims: dims, metrics: store.NopMetrics()}
	for _, opt := range opts {
		opt(s)
	}
	s.revisionCap.Store(store.DefaultRevisionMaxPerMemory)
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.openFTSNamespace(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.openVecMetadata(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// backfillColumns are columns added after the original memories schema. On an
// existing DB the CREATE TABLE in migrate is a no-op, so each is ALTER-added
// here before any index or query references it.
var backfillColumns = []struct{ name, decl string }{
	{"valid_from", colInt},
	{"valid_to", colInt},
	{"confidence", "REAL"},
	{"assessed_importance", "REAL"},
	{"fingerprint", colTextEmpty},
	{"level", colTextEmpty},
	{"linked_memory_ids", "TEXT NOT NULL DEFAULT '[]'"},
	// Deferred-repair state (see store.RepairStore). These live on the memory
	// rather than in a job table so the state commits in the same transaction
	// as the write that needs it — there is no enqueue to lose. '' is
	// store.RepairNone, so every pre-existing row migrates into "healthy" for
	// free and an older binary simply ignores the columns.
	{"embed_state", colTextEmpty},
	{"embed_attempts", "INTEGER NOT NULL DEFAULT 0"},
	{"embed_next_run_at", colInt},
	{"embed_last_error", colTextEmpty},
	// Provenance: who wrote the memory, what it cites, and the last validation
	// verdict. Empty/NULL reads back as "not recorded".
	{"authorship", colTextEmpty},
	{"citations", "TEXT NOT NULL DEFAULT '[]'"},
	{"validated_at", colInt},
	{"validated_hash", colTextEmpty},
	{"validation_state", colTextEmpty},
}

// Column declarations shared by more than one entry above.
const (
	colInt       = "INTEGER"
	colTextEmpty = "TEXT NOT NULL DEFAULT ''"
)

func (s *Store) migrate(ctx context.Context) error {
	// pins was named project_map until the terminology cleanup; rename an
	// existing table in place, before the CREATE below can plant a fresh
	// empty pins next to it, so old installs keep their rows.
	if err := s.renamePinsTable(ctx); err != nil {
		return err
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS memories (
			rowid            INTEGER PRIMARY KEY,
			id               TEXT NOT NULL UNIQUE,
			namespace        TEXT NOT NULL,
			tier             TEXT NOT NULL,
			content          TEXT NOT NULL,
			summary          TEXT NOT NULL DEFAULT '',
			metadata         TEXT NOT NULL DEFAULT '{}',
			tags             TEXT NOT NULL DEFAULT '[]',
			importance       REAL NOT NULL DEFAULT 0,
			created_at       INTEGER NOT NULL,
			updated_at       INTEGER NOT NULL,
			last_accessed_at INTEGER NOT NULL,
			access_count     INTEGER NOT NULL DEFAULT 0,
			expires_at       INTEGER,
			superseded_by    TEXT,
			valid_from       INTEGER,
			valid_to         INTEGER,
			confidence       REAL,
			assessed_importance REAL,
			fingerprint      TEXT NOT NULL DEFAULT '',
			level            TEXT NOT NULL DEFAULT '',
			linked_memory_ids TEXT NOT NULL DEFAULT '[]'
		)`,
		`CREATE INDEX IF NOT EXISTS idx_memories_namespace ON memories(namespace)`,
		// ListPage walks a namespace in ID order one page at a time; without
		// this every page would sort the rest of the namespace.
		`CREATE INDEX IF NOT EXISTS idx_memories_namespace_id ON memories(namespace, id)`,
		`CREATE INDEX IF NOT EXISTS idx_memories_expires ON memories(expires_at)`,
		// namespace is a partition key so KNN can isolate namespaces efficiently.
		fmt.Sprintf(`CREATE VIRTUAL TABLE IF NOT EXISTS vec_memories USING vec0(
			namespace TEXT partition key,
			embedding float[%d]
		)`, s.dims),
		// Porter stemming so queries match morphological variants (move/moved/moving).
		`CREATE VIRTUAL TABLE IF NOT EXISTS fts_memories USING fts5(content, summary, tags, tokenize='porter unicode61')`,
		// Chunked embedding (see chunks.go): additive, so a store that never
		// turns MEMINI_CHUNK_EMBED on simply carries two empty tables, and an
		// older binary against this schema ignores them.
		`CREATE TABLE IF NOT EXISTS memory_chunks (
			rowid        INTEGER PRIMARY KEY,
			memory_rowid INTEGER NOT NULL,
			chunk_idx    INTEGER NOT NULL,
			text         TEXT NOT NULL DEFAULT '',
			UNIQUE(memory_rowid, chunk_idx)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_chunks_memory ON memory_chunks(memory_rowid)`,
		fmt.Sprintf(`CREATE VIRTUAL TABLE IF NOT EXISTS vec_chunks USING vec0(
			namespace TEXT partition key,
			embedding float[%d]
		)`, s.dims),
		// ListUnchunked/CountUnchunked filter on length(content) every backfill
		// tick, forever; without this expression index each tick is a full-table
		// scan computing the length of every content blob.
		`CREATE INDEX IF NOT EXISTS idx_memories_content_len ON memories(length(content))`,
		// Purge chunk rows orphaned by a binary whose expiry sweep predated the
		// chunk cascade. Idempotent and cheap against a healthy store; without
		// it an orphan could sit on a freed rowid until an insert reuses it.
		// vec_chunks first: the mapping rows are the only way to reach its rows.
		`DELETE FROM vec_chunks WHERE rowid IN (
			SELECT c.rowid FROM memory_chunks c
			LEFT JOIN memories m ON m.rowid = c.memory_rowid
			WHERE m.rowid IS NULL)`,
		`DELETE FROM memory_chunks WHERE memory_rowid NOT IN (SELECT rowid FROM memories)`,
		// Key/value store for store-level metadata (e.g. the embedding model the
		// vectors were produced with — see EmbedModel/SetEmbedModel).
		`CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		// namespace_links records cross-namespace read links (namespace-cascade
		// design, see store.LinkStore); tiers is a JSON array of memory.Tier
		// strings, created_at an RFC3339 string.
		`CREATE TABLE IF NOT EXISTS namespace_links (
			src_ns     TEXT NOT NULL,
			dst_ns     TEXT NOT NULL,
			tiers      TEXT NOT NULL DEFAULT '[]',
			note       TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			PRIMARY KEY (src_ns, dst_ns)
		)`,
		// api_keys records API credentials (see store.APIKeyStore): key_hash is
		// the hex SHA-256 of the secret (the secret itself is never stored) and
		// is UNIQUE so GetAPIKeyByHash's auth-path lookup can rely on an index;
		// created_at is an RFC3339 string, as with namespace_links above.
		// default_ns is also ALTER-added below for databases created before it.
		`CREATE TABLE IF NOT EXISTS api_keys (
			name       TEXT PRIMARY KEY,
			key_hash   TEXT NOT NULL UNIQUE,
			home_ns    TEXT NOT NULL DEFAULT '',
			default_ns TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			disabled   INTEGER NOT NULL DEFAULT 0,
			admin      INTEGER NOT NULL DEFAULT 0,
			read_only  INTEGER NOT NULL DEFAULT 0
		)`,
		// memory_events is the activity log (see store.EventLogStore): one row
		// per (operation, memory), rows of one operation sharing op_id. The
		// memory_* columns are a snapshot, not a join — they keep the feed a
		// single query and keep a forget event readable after its memory is
		// gone. Timestamps are unix millis, as in memories above.
		`CREATE TABLE IF NOT EXISTS memory_events (
			id             INTEGER PRIMARY KEY,
			op_id          TEXT NOT NULL,
			kind           TEXT NOT NULL,
			namespace      TEXT NOT NULL,
			query          TEXT NOT NULL DEFAULT '',
			memory_id      TEXT NOT NULL DEFAULT '',
			memory_ns      TEXT NOT NULL DEFAULT '',
			memory_tier    TEXT NOT NULL DEFAULT '',
			memory_summary TEXT NOT NULL DEFAULT '',
			rank           INTEGER NOT NULL DEFAULT 0,
			score          REAL,
			detail         TEXT NOT NULL DEFAULT '{}',
			actor          TEXT NOT NULL DEFAULT '',
			actor_kind     TEXT NOT NULL DEFAULT '',
			created_at     INTEGER NOT NULL
		)`,
		// The read path is always newest-first, optionally narrowed by namespace;
		// the (created_at DESC, id DESC) tail matches ListEvents' ordering so the
		// keyset cursor walks the index.
		`CREATE INDEX IF NOT EXISTS idx_memory_events_ns_time ON memory_events(namespace, created_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_events_time ON memory_events(created_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_events_memory ON memory_events(memory_id)`,
		// pins records project→namespace pins (see store.PinStore,
		// the config-handshake redesign): key is "remote:<canonical-remote>" or
		// "path:<absolute-toplevel>"; created_at/updated_at are RFC3339 strings,
		// as with api_keys/namespace_links above.
		`CREATE TABLE IF NOT EXISTS pins (
			key        TEXT PRIMARY KEY,
			namespace  TEXT NOT NULL,
			note       TEXT NOT NULL DEFAULT '',
			created_by TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_pins_ns ON pins(namespace)`,
		// Vectors of retired embedding models (MEMINI_EMBED_KEEP_RETIRED, see
		// vecarchive.go); empty unless that setting is on.
		`CREATE TABLE IF NOT EXISTS vector_archive (
			model       TEXT NOT NULL,
			dims        INTEGER NOT NULL,
			namespace   TEXT NOT NULL,
			memory_id   TEXT NOT NULL,
			fingerprint TEXT NOT NULL,
			embedding   BLOB NOT NULL,
			archived_at INTEGER NOT NULL,
			PRIMARY KEY (model, dims, namespace, memory_id)
		)`,
		// memory_revisions holds a memory's prior versions (see
		// store.RevisionStore). No namespace column: reads join memories, so a
		// Reassign carries them along and the foreign key drops them with a
		// hard delete (foreign_keys is on for every connection, see Open).
		// UNIQUE(memory_id, seq) also serves the cascade's child lookup.
		// Timestamps are unix millis, as in memories.
		`CREATE TABLE IF NOT EXISTS memory_revisions (
			id               INTEGER PRIMARY KEY,
			memory_id        TEXT NOT NULL REFERENCES memories(id) ON DELETE CASCADE,
			seq              INTEGER NOT NULL,
			content          TEXT NOT NULL,
			summary          TEXT NOT NULL DEFAULT '',
			tags             TEXT NOT NULL DEFAULT '[]',
			importance       REAL NOT NULL DEFAULT 0,
			confidence       REAL,
			authorship       TEXT NOT NULL DEFAULT '',
			citations        TEXT NOT NULL DEFAULT '[]',
			validation_state TEXT NOT NULL DEFAULT '',
			validated_at     INTEGER,
			changed_at       INTEGER NOT NULL,
			actor            TEXT NOT NULL DEFAULT '',
			actor_kind       TEXT NOT NULL DEFAULT '',
			cause            TEXT NOT NULL DEFAULT '',
			reason           TEXT NOT NULL DEFAULT '',
			UNIQUE(memory_id, seq)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_revisions_changed ON memory_revisions(changed_at)`,
		// memory_jobs is the durable job queue (see store.JobStore). memory_id
		// is NULL for a batch job; a memory-tied job goes with its memory on a
		// hard delete. claims is the claim token, never reset; AUTOINCREMENT
		// keeps a completed job's id from being reused, so (id, claims) never
		// names two different claims. For a parked job next_run_at holds the
		// park instant. Timestamps are unix millis, as in memories.
		`CREATE TABLE IF NOT EXISTS memory_jobs (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			kind        TEXT NOT NULL,
			dedup_key   TEXT NOT NULL,
			namespace   TEXT NOT NULL,
			memory_id   TEXT REFERENCES memories(id) ON DELETE CASCADE,
			payload     TEXT NOT NULL DEFAULT '{}',
			state       TEXT NOT NULL DEFAULT 'pending',
			attempts    INTEGER NOT NULL DEFAULT 0,
			rearms      INTEGER NOT NULL DEFAULT 0,
			claims      INTEGER NOT NULL DEFAULT 0,
			next_run_at INTEGER NOT NULL DEFAULT 0,
			last_error  TEXT NOT NULL DEFAULT '',
			created_at  INTEGER NOT NULL,
			updated_at  INTEGER NOT NULL,
			UNIQUE(kind, dedup_key)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_jobs_claim ON memory_jobs(kind, next_run_at, id) WHERE state = 'pending'`,
		`CREATE INDEX IF NOT EXISTS idx_memory_jobs_memory ON memory_jobs(memory_id)`,
	}
	for _, q := range stmts {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("sqlitevec: migrate: %w\nstatement: %s", err, q)
		}
	}
	if !s.allowVecResize {
		if err := s.verifyVecDims(ctx); err != nil {
			return err
		}
	}
	for _, c := range backfillColumns {
		if err := s.addColumnIfMissing(ctx, "memories", c.name, c.decl); err != nil {
			return err
		}
	}
	// api_keys.default_ns was added after the table first shipped; ALTER-add
	// it so databases created before it migrate in place.
	if err := s.addColumnIfMissing(ctx, "api_keys", "default_ns", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	// api_keys.settings holds the per-key store.ClientSettings override
	// (config-handshake redesign) as a JSON object; '{}' means no override.
	if err := s.addColumnIfMissing(ctx, "api_keys", "settings", "TEXT NOT NULL DEFAULT '{}'"); err != nil {
		return err
	}
	// api_keys.admin holds the per-key admin capability (admin-keys redesign);
	// see store.APIKey.Admin's doc.
	if err := s.addColumnIfMissing(ctx, "api_keys", "admin", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	// api_keys.read_only holds the per-key read-only capability (see
	// store.APIKey.ReadOnly). Defaulting to 0 is what keeps every pre-existing
	// key read-write across the upgrade.
	if err := s.addColumnIfMissing(ctx, "api_keys", "read_only", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	// api_keys.namespaces holds the per-key namespace allowlist (see
	// store.APIKey.Namespaces) as a JSON array; '[]' means not restricted, which
	// is what every pre-existing key gets.
	if err := s.addColumnIfMissing(ctx, "api_keys", "namespaces", "TEXT NOT NULL DEFAULT '[]'"); err != nil {
		return err
	}
	// Mark the hash of every namespace-limited key (store.RestrictedKeyHashPrefix)
	// so a release that predates the limits refuses the key rather than serving
	// it unlimited. Re-run at every open, it also re-marks a limited key whose
	// secret an older release rotated.
	if _, err := s.db.ExecContext(ctx, `UPDATE api_keys SET key_hash = ? || key_hash
		WHERE namespaces <> '[]' AND substr(key_hash, 1, ?) <> ?`,
		store.RestrictedKeyHashPrefix, len(store.RestrictedKeyHashPrefix), store.RestrictedKeyHashPrefix); err != nil {
		return fmt.Errorf("sqlitevec: mark restricted api key hashes: %w", err)
	}
	// memory_events.actor/actor_kind carry activity attribution (admin-keys T5):
	// who performed each operation. Added after the table first shipped, so
	// ALTER-add them for databases created before attribution existed; a legacy
	// row keeps the '' default, which renders as "unknown" (see store.Event).
	if err := s.addColumnIfMissing(ctx, "memory_events", "actor", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.addColumnIfMissing(ctx, "memory_events", "actor_kind", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	// After the backfill: on an old DB the fingerprint column exists only now.
	if _, err := s.db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_memories_fingerprint ON memories(namespace, tier, fingerprint)`); err != nil {
		return fmt.Errorf("sqlitevec: migrate: create idx_memories_fingerprint: %w", err)
	}
	// Likewise embed_state/embed_next_run_at: the repair claim runs on every
	// poll tick forever, so it must be an index range scan over just the
	// outstanding repairs. Partial, so repaired rows leave the index and it
	// stays small permanently — unlike the metadata-marker scan it replaces,
	// which was a per-namespace full table scan through json_each.
	if _, err := s.db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_memories_repair ON memories(embed_next_run_at, id)
			WHERE embed_state <> ''`); err != nil {
		return fmt.Errorf("sqlitevec: migrate: create idx_memories_repair: %w", err)
	}
	return nil
}

// renamePinsTable renames a pre-rename project_map table to pins, once. A
// fresh database (neither table) and an already-renamed one (only pins) are
// no-ops. If both exist — an old binary re-created project_map after the
// rename (a rollback window) and may have written pins into it — the stray's
// rows are folded into pins and the stray is dropped, so no pin silently
// vanishes; on a key conflict the stray row wins (it is the later write, the
// same last-write-wins rule as PutPins) while created_at/created_by keep the
// pins row's values, as PutPins does. SQLite keeps the old index name across
// a table rename, so the index is dropped here and migrate's CREATE INDEX
// rebuilds idx_pins_ns.
func (s *Store) renamePinsTable(ctx context.Context) error {
	hasTable := func(name string) (bool, error) {
		var n int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n); err != nil {
			return false, fmt.Errorf("sqlitevec: inspect %s: %w", name, err)
		}
		return n > 0, nil
	}
	hasOld, err := hasTable("project_map")
	if err != nil {
		return err
	}
	if !hasOld {
		return nil
	}
	hasNew, err := hasTable("pins")
	if err != nil {
		return err
	}
	if !hasNew {
		if _, err := s.db.ExecContext(ctx, `ALTER TABLE project_map RENAME TO pins`); err != nil {
			// A concurrent migrate (another server process or the CLI on the
			// same file) may have renamed it between the check and the ALTER;
			// if the end state is what we wanted, the race is benign.
			if old, err2 := hasTable("project_map"); err2 == nil && !old {
				if now, err2 := hasTable("pins"); err2 == nil && now {
					return nil
				}
			}
			return fmt.Errorf("sqlitevec: rename project_map to pins: %w", err)
		}
		if _, err := s.db.ExecContext(ctx, `DROP INDEX IF EXISTS idx_project_map_ns`); err != nil {
			return fmt.Errorf("sqlitevec: drop idx_project_map_ns: %w", err)
		}
		return nil
	}
	// Both exist: fold the stray forward, then drop it (its index goes with it).
	// The WHERE true is SQLite's required disambiguator for INSERT..SELECT..ON CONFLICT.
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO pins (key, namespace, note, created_by, created_at, updated_at)
		 SELECT key, namespace, note, created_by, created_at, updated_at FROM project_map WHERE true
		 ON CONFLICT(key) DO UPDATE SET
			namespace=excluded.namespace, note=excluded.note, updated_at=excluded.updated_at`); err != nil {
		return fmt.Errorf("sqlitevec: fold stray project_map into pins: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `DROP TABLE project_map`); err != nil {
		return fmt.Errorf("sqlitevec: drop stray project_map: %w", err)
	}
	return nil
}

// verifyVecDims fails Open when an existing vec_memories table has a different
// embedding width than the configured dims. CREATE VIRTUAL TABLE IF NOT EXISTS
// is a no-op on an existing table, so otherwise a dims change would only
// surface as opaque sqlite-vec mismatch errors on every Upsert.
func (s *Store) verifyVecDims(ctx context.Context) error {
	var ddl string
	err := s.db.QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type='table' AND name='vec_memories'`).Scan(&ddl)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // table absent (should not happen post-migrate)
	}
	if err != nil {
		return fmt.Errorf("sqlitevec: inspect vec_memories: %w", err)
	}
	got, err := parseVecDims(ddl)
	if err != nil {
		return err
	}
	if got != s.dims {
		return fmt.Errorf("sqlitevec: store was created with %d embedding dims but is configured for %d; "+
			"set MEMINI_EMBED_DIMS=%d to match the existing data, run `memini reembed --dims-changed` "+
			"to rebuild the vector index at the new width and re-embed every memory, set "+
			"MEMINI_REEMBED_ON_DIMS_CHANGE=true to do that automatically at startup, or set "+
			"MEMINI_EMBED_KEEP_RETIRED=true to change the width while keeping the current vectors", got, s.dims, got)
	}
	// Chunk vectors are the same space and must be the same width; a mismatch
	// there would return garbage from chunk recall just as silently.
	return s.verifyChunkVecDims(ctx)
}

// parseVecDims extracts N from a vec0 "embedding float[N]" column declaration.
func parseVecDims(ddl string) (int, error) {
	_, after, ok := strings.Cut(ddl, "float[")
	if !ok {
		return 0, fmt.Errorf("sqlitevec: cannot find embedding dimension in vec_memories schema")
	}
	inside, _, ok := strings.Cut(after, "]")
	if !ok {
		return 0, fmt.Errorf("sqlitevec: malformed vec_memories schema (no closing ] for float[)")
	}
	n, err := strconv.Atoi(strings.TrimSpace(inside))
	if err != nil {
		return 0, fmt.Errorf("sqlitevec: parse vec_memories dimension: %w", err)
	}
	return n, nil
}

// addColumnIfMissing adds column to table if it is not already present, so
// schema additions are safe to run against an existing database.
func (s *Store) addColumnIfMissing(ctx context.Context, table, column, decl string) error {
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return fmt.Errorf("sqlitevec: inspect %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil // already present
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, decl))
	if err != nil {
		return fmt.Errorf("sqlitevec: add column %s.%s: %w", table, column, err)
	}
	return nil
}

// encodeUpsertJSON encodes the JSON-valued columns Upsert writes: metadata,
// tags, linked memory ids and citations.
func encodeUpsertJSON(m *memory.Memory) (meta, tags, linked []byte, citations string, err error) {
	if meta, err = json.Marshal(store.OrEmptyMap(m.Metadata)); err != nil {
		return nil, nil, nil, "", fmt.Errorf("sqlitevec: marshal metadata: %w", err)
	}
	if tags, err = json.Marshal(store.OrEmptySlice(m.Tags)); err != nil {
		return nil, nil, nil, "", fmt.Errorf("sqlitevec: marshal tags: %w", err)
	}
	linkedIDs := m.LinkedMemoryIDs
	if linkedIDs == nil {
		linkedIDs = []string{}
	}
	if linked, err = json.Marshal(linkedIDs); err != nil {
		return nil, nil, nil, "", fmt.Errorf("sqlitevec: marshal linked memory ids: %w", err)
	}
	if citations, err = encodeCitations(m.Citations); err != nil {
		return nil, nil, nil, "", fmt.Errorf("sqlitevec: %w", err)
	}
	return meta, tags, linked, citations, nil
}

// Upsert inserts or replaces a memory and its vector/keyword index entries.
// When m.Embedding is empty the row is stored with no vec_memories entry
// (keyword index still written) — the write path used when embedding
// generation is unavailable; any other length must equal the store's dims.
func (s *Store) Upsert(ctx context.Context, m *memory.Memory) error {
	if len(m.Embedding) != 0 && len(m.Embedding) != s.dims {
		return fmt.Errorf("sqlitevec: embedding has %d dims, store expects %d", len(m.Embedding), s.dims)
	}
	metaJSON, tagsJSON, linkedJSON, citationsJSON, err := encodeUpsertJSON(m)
	if err != nil {
		return err
	}
	var vec []byte
	if len(m.Embedding) != 0 {
		vec, err = sqlitevec.SerializeFloat32(m.Embedding)
		if err != nil {
			return fmt.Errorf("sqlitevec: serialize embedding: %w", err)
		}
	}

	fp := memory.Fingerprint(m.Content)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var rowID int64
	var existingNS, existingFP, existingContent, existingSummary string
	var op string
	err = tx.QueryRowContext(ctx,
		`SELECT rowid, namespace, fingerprint, content, summary FROM memories WHERE id = ?`, m.ID).
		Scan(&rowID, &existingNS, &existingFP, &existingContent, &existingSummary)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		op = "insert"
		res, ierr := tx.ExecContext(ctx, `INSERT INTO memories
			(id, namespace, tier, content, summary, metadata, tags, importance,
			 created_at, updated_at, last_accessed_at, access_count, expires_at, superseded_by,
			 valid_from, valid_to, confidence, assessed_importance, fingerprint, level,
			 linked_memory_ids, embed_state, embed_next_run_at,
			 authorship, citations, validated_at, validated_hash, validation_state)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			m.ID, m.Namespace, string(m.Tier), m.Content, m.Summary, string(metaJSON), string(tagsJSON),
			m.Importance, ms(m.CreatedAt), ms(m.UpdatedAt), ms(m.LastAccessedAt), m.AccessCount,
			msPtr(m.ExpiresAt), strPtr(m.SupersededBy), msPtr(m.ValidFrom), msPtr(m.ValidTo), f64Ptr(m.Confidence),
			f64Ptr(m.AssessedImportance), fp, string(m.Level), string(linkedJSON), m.EmbedState,
			repairDueAt(m.EmbedState),
			string(m.Authorship), citationsJSON, msPtr(m.ValidatedAt), m.ValidatedHash, string(m.Validation))
		if ierr != nil {
			return fmt.Errorf("sqlitevec: insert memory: %w", ierr)
		}
		if rowID, ierr = res.LastInsertId(); ierr != nil {
			return ierr
		}
	case err != nil:
		return fmt.Errorf("sqlitevec: lookup memory: %w", err)
	default:
		op = "update"
		if existingNS != m.Namespace {
			return fmt.Errorf("sqlitevec: id %q exists in namespace %q: %w", m.ID, existingNS, store.ErrConflict)
		}
		// A text change keeps the prior version, read before the UPDATE below
		// rewrites it.
		if err := s.captureTextChange(ctx, tx, m, existingContent, existingSummary); err != nil {
			return err
		}
		// created_at is intentionally absent: it is immutable after insert. So
		// are the validation columns: only a validation verdict may change them,
		// never a write-back of a possibly stale snapshot.
		// Including it let an update-by-ID (CreatedAt=now) corrupt recency
		// ranking and GetByFingerprint's created_at DESC ordering.
		// While the stored row is invalid, valid_to, confidence and the two
		// invalidated_ metadata keys belong to ApplyVerdict: the stored values
		// are kept so a stale snapshot cannot reopen the row or lose the
		// confidence a confirmation restores. Every SET reads the pre-update row.
		if _, uerr := tx.ExecContext(ctx, `UPDATE memories SET
			tier=?, content=?, summary=?,
			metadata=CASE WHEN validation_state = 'invalid' THEN json_set(?,
				'$.invalidated_reason', json_extract(metadata, '$.invalidated_reason'),
				'$.invalidated_prev_confidence', json_extract(metadata, '$.invalidated_prev_confidence'))
				ELSE ? END,
			tags=?, importance=?,
			updated_at=?, last_accessed_at=?, access_count=?, expires_at=?, superseded_by=?,
			valid_from=?,
			valid_to=CASE WHEN validation_state = 'invalid' THEN valid_to ELSE ? END,
			confidence=CASE WHEN validation_state = 'invalid' THEN confidence ELSE ? END,
			assessed_importance=?, fingerprint=?,
			level=?, linked_memory_ids=?, authorship=?, citations=?,
			embed_state=?, embed_attempts=CASE WHEN ?='' THEN 0 ELSE embed_attempts END,
			embed_next_run_at=?
			WHERE rowid=?`,
			string(m.Tier), m.Content, m.Summary, string(metaJSON), string(metaJSON), string(tagsJSON),
			m.Importance, ms(m.UpdatedAt), ms(m.LastAccessedAt), m.AccessCount,
			msPtr(m.ExpiresAt), strPtr(m.SupersededBy), msPtr(m.ValidFrom), msPtr(m.ValidTo), f64Ptr(m.Confidence),
			f64Ptr(m.AssessedImportance), fp, string(m.Level), string(linkedJSON),
			string(m.Authorship), citationsJSON,
			m.EmbedState, m.EmbedState, repairDueAt(m.EmbedState), rowID); uerr != nil {
			return fmt.Errorf("sqlitevec: update memory: %w", uerr)
		}
	}

	// Rewrite the vector and FTS rows keyed by the stable rowid. The DELETE
	// always runs (even when the new embedding is empty) so a re-upsert that
	// drops the vector removes the stale vec_memories row instead of leaving
	// it orphaned and reachable by an unrelated future VectorSearch.
	if _, err := tx.ExecContext(ctx, `DELETE FROM vec_memories WHERE rowid=?`, rowID); err != nil {
		return fmt.Errorf("sqlitevec: clear vector: %w", err)
	}
	if len(m.Embedding) != 0 {
		if err := s.insertVec(ctx, tx, rowID, m.Namespace, vec); err != nil {
			return fmt.Errorf("sqlitevec: insert vector: %w", err)
		}
	}
	if s.vecMetadata {
		if err := drainVecMeta(ctx, tx); err != nil {
			return err
		}
	}
	// Chunks are rewritten in the same transaction as the row, so content and
	// its chunk vectors can never be observed out of step. Memory.Chunks'
	// contract: non-nil replaces, nil preserves while the fingerprint is
	// unchanged and clears when it is not. An insert always writes — a freed
	// rowid may carry orphans left by an older binary, and writeChunks'
	// unconditional DELETE is what keeps them from attaching to the new row.
	if op == "insert" || m.Chunks != nil || existingFP != fp {
		if err := s.writeChunks(ctx, tx, rowID, m.Namespace, m.Chunks); err != nil {
			return err
		}
	}
	if err := s.writeFTSTx(ctx, tx, rowID, m); err != nil {
		return err
	}
	if err := enqueueSpecsTx(ctx, tx, m); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	m.Jobs = nil
	s.metrics.Upsert(op, string(m.Tier), store.MemoryTypeLabel(m))
	return nil
}

// writeFTSTx replaces a memory's keyword-index row inside Upsert's transaction.
func (s *Store) writeFTSTx(ctx context.Context, tx *sql.Tx, rowID int64, m *memory.Memory) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM fts_memories WHERE rowid=?`, rowID); err != nil {
		return fmt.Errorf("sqlitevec: clear fts: %w", err)
	}
	ftsInsert, ftsArgs := `INSERT INTO fts_memories(rowid, content, summary, tags) VALUES (?,?,?,?)`,
		[]any{rowID, m.Content, m.Summary, strings.Join(m.Tags, " ")}
	if s.ftsNamespace {
		ftsInsert = `INSERT INTO fts_memories(rowid, content, summary, tags, namespace) VALUES (?,?,?,?,?)`
		ftsArgs = append(ftsArgs, ftsNamespaceToken(m.Namespace))
	}
	if _, err := tx.ExecContext(ctx, ftsInsert, ftsArgs...); err != nil {
		return fmt.Errorf("sqlitevec: insert fts: %w", err)
	}
	return nil
}

// Reinforce bumps access_count/last_accessed_at and optionally slides the TTL.
func (s *Store) Reinforce(ctx context.Context, namespace string, ids []string, accessedAt time.Time, newExpiry *time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	set := "access_count = access_count + 1, last_accessed_at = ?"
	args := []any{ms(accessedAt)}
	if newExpiry != nil {
		// Only slide rows that already expire (short-term); never add a TTL to durable rows.
		set += ", expires_at = CASE WHEN expires_at IS NOT NULL THEN ? ELSE expires_at END"
		args = append(args, ms(*newExpiry))
	}
	args = append(args, namespace)
	placeholders := make([]string, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	q := fmt.Sprintf("UPDATE memories SET %s WHERE namespace = ? AND id IN (%s)",
		set, strings.Join(placeholders, ","))
	if newExpiry == nil {
		_, err := s.db.ExecContext(ctx, q, args...)
		return err
	}
	// The expiry slide is a column a migrated vector index filters on.
	_, err := s.execVecMeta(ctx, q, args...)
	return err
}

// Get returns a memory by ID.
func (s *Store) Get(ctx context.Context, namespace, id string) (*memory.Memory, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+memoryColumns+` FROM memories WHERE id=? AND namespace=?`, id, namespace)
	m, err := scanMemory(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	return m, err
}

// IDsByPrefix returns the IDs in the namespace beginning with prefix,
// ascending, bounded at limit rows. The LIKE with escaped metacharacters is
// the indexed prefix scan; the substr equality guard restores byte-literal
// matching (sqlite LIKE is ASCII case-insensitive, and the store contract is
// literal) and runs before LIMIT so a case-mismatched row never consumes a
// slot.
func (s *Store) IDsByPrefix(ctx context.Context, namespace, prefix string, limit int) ([]string, error) {
	if prefix == "" || limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id FROM memories
		 WHERE namespace = ? AND id LIKE ? ESCAPE '\' AND substr(id, 1, ?) = ?
		 ORDER BY id LIMIT ?`,
		namespace, escapeLike(prefix)+"%", utf8.RuneCountInString(prefix), prefix, limit)
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: ids by prefix %q: %w", prefix, err)
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// GetEmbedding returns the stored vector for a memory, or nil when the row is
// vectorless. The lookup is a LEFT JOIN for the same reason Reassign's is: a
// vectorless memory has no vec_memories row at all, and an inner join would
// report it as ErrNotFound — indistinguishable from a memory that doesn't
// exist, which the caller must tell apart (one falls back to embedding, the
// other is an error).
func (s *Store) GetEmbedding(ctx context.Context, namespace, id string) ([]float32, error) {
	var emb []byte
	err := s.db.QueryRowContext(ctx,
		`SELECT v.embedding FROM memories m LEFT JOIN vec_memories v ON v.rowid = m.rowid
		 WHERE m.id = ? AND m.namespace = ?`, id, namespace).Scan(&emb)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: get embedding %q: %w", id, err)
	}
	if emb == nil {
		return nil, nil
	}
	return deserializeFloat32(emb)
}

// GetEmbeddings returns the stored vectors of the given memories keyed by ID,
// omitting absent and vectorless ones (the inner join drops both).
func (s *Store) GetEmbeddings(ctx context.Context, namespace string, ids []string) (map[string][]float32, error) {
	out := make(map[string][]float32, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(ids)+1)
	args = append(args, namespace)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT m.id, v.embedding FROM memories m JOIN vec_memories v ON v.rowid = m.rowid
		 WHERE m.namespace = ? AND m.id IN (?`+strings.Repeat(",?", len(ids)-1)+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: get embeddings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var emb []byte
		if err := rows.Scan(&id, &emb); err != nil {
			return nil, fmt.Errorf("sqlitevec: get embeddings: scan: %w", err)
		}
		vec, err := deserializeFloat32(emb)
		if err != nil {
			return nil, err
		}
		out[id] = vec
	}
	return out, rows.Err()
}

// PredecessorIDs returns the IDs of memories in the namespace superseded by id.
func (s *Store) PredecessorIDs(ctx context.Context, namespace, id string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id FROM memories WHERE namespace=? AND superseded_by=?`, namespace, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err != nil {
			return nil, err
		}
		ids = append(ids, x)
	}
	return ids, rows.Err()
}

// GetByFingerprint returns the most recent live memory in namespace+tier whose
// content fingerprint matches. Superseded, expired, and validity-closed
// (contradicted) rows are excluded so a dead duplicate never absorbs a fresh
// write — re-asserting a contradicted fact must store a live row, not
// corroborate the invalidated one.
func (s *Store) GetByFingerprint(
	ctx context.Context, namespace string, tier memory.Tier, fingerprint string, now time.Time,
) (*memory.Memory, error) {
	if fingerprint == "" {
		return nil, store.ErrNotFound
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	row := s.db.QueryRowContext(ctx,
		`SELECT `+memoryColumns+` FROM memories
		 WHERE namespace=? AND tier=? AND fingerprint=? AND superseded_by IS NULL
		   AND (expires_at IS NULL OR expires_at > ?)
		   AND (valid_to IS NULL OR valid_to > ?)
		 ORDER BY created_at DESC LIMIT 1`,
		namespace, string(tier), fingerprint, ms(now), ms(now))
	m, err := scanMemory(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	return m, err
}

// Delete removes a memory and its index entries.
func (s *Store) Delete(ctx context.Context, namespace, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var rowID int64
	err = tx.QueryRowContext(ctx, `SELECT rowid FROM memories WHERE id=? AND namespace=?`, id, namespace).Scan(&rowID)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	} else if err != nil {
		return err
	}
	if err := deleteChunksFor(ctx, tx, []int64{rowID}); err != nil {
		return err
	}
	if err := scrubEventContentTx(ctx, tx, id); err != nil {
		return err
	}
	for _, q := range []string{
		`DELETE FROM memories WHERE rowid=?`,
		`DELETE FROM vec_memories WHERE rowid=?`,
		`DELETE FROM fts_memories WHERE rowid=?`,
	} {
		if _, err := tx.ExecContext(ctx, q, rowID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.metrics.Delete()
	return nil
}

// DeleteIfExpiredBefore removes a memory only if its expiry is still at or
// before cutoff. Returns ErrNotFound when the memory is absent or its TTL was
// slid past cutoff by Reinforce since the last ListExpired call.
func (s *Store) DeleteIfExpiredBefore(ctx context.Context, namespace, id string, cutoff time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var rowID int64
	var tier string
	err = tx.QueryRowContext(ctx,
		`SELECT rowid, tier FROM memories WHERE id=? AND namespace=? AND expires_at IS NOT NULL AND expires_at <= ?`,
		id, namespace, ms(cutoff)).Scan(&rowID, &tier)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	} else if err != nil {
		return err
	}
	// Chunks first, as everywhere a memory is removed: their mapping rows are
	// the only way to reach the vec0 rows, so deleting the memory first would
	// orphan them for SQLite to hand to whoever reuses the rowid.
	if err := deleteChunksFor(ctx, tx, []int64{rowID}); err != nil {
		return err
	}
	if err := scrubEventContentTx(ctx, tx, id); err != nil {
		return err
	}
	for _, q := range []string{
		`DELETE FROM memories WHERE rowid=?`,
		`DELETE FROM vec_memories WHERE rowid=?`,
		`DELETE FROM fts_memories WHERE rowid=?`,
	} {
		if _, err := tx.ExecContext(ctx, q, rowID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.metrics.SweepExpired(tier)
	return nil
}

// SetSuperseded records that a memory was replaced by supersededBy.
func (s *Store) SetSuperseded(ctx context.Context, namespace, id, supersededBy string) error {
	// Stamp valid_to at the moment of supersession (unless already set), so a
	// time-filtered recall can still surface the fact for the window it held.
	res, err := s.execVecMeta(ctx,
		`UPDATE memories SET superseded_by=?, valid_to=COALESCE(valid_to, ?) WHERE id=? AND namespace=?`,
		supersededBy, ms(time.Now().UTC()), id, namespace)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	s.metrics.SoftDelete()
	return nil
}

// Restore clears superseded_by/valid_to so a tombstoned memory is live again;
// an invalid row keeps its valid_to (see store.Store.Restore).
func (s *Store) Restore(ctx context.Context, namespace, id string) error {
	res, err := s.execVecMeta(ctx,
		`UPDATE memories SET superseded_by=NULL,
			valid_to=CASE WHEN validation_state = 'invalid' THEN valid_to ELSE NULL END
		 WHERE id=? AND namespace=?`,
		id, namespace)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// VectorSearch returns the k nearest live memories to vec in the namespace.
func (s *Store) VectorSearch(ctx context.Context, namespace string, vec []float32, f store.Filter, k int) ([]store.Scored, error) {
	if len(vec) != s.dims {
		return nil, fmt.Errorf("sqlitevec: query vector has %d dims, store expects %d", len(vec), s.dims)
	}
	blob, err := sqlitevec.SerializeFloat32(vec)
	if err != nil {
		return nil, err
	}
	where, args := filterClause(f)
	// On a migrated index the scan itself skips other tiers and dead rows; the
	// join's filter stays the authority either way.
	var metaWhere string
	var metaArgs []any
	if s.vecMetadata {
		metaWhere, metaArgs = vecMetaClause(f)
	}
	q := fmt.Sprintf(`
		SELECT %s, v.distance
		FROM vec_memories v
		JOIN memories m ON m.rowid = v.rowid
		WHERE v.namespace = ? AND v.embedding MATCH ? AND k = ?%s%s
		ORDER BY v.distance
		LIMIT ?`, prefixed(memoryColumns, "m"), metaWhere, where)

	// The KNN window is filtered after the fact, so tombstoned or filtered-out
	// neighbours can use it up and leave fewer than k live rows. When that
	// happens and the window came back full, there may be live rows just past
	// it: retry once at the largest window sqlite-vec allows. A window that was
	// not full already saw the whole partition, so there is nothing more to
	// find. Each query is a full scan of the partition, so this is at most
	// three scans rather than one per doubling.
	search := func(window int) ([]store.Scored, error) {
		callArgs := append([]any{namespace, blob, window}, metaArgs...)
		callArgs = append(callArgs, args...)
		callArgs = append(callArgs, k)
		return s.queryScored(ctx, q, callArgs, distanceToScore)
	}
	window := min(k*overFetch, maxVecK)
	if s.vecMetadata && vecMetaCovers(f) {
		window = min(k, maxVecK)
	}
	out, err := search(window)
	if err != nil || len(out) >= k || window >= maxVecK {
		return out, err
	}
	var seen int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM vec_memories v WHERE v.namespace = ? AND v.embedding MATCH ? AND k = ?`+metaWhere,
		append([]any{namespace, blob, window}, metaArgs...)...).Scan(&seen); err != nil {
		return nil, err
	}
	if seen < window {
		return out, nil
	}
	return search(maxVecK)
}

// KeywordSearch returns the k best BM25 full-text matches in the namespace.
func (s *Store) KeywordSearch(ctx context.Context, namespace, query string, f store.Filter, k int) ([]store.Scored, error) {
	match := ftsQuery(query, s.dropStopwords)
	if match == "" {
		return nil, nil
	}
	where, args := filterClause(f)
	// On a migrated index the match itself names the namespace, so FTS5 visits
	// only its rows; the weight of 0 keeps that token out of the score. The
	// join's namespace test stays as the authority either way.
	rank := `bm25(fts_memories)`
	if s.ftsNamespace {
		match = ftsNamespaceMatch(namespace, match)
		rank = `bm25(fts_memories, 1.0, 1.0, 1.0, 0.0)`
	}
	q := fmt.Sprintf(`
		SELECT %s, %s AS rank
		FROM fts_memories
		JOIN memories m ON m.rowid = fts_memories.rowid
		WHERE fts_memories MATCH ? AND m.namespace = ?%s
		ORDER BY rank
		LIMIT ?`, prefixed(memoryColumns, "m"), rank, where)

	callArgs := append([]any{match, namespace}, args...)
	callArgs = append(callArgs, k)
	// bm25 is lower-is-better, so negate it for a higher-is-better score.
	return s.queryScored(ctx, q, callArgs, func(rank float64) float64 { return -rank })
}

// ListExpired returns up to limit memories whose TTL has passed.
func (s *Store) ListExpired(ctx context.Context, now time.Time, limit int) ([]*memory.Memory, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+memoryColumns+` FROM memories WHERE expires_at IS NOT NULL AND expires_at <= ? LIMIT ?`,
		ms(now), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []*memory.Memory
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// List returns memories in a namespace matching f (without embeddings),
// ordered by f.Sort (newest-created first by default).
func (s *Store) List(ctx context.Context, namespace string, f store.Filter, limit int) ([]*memory.Memory, error) {
	where, args := filterClause(f)
	q := `SELECT ` + memoryColumns + ` FROM memories m WHERE m.namespace = ?` + where + orderClause(f.Sort)
	callArgs := append([]any{namespace}, args...)
	if limit > 0 {
		q += " LIMIT ?"
		callArgs = append(callArgs, limit)
	}
	rows, err := s.db.QueryContext(ctx, q, callArgs...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []*memory.Memory
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// queryMemories runs a SELECT of memoryColumns and scans every row.
func (s *Store) queryMemories(ctx context.Context, q string, args ...any) ([]*memory.Memory, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []*memory.Memory
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ListPage returns up to limit memories matching f with an ID after afterID,
// ordered by ID.
func (s *Store) ListPage(ctx context.Context, namespace string, f store.Filter, afterID string, limit int) ([]*memory.Memory, error) {
	if limit <= 0 {
		return nil, nil
	}
	where, args := filterClause(f)
	callArgs := append([]any{namespace, afterID}, args...)
	return s.queryMemories(ctx, listPageSQL(where), append(callArgs, limit)...)
}

// listPageSQL is ListPage's statement for a filter clause. It is a range read
// of idx_memories_namespace_id, which TestListPageReadsInIndexOrder pins.
func listPageSQL(where string) string {
	return `SELECT ` + memoryColumns + ` FROM memories m WHERE m.namespace = ? AND m.id > ?` + where +
		` ORDER BY m.id LIMIT ?`
}

// Count returns how many memories in the namespace match f.
func (s *Store) Count(ctx context.Context, namespace string, f store.Filter) (int, error) {
	where, args := filterClause(f)
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM memories m WHERE m.namespace = ?`+where,
		append([]any{namespace}, args...)...).Scan(&n)
	return n, err
}

// ListDemotable returns the demotion sweep's candidates; see store.Store.
func (s *Store) ListDemotable(ctx context.Context, updatedBy, now time.Time, afterID string, limit int) ([]*memory.Memory, error) {
	if limit <= 0 {
		return nil, nil
	}
	where, args := filterClause(store.Filter{
		Tiers: []memory.Tier{memory.TierSemantic, memory.TierProcedural}, Now: now,
	})
	q := `SELECT ` + memoryColumns + ` FROM memories m
		WHERE m.id > ? AND m.access_count = 0 AND m.importance < ?
		  AND m.confidence IS NOT NULL AND m.updated_at <= ?` + where + ` ORDER BY m.id LIMIT ?`
	callArgs := append([]any{afterID, store.DemoteImportanceCeiling, ms(updatedBy)}, args...)
	return s.queryMemories(ctx, q, append(callArgs, limit)...)
}

// ListTombstoned returns superseded memories tombstoned at or before
// tombstonedBy; see store.Store.
func (s *Store) ListTombstoned(ctx context.Context, tombstonedBy time.Time, afterID string, limit int) ([]*memory.Memory, error) {
	if limit <= 0 {
		return nil, nil
	}
	return s.queryMemories(ctx, `SELECT `+memoryColumns+` FROM memories
		WHERE id > ? AND superseded_by IS NOT NULL AND COALESCE(valid_to, updated_at) <= ?
		ORDER BY id LIMIT ?`, afterID, ms(tombstonedBy), limit)
}

// ListNamespaces returns the distinct namespaces holding memories.
func (s *Store) ListNamespaces(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT namespace FROM memories ORDER BY namespace`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []string
	for rows.Next() {
		var ns string
		if err := rows.Scan(&ns); err != nil {
			return nil, err
		}
		out = append(out, ns)
	}
	return out, rows.Err()
}

// NamespaceActivity implements store.ActivityStore: one aggregate query for
// per-namespace live count and most recent created_at. Liveness reuses
// filterClause with an empty Filter so it stays byte-identical to what a
// default List applies (not expired at now, not superseded, validity window
// not closed).
func (s *Store) NamespaceActivity(ctx context.Context, now time.Time) ([]store.NamespaceActivity, error) {
	where, args := filterClause(store.Filter{Now: now})
	q := `SELECT m.namespace, COUNT(*), MAX(m.created_at) FROM memories m WHERE 1=1` +
		where + ` GROUP BY m.namespace ORDER BY m.namespace`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []store.NamespaceActivity
	for rows.Next() {
		var a store.NamespaceActivity
		var total, last int64
		if err := rows.Scan(&a.NS, &total, &last); err != nil {
			return nil, err
		}
		a.Total = int(total)
		a.LastWrite = fromMs(last)
		out = append(out, a)
	}
	return out, rows.Err()
}

// DeleteNamespace removes every memory in a namespace, including vector and
// FTS index entries, plus any namespace_links row that references the
// namespace on either side (gap G5: a deleted namespace must not leave a
// dangling link). Returns the number of memories deleted.
func (s *Store) DeleteNamespace(ctx context.Context, namespace string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	// Cascade the link table first: this must happen even when the namespace
	// holds no memories (a namespace can exist purely as a link endpoint).
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM namespace_links WHERE src_ns=? OR dst_ns=?`, namespace, namespace); err != nil {
		return 0, fmt.Errorf("sqlitevec: delete namespace: cascade links: %w", err)
	}

	rowIDs, err := collectRowIDs(tx, ctx, namespace)
	if err != nil {
		return 0, err
	}
	// Batch jobs carry no memory to cascade from, so they go explicitly, and
	// unconditionally: a namespace can hold jobs and no memories.
	if _, err := tx.ExecContext(ctx, `DELETE FROM memory_jobs WHERE namespace=?`, namespace); err != nil {
		return 0, fmt.Errorf("sqlitevec: delete namespace: jobs: %w", err)
	}
	if len(rowIDs) > 0 {
		for _, q := range []string{
			scrubEventContentSQL + ` IN (SELECT id FROM memories WHERE namespace=?)`,
			// Chunks first: their mapping rows are the only way to reach their
			// vec0 rows, so dropping the memories first would orphan them.
			`DELETE FROM vec_chunks WHERE rowid IN (SELECT rowid FROM memory_chunks
				WHERE memory_rowid IN (SELECT rowid FROM memories WHERE namespace=?))`,
			`DELETE FROM memory_chunks WHERE memory_rowid IN (SELECT rowid FROM memories WHERE namespace=?)`,
			`DELETE FROM vec_memories WHERE rowid IN (SELECT rowid FROM memories WHERE namespace=?)`,
			`DELETE FROM fts_memories WHERE rowid IN (SELECT rowid FROM memories WHERE namespace=?)`,
			`DELETE FROM memories WHERE namespace=?`,
		} {
			if _, err := tx.ExecContext(ctx, q, namespace); err != nil {
				return 0, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	for range rowIDs {
		s.metrics.Delete()
	}
	return int64(len(rowIDs)), nil
}

// Reassign moves memories from fromNS to toNS, updating the namespace column
// and rewriting the vec0 partition row (and the FTS row's namespace token on a
// migrated index, see ftsns.go). IDs absent from fromNS are skipped; IDs are globally unique so a move never
// collides in toNS. The lookup is a LEFT JOIN (not an inner join) because a
// vectorless memory (see Upsert) has no vec_memories row at all — an inner
// join would silently skip it as "not found" instead of moving it.
func (s *Store) Reassign(ctx context.Context, fromNS string, ids []string, toNS string) (int64, error) {
	if len(ids) == 0 || fromNS == toNS {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var moved int64
	for _, id := range ids {
		var rowID int64
		var emb []byte
		err := tx.QueryRowContext(ctx,
			`SELECT m.rowid, v.embedding FROM memories m LEFT JOIN vec_memories v ON v.rowid = m.rowid
			 WHERE m.id = ? AND m.namespace = ?`, id, fromNS).Scan(&rowID, &emb)
		if errors.Is(err, sql.ErrNoRows) {
			continue // not in the source namespace; skip
		}
		if err != nil {
			return 0, fmt.Errorf("sqlitevec: reassign lookup %q: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE memories SET namespace=? WHERE rowid=?`, toNS, rowID); err != nil {
			return 0, fmt.Errorf("sqlitevec: reassign memory: %w", err)
		}
		if s.ftsNamespace {
			if _, err := tx.ExecContext(ctx, `UPDATE fts_memories SET namespace=? WHERE rowid=?`,
				ftsNamespaceToken(toNS), rowID); err != nil {
				return 0, fmt.Errorf("sqlitevec: reassign keyword index: %w", err)
			}
		}
		// vec_memories.namespace is a partition key; rewrite the row under it.
		if _, err := tx.ExecContext(ctx, `DELETE FROM vec_memories WHERE rowid=?`, rowID); err != nil {
			return 0, fmt.Errorf("sqlitevec: reassign clear vector: %w", err)
		}
		if emb != nil {
			if err := s.insertVec(ctx, tx, rowID, toNS, emb); err != nil {
				return 0, fmt.Errorf("sqlitevec: reassign insert vector: %w", err)
			}
		}
		// vec_chunks.namespace is a partition key too, so the same rewrite is
		// needed per chunk. Skipping it would leave the chunks partitioned under
		// the old namespace: still reachable by a recall there, and invisible to
		// one in the namespace the memory now lives in.
		if err := reassignChunks(ctx, tx, rowID, toNS); err != nil {
			return 0, err
		}
		// Jobs tied to the memory follow it; the foreign key covers deletes only.
		if _, err := tx.ExecContext(ctx, `UPDATE memory_jobs SET namespace=? WHERE memory_id=?`, toNS, id); err != nil {
			return 0, fmt.Errorf("sqlitevec: reassign jobs: %w", err)
		}
		moved++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return moved, nil
}

// Retier changes a memory's tier and expiry in place. Tier and expiry live only
// in the memories row, so no vector/FTS reindex is required.
func (s *Store) Retier(ctx context.Context, namespace, id string, tier memory.Tier, expiresAt *time.Time) error {
	res, err := s.execVecMeta(ctx,
		`UPDATE memories SET tier=?, expires_at=? WHERE id=? AND namespace=?`,
		string(tier), msPtr(expiresAt), id, namespace)
	if err != nil {
		return fmt.Errorf("sqlitevec: retier: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// SetConfidence updates a memory's confidence and bumps updated_at to now.
// Confidence lives only in the memories row, so no vector/FTS reindex is needed.
// Validity-closed rows are skipped (ErrNotFound): corroboration must never
// regrow an invalidated fact, even when MarkContradicted lands between the
// caller's read and this write.
func (s *Store) SetConfidence(ctx context.Context, namespace, id string, confidence float64, now time.Time) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE memories SET confidence=?, updated_at=?
		 WHERE id=? AND namespace=? AND (valid_to IS NULL OR valid_to > ?)`,
		confidence, ms(now), id, namespace, ms(now))
	if err != nil {
		return fmt.Errorf("sqlitevec: set confidence: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// SetAssessedImportance stamps the LLM-assessed intrinsic importance in place.
// Deliberately does NOT bump updated_at: assessment is a system annotation, not
// a re-observation, and touching updated_at would reset confidence lazy-decay
// and demote eligibility. Validity-closed rows are skipped (ErrNotFound) for
// the same reason SetConfidence skips them: an invalidated fact must not be
// re-ranked back into recall.
func (s *Store) SetAssessedImportance(ctx context.Context, namespace, id string, v float64, now time.Time) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE memories SET assessed_importance=?
		 WHERE id=? AND namespace=? AND (valid_to IS NULL OR valid_to > ?)`,
		v, id, namespace, ms(now))
	if err != nil {
		return fmt.Errorf("sqlitevec: set assessed importance: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// MarkContradicted invalidates a durable fact a newer write contradicts. The
// SET expressions read the pre-update confidence column (SQLite evaluates the
// right-hand side against the old row), snapshotting it into metadata for
// audit and reversal before overwriting it.
func (s *Store) MarkContradicted(ctx context.Context, namespace, id, contradictedBy string, confidence float64, now time.Time) error {
	res, err := s.execVecMeta(ctx,
		`UPDATE memories SET
			metadata=json_set(json_set(metadata, '$.contradicted_by', ?), '$.contradicted_prev_confidence', confidence),
			confidence=?,
			valid_to=COALESCE(valid_to, ?),
			updated_at=?
		 WHERE id=? AND namespace=?`,
		contradictedBy, confidence, ms(now), ms(now), id, namespace)
	if err != nil {
		return fmt.Errorf("sqlitevec: mark contradicted: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// verdictClosedSQLite matches a row a verdict or a contradiction closed by
// ?1 (the verdict time): its validity window has ended and either an invalid
// verdict or a contradiction stamped it.
const verdictClosedSQLite = `(valid_to IS NOT NULL AND valid_to <= ?1 AND
	(validation_state = 'invalid' OR json_type(metadata, '$.contradicted_by') IS NOT NULL))`

// savedConfidenceSQLite is the confidence snapshotted before the row was
// closed, preferring an earlier verdict's snapshot over a contradiction's.
const savedConfidenceSQLite = `COALESCE(json_extract(metadata, '$.invalidated_prev_confidence'),
	json_extract(metadata, '$.contradicted_prev_confidence'))`

// ApplyVerdict records a validation verdict in one UPDATE. As in
// MarkContradicted, every SET expression reads the pre-update row, so the
// verdict-closed test and the saved confidence see the row as it was.
func (s *Store) ApplyVerdict(ctx context.Context, namespace, id string, v store.Verdict) error {
	var conf any
	if v.Confidence != nil {
		conf = *v.Confidence
	}
	var (
		q    string
		args []any
	)
	switch v.State {
	case memory.ValidationInvalid:
		// ?1 at, ?2 confidence, ?3 reason, ?4 id, ?5 namespace.
		q = `UPDATE memories SET
			valid_to = CASE WHEN valid_to IS NULL OR valid_to > ?1 THEN ?1 ELSE valid_to END,
			validation_state = 'invalid',
			metadata = json_set(metadata,
				'$.invalidated_reason', ?3,
				'$.invalidated_prev_confidence', COALESCE(` + savedConfidenceSQLite + `, confidence)),
			confidence = CASE WHEN ?2 IS NOT NULL AND confidence IS NOT NULL THEN ?2 ELSE confidence END,
			updated_at = CASE WHEN ?2 IS NOT NULL AND confidence IS NOT NULL THEN ?1 ELSE updated_at END
		 WHERE id = ?4 AND namespace = ?5`
		args = []any{ms(v.At), conf, v.Reason, id, namespace}
	case memory.ValidationConfirmed:
		// ?1 at, ?2 confidence, ?3 hash, ?4 id, ?5 namespace.
		q = `UPDATE memories SET
			validated_at = ?1,
			validated_hash = ?3,
			validation_state = 'confirmed',
			valid_to = CASE WHEN ` + verdictClosedSQLite + ` THEN NULL ELSE valid_to END,
			confidence = CASE
				WHEN confidence IS NULL THEN NULL
				WHEN ?2 IS NOT NULL THEN ?2
				WHEN ` + verdictClosedSQLite + ` THEN COALESCE(` + savedConfidenceSQLite + `, confidence)
				ELSE confidence END,
			metadata = CASE WHEN ` + verdictClosedSQLite + `
				THEN json_remove(metadata, '$.invalidated_reason', '$.invalidated_prev_confidence',
					'$.contradicted_by', '$.contradicted_prev_confidence')
				ELSE metadata END,
			updated_at = CASE
				WHEN ` + verdictClosedSQLite + ` THEN ?1
				WHEN ?2 IS NOT NULL AND confidence IS NOT NULL THEN ?1
				ELSE updated_at END
		 WHERE id = ?4 AND namespace = ?5`
		args = []any{ms(v.At), conf, v.Hash, id, namespace}
	default:
		return fmt.Errorf("sqlitevec: apply verdict: unknown state %q", v.State)
	}
	res, err := s.execVecMeta(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("sqlitevec: apply verdict: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func collectRowIDs(tx *sql.Tx, ctx context.Context, namespace string) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT rowid FROM memories WHERE namespace=?`, namespace)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Meta returns the value stored under key in the meta table, or "" if unset.
func (s *Store) Meta(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("sqlitevec: read meta %q: %w", key, err)
	}
	return v, nil
}

// SetMeta stores value under key in the meta table.
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO meta(key, value) VALUES(?, ?)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("sqlitevec: set meta %q: %w", key, err)
	}
	return nil
}

const metaEmbedModel = "embed_model"

// EmbedModel returns the recorded embedding model name, or "" if none was set.
func (s *Store) EmbedModel(ctx context.Context) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key=?`, metaEmbedModel).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("sqlitevec: read embed model: %w", err)
	}
	return v, nil
}

// SetEmbedModel records the embedding model the stored vectors were produced with.
func (s *Store) SetEmbedModel(ctx context.Context, model string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO meta(key, value) VALUES(?, ?)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value`, metaEmbedModel, model)
	if err != nil {
		return fmt.Errorf("sqlitevec: set embed model: %w", err)
	}
	return nil
}

var _ store.ClientSettingsStore = (*Store)(nil)

const metaClientSettingsDefaults = "client_settings_defaults"

// GlobalClientSettings returns the stored global default ClientSettings, or
// the zero value (every field nil) if none has been set yet.
func (s *Store) GlobalClientSettings(ctx context.Context) (store.ClientSettings, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key=?`, metaClientSettingsDefaults).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ClientSettings{}, nil
	}
	if err != nil {
		return store.ClientSettings{}, fmt.Errorf("sqlitevec: read global client settings: %w", err)
	}
	var cs store.ClientSettings
	// Tolerant decode: an unknown field from a newer writer is ignored
	// (json.Unmarshal's default behavior) — strict validation is the REST
	// boundary's job, not the store's.
	if err := json.Unmarshal([]byte(v), &cs); err != nil {
		return store.ClientSettings{}, fmt.Errorf("sqlitevec: unmarshal global client settings: %w", err)
	}
	return cs, nil
}

// SetGlobalClientSettings replaces the stored global default ClientSettings
// wholesale (not a merge): only fields set on s are persisted, since nil
// pointer fields with `omitempty` marshal to nothing.
func (s *Store) SetGlobalClientSettings(ctx context.Context, cs store.ClientSettings) error {
	b, err := json.Marshal(cs)
	if err != nil {
		return fmt.Errorf("sqlitevec: marshal global client settings: %w", err)
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO meta(key, value) VALUES(?, ?)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value`, metaClientSettingsDefaults, string(b))
	if err != nil {
		return fmt.Errorf("sqlitevec: set global client settings: %w", err)
	}
	return nil
}

var _ store.LinkStore = (*Store)(nil)

// PutLink inserts or replaces the link keyed by (l.Src, l.Dst).
//
// Unlike memory Put (created_at is immutable after insert, see the comment
// on its INSERT above), an upsert here overwrites created_at. This is
// intentional, not an oversight: links carry no recency semantics that a
// stable created_at would protect, and import restore relies on the
// overwrite being conditional on l.CreatedAt being non-zero (below) so it
// can replay a link's original creation time instead of stamping "now".
func (s *Store) PutLink(ctx context.Context, l store.NamespaceLink) error {
	tiersJSON, err := json.Marshal(tiersOrEmpty(l.Tiers))
	if err != nil {
		return fmt.Errorf("sqlitevec: marshal link tiers: %w", err)
	}
	created := l.CreatedAt
	if created.IsZero() {
		created = time.Now().UTC()
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO namespace_links (src_ns, dst_ns, tiers, note, created_at)
		VALUES (?,?,?,?,?)
		ON CONFLICT(src_ns,dst_ns) DO UPDATE SET
			tiers=excluded.tiers, note=excluded.note, created_at=excluded.created_at`,
		l.Src, l.Dst, string(tiersJSON), l.Note, created.Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("sqlitevec: put link: %w", err)
	}
	return nil
}

// DeleteLink removes the link from src to dst. The bool reports whether a
// link existed to delete.
func (s *Store) DeleteLink(ctx context.Context, src, dst string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM namespace_links WHERE src_ns=? AND dst_ns=?`, src, dst)
	if err != nil {
		return false, fmt.Errorf("sqlitevec: delete link: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// ListLinks returns the links whose Src is src, ordered by Dst.
func (s *Store) ListLinks(ctx context.Context, src string) ([]store.NamespaceLink, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT src_ns, dst_ns, tiers, note, created_at FROM namespace_links WHERE src_ns=? ORDER BY dst_ns`, src)
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: list links: %w", err)
	}
	return scanLinks(rows)
}

// ListAllLinks returns every link in the store, ordered by Src then Dst.
func (s *Store) ListAllLinks(ctx context.Context) ([]store.NamespaceLink, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT src_ns, dst_ns, tiers, note, created_at FROM namespace_links ORDER BY src_ns, dst_ns`)
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: list all links: %w", err)
	}
	return scanLinks(rows)
}

// RenameLinkEndpoints rewrites every link whose src_ns or dst_ns equals from
// to to instead. When a rewritten link collides with a pre-existing row at
// its new key, the pre-existing row is kept and the renamed link dropped
// (ON CONFLICT DO NOTHING): the target namespace's own explicit grant wins
// over an inherited one, so a rename can never silently widen or narrow tier
// access the target had already configured. The SELECT is ordered by
// (src_ns, dst_ns) so which renamed link survives a multi-way collision
// (e.g. the reciprocal pair link(from,to)+link(to,from) collapsing onto
// (to,to)) is deterministic: the first row in key order wins. A no-op when
// from == to.
func (s *Store) RenameLinkEndpoints(ctx context.Context, from, to string) error {
	if from == to {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx,
		`SELECT src_ns, dst_ns, tiers, note, created_at FROM namespace_links
		 WHERE src_ns=? OR dst_ns=? ORDER BY src_ns, dst_ns`, from, from)
	if err != nil {
		return fmt.Errorf("sqlitevec: rename link endpoints: select: %w", err)
	}
	type linkRow struct{ src, dst, tiers, note, created string }
	var toRename []linkRow
	for rows.Next() {
		var r linkRow
		if err := rows.Scan(&r.src, &r.dst, &r.tiers, &r.note, &r.created); err != nil {
			_ = rows.Close()
			return err
		}
		toRename = append(toRename, r)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	for _, r := range toRename {
		newSrc, newDst := r.src, r.dst
		if newSrc == from {
			newSrc = to
		}
		if newDst == from {
			newDst = to
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM namespace_links WHERE src_ns=? AND dst_ns=?`, r.src, r.dst); err != nil {
			return fmt.Errorf("sqlitevec: rename link endpoints: delete: %w", err)
		}
		// DO NOTHING, not DO UPDATE: a pre-existing link at the new key is the
		// target namespace's own configuration and must survive untouched.
		if _, err := tx.ExecContext(ctx, `INSERT INTO namespace_links (src_ns, dst_ns, tiers, note, created_at)
			VALUES (?,?,?,?,?)
			ON CONFLICT(src_ns,dst_ns) DO NOTHING`,
			newSrc, newDst, r.tiers, r.note, r.created); err != nil {
			return fmt.Errorf("sqlitevec: rename link endpoints: insert: %w", err)
		}
	}
	return tx.Commit()
}

var _ store.APIKeyStore = (*Store)(nil)

// PutAPIKey inserts or replaces the key keyed by k.Name.
//
// Unlike PutLink (which deliberately overwrites created_at on every upsert,
// since links carry no recency semantics — see its doc above), this upsert
// preserves the existing row's created_at when k.CreatedAt is the zero
// value: API keys are long-lived identity, and rotating a key's hash or
// home namespace must not reset "when was this key first created". A
// non-zero k.CreatedAt (e.g. import restore replaying an original
// timestamp) still overwrites it. The lookup-then-upsert runs in a
// transaction so a concurrent PutAPIKey for the same name cannot race
// between the read of the existing created_at and the write.
func (s *Store) PutAPIKey(ctx context.Context, k store.APIKey) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	created := k.CreatedAt
	if created.IsZero() {
		var existing string
		err := tx.QueryRowContext(ctx, `SELECT created_at FROM api_keys WHERE name=?`, k.Name).Scan(&existing)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			created = time.Now().UTC()
		case err != nil:
			return fmt.Errorf("sqlitevec: lookup api key: %w", err)
		default:
			created, err = time.Parse(time.RFC3339Nano, existing)
			if err != nil {
				return fmt.Errorf("sqlitevec: parse existing api key created_at: %w", err)
			}
		}
	}
	settingsJSON, err := json.Marshal(k.Settings)
	if err != nil {
		return fmt.Errorf("sqlitevec: marshal api key settings: %w", err)
	}
	namespacesJSON, err := store.EncodeKeyNamespaces(k.Namespaces)
	if err != nil {
		return fmt.Errorf("sqlitevec: marshal api key namespaces: %w", err)
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO api_keys (name, key_hash, home_ns, default_ns, created_at, disabled, settings, admin, read_only, namespaces)
		VALUES (?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(name) DO UPDATE SET
			key_hash=excluded.key_hash, home_ns=excluded.home_ns, default_ns=excluded.default_ns,
			created_at=excluded.created_at, disabled=excluded.disabled, settings=excluded.settings, admin=excluded.admin,
			read_only=excluded.read_only, namespaces=excluded.namespaces`,
		k.Name, store.StoredKeyHash(k), k.HomeNS, k.DefaultNS, created.Format(time.RFC3339Nano),
		boolToInt(k.Disabled), string(settingsJSON), boolToInt(k.Admin), boolToInt(k.ReadOnly), string(namespacesJSON))
	if err != nil {
		return fmt.Errorf("sqlitevec: put api key: %w", err)
	}
	return tx.Commit()
}

// DeleteAPIKey removes the key by name. The bool reports whether a key
// existed to delete.
func (s *Store) DeleteAPIKey(ctx context.Context, name string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM api_keys WHERE name=?`, name)
	if err != nil {
		return false, fmt.Errorf("sqlitevec: delete api key: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// ListAPIKeys returns every key ordered by name.
func (s *Store) ListAPIKeys(ctx context.Context) ([]store.APIKey, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT name, key_hash, home_ns, default_ns, created_at, disabled, settings, admin, read_only, namespaces
		FROM api_keys ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: list api keys: %w", err)
	}
	return scanAPIKeys(rows)
}

// GetAPIKeyByHash returns the key whose hash matches, or nil, nil when none
// does.
func (s *Store) GetAPIKeyByHash(ctx context.Context, hash string) (*store.APIKey, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT name, key_hash, home_ns, default_ns, created_at, disabled, settings, admin, read_only, namespaces
		FROM api_keys WHERE key_hash IN (?, ?)`, hash, store.RestrictedKeyHashPrefix+hash)
	k, err := scanAPIKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sqlitevec: get api key by hash: %w", err)
	}
	return &k, nil
}

// RenameAPIKeyNamespaces rewrites every key whose home_ns or default_ns
// equals from to to instead — both columns in one statement, so a namespace
// move (maintenance.Move, alongside RenameLinkEndpoints) leaves neither
// binding dangling. Unlike RenameLinkEndpoints there is no collision
// handling: neither column is part of a key's identity, so a plain UPDATE
// suffices. A no-op when from == to.
func (s *Store) RenameAPIKeyNamespaces(ctx context.Context, from, to string) error {
	if from == to {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE api_keys SET
			home_ns    = CASE WHEN home_ns    = ? THEN ? ELSE home_ns END,
			default_ns = CASE WHEN default_ns = ? THEN ? ELSE default_ns END
		WHERE home_ns = ? OR default_ns = ?`,
		from, to, from, to, from, from)
	if err != nil {
		return fmt.Errorf("sqlitevec: rename api key namespaces: %w", err)
	}
	return nil
}

// Ping verifies the database is reachable.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// Close closes the underlying database.
func (s *Store) Close() error { return s.db.Close() }

// queryScored runs a query whose final selected column is a numeric metric and
// returns scored memories, best-first. score converts the raw metric to a
// higher-is-better score.
// queryScoredChunk is queryScored for the chunk search, whose rows carry the
// matched chunk's text after the distance so the reranker can judge the passage
// that actually matched rather than the memory's prefix.
func (s *Store) queryScoredChunk(ctx context.Context, q string, args []any, score func(float64) float64) ([]store.Scored, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []store.Scored
	for rows.Next() {
		var (
			metric float64
			text   string
		)
		m, err := scanMemoryWith(rows, &metric, &text)
		if err != nil {
			return nil, err
		}
		out = append(out, store.Scored{Memory: m, Score: score(metric), MatchedChunk: text})
	}
	return out, rows.Err()
}

func (s *Store) queryScored(ctx context.Context, q string, args []any, score func(float64) float64) ([]store.Scored, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []store.Scored
	for rows.Next() {
		var metric float64
		m, err := scanMemoryWith(rows, &metric)
		if err != nil {
			return nil, err
		}
		out = append(out, store.Scored{Memory: m, Score: score(metric)})
	}
	return out, rows.Err()
}
