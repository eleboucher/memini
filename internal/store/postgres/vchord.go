package postgres

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// The two VectorChord indexes. Both are searched on the same connections, so
// one probes setting has to fit both.
const (
	memoriesVecIndex = "idx_memories_vec"
	chunksVecIndex   = "idx_memory_chunks_vec"
)

// WithVchordLists sets build.internal.lists for the vector indexes this store
// creates. It never changes an index that already exists: VectorChord cannot
// repartition in place, and rebuilding is the operator's call. A partitioned
// index refuses every search that brings no probes, so WithVchordProbes must
// accompany it; the probes are also stored on the new index as its fallback,
// which keeps a process started without either option working.
func WithVchordLists(lists []int) Option {
	return func(s *Store) error {
		if err := positive("lists", lists); err != nil {
			return err
		}
		s.vchordLists = slices.Clone(lists)
		return nil
	}
}

// WithVchordProbes sets vchordrq.probes on every pooled connection: how many
// partitions a search visits at each level of the index's lists. It is applied
// only when both vector indexes have as many lists levels as there are probes,
// because VectorChord fails a search whose probes do not match the index.
func WithVchordProbes(probes []int) Option {
	return func(s *Store) error {
		if err := positive("probes", probes); err != nil {
			return err
		}
		s.vchordProbes = slices.Clone(probes)
		return nil
	}
}

func positive(name string, vals []int) error {
	for _, v := range vals {
		if v <= 0 {
			return fmt.Errorf("postgres: vchord %s must be positive, got %d", name, v)
		}
	}
	return nil
}

func joinInts(vals []int, sep string) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = strconv.Itoa(v)
	}
	return strings.Join(parts, sep)
}

// vectorIndexWith is the storage-parameter clause for a new vector index.
// Empty without lists, which leaves the definition exactly as it has always
// been.
func vectorIndexWith(lists, probes []int) string {
	if len(lists) == 0 {
		return ""
	}
	return fmt.Sprintf(" WITH (options = $$\n[build.internal]\nlists = [%s]\n$$, probes = '%s')",
		joinInts(lists, ", "), joinInts(probes, ","))
}

var listsOption = regexp.MustCompile(`lists\s*=\s*\[([^\]]*)\]`)

// indexLists reads build.internal.lists back from an index's storage
// parameters. No lists (the default build) is an empty slice.
func indexLists(ctx context.Context, conn *pgx.Conn, index string) ([]int, error) {
	var reloptions string
	err := conn.QueryRow(ctx,
		`SELECT coalesce(array_to_string(reloptions, E'\n'), '') FROM pg_class WHERE oid = to_regclass($1)`,
		index).Scan(&reloptions)
	if err != nil {
		return nil, fmt.Errorf("postgres: read options of %s: %w", index, err)
	}
	m := listsOption.FindStringSubmatch(reloptions)
	if m == nil {
		return nil, nil
	}
	var lists []int
	for field := range strings.SplitSeq(m[1], ",") {
		if field = strings.TrimSpace(field); field == "" {
			continue
		}
		n, err := strconv.Atoi(field)
		if err != nil {
			return nil, fmt.Errorf("postgres: lists of %s: %w", index, err)
		}
		lists = append(lists, n)
	}
	return lists, nil
}

// checkVectorIndexes compares the configured lists and probes with the
// indexes as they are, and reports whether the probes can be applied. It only
// reads and logs: an index that does not match is left alone.
func (s *Store) checkVectorIndexes(ctx context.Context, conn *pgx.Conn) (setProbes bool, err error) {
	if len(s.vchordLists) == 0 && len(s.vchordProbes) == 0 {
		return false, nil
	}
	setProbes = len(s.vchordProbes) > 0
	for _, index := range []string{memoriesVecIndex, chunksVecIndex} {
		actual, err := indexLists(ctx, conn, index)
		if err != nil {
			return false, err
		}
		if len(s.vchordLists) > 0 && !slices.Equal(actual, s.vchordLists) {
			slog.InfoContext(ctx, "postgres: the vector index was built with other lists than the configured ones "+
				"and is not rebuilt automatically; rebuild it to apply them",
				"index", index, "index_lists", actual, "configured_lists", s.vchordLists)
		}
		if setProbes && len(actual) != len(s.vchordProbes) {
			slog.WarnContext(ctx, "postgres: the configured vchord probes do not match the vector index and are not applied",
				"index", index, "index_lists", actual, "configured_probes", s.vchordProbes)
			setProbes = false
		}
	}
	return setProbes, nil
}
