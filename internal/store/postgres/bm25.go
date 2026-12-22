package postgres

import (
	"fmt"

	"github.com/eleboucher/memini/internal/store"
)

const (
	// bm25K1 is BM25's term-frequency saturation, at its usual value. Length
	// normalization (b) is left out: it did not improve LoCoMo or the
	// coding-agent benchmark, and it needs a second pass for the average length.
	bm25K1 = 1.2
	// bm25CommonDF is the number of matches at which a term counts as common.
	// Common terms add to a score but do not pick which memories get scored,
	// which bounds the work: a word in most of a large namespace would otherwise
	// have every one of those rows ranked. Lower values lost recall in a
	// 5,900-memory namespace.
	bm25CommonDF = 1000
	// bm25MaxDocs bounds the namespace size that enters a term's weight, so
	// counting it stays cheap in a large namespace.
	bm25MaxDocs = 10 * bm25CommonDF
	// tsRankOnce is ts_rank of a single term that occurs once. Dividing by it
	// turns ts_rank into a term frequency: 1 for one occurrence, flattening out
	// at 1.64 for many.
	tsRankOnce = 0.0607927
)

// bm25Query builds the default keyword search: BM25 over the existing fts
// column, with document frequencies counted within the namespace and filter.
//
//   - t: the query's terms and how many live memories hold each, up to
//     bm25CommonDF.
//   - w: each matching term's weight, as a share of the whole query's. Terms
//     nothing matches count towards the whole, so scores mean the same in
//     every namespace: about 1 for a memory holding every term once.
//   - c: the memories holding a rare term, scored over all terms.
//   - The second half of the union runs only if c is short of k. It adds
//     memories holding common terms alone, ranked by ts_rank, which is cheap
//     enough to run over many rows, scaled onto the same scores.
func bm25Query(b *args, namespace, tsq string, f store.Filter, k int) string {
	query, ns, limit := b.add(tsq), b.add(namespace), b.add(k)
	live := "namespace = " + ns + filterClause(b, f)
	return fmt.Sprintf(`
		WITH t AS MATERIALIZED (
			SELECT ord, quote_literal(lexeme)::tsquery AS tq, (
				SELECT count(*) FROM (
					SELECT 1 FROM memories WHERE fts @@ quote_literal(lexeme)::tsquery AND %[1]s LIMIT %[2]d
				) hit) AS df
			FROM unnest(tsvector_to_array(to_tsvector('english', %[3]s))) WITH ORDINALITY AS u(lexeme, ord)
		), n AS (
			SELECT count(*) AS docs FROM (SELECT 1 FROM memories WHERE namespace = %[4]s LIMIT %[5]d) doc
		), idf AS (
			SELECT ord, tq, df, ln(1 + (docs - df + 0.5) / (df + 0.5))::float8 AS idf FROM t, n
		), w AS MATERIALIZED (
			SELECT ord, tq, df < %[2]d AS rare, idf / (SELECT sum(idf ORDER BY ord) FROM idf) AS weight
			FROM idf WHERE df > 0
		), common AS MATERIALIZED (
			SELECT string_agg(tq::text, ' | ')::tsquery AS tq, sum(weight ORDER BY ord) / %[6]g AS scale
			FROM w WHERE NOT rare
		), c AS MATERIALIZED (
			SELECT id, (
				SELECT sum(weight * tf * %[7]g / (tf + %[8]g) ORDER BY ord)
				FROM (SELECT ord, weight, ts_rank(fts, tq)::float8 / %[6]g AS tf FROM w OFFSET 0) term
			) AS score
			FROM memories
			WHERE %[1]s AND fts @@ (SELECT string_agg(tq::text, ' | ')::tsquery FROM w WHERE rare)
		), top AS (
			SELECT id, score FROM (
				SELECT id, score FROM c
				UNION ALL (
					SELECT id, ts_rank(fts, (SELECT tq FROM common))::float8 * (SELECT scale FROM common) AS score
					FROM memories
					WHERE (SELECT count(*) FROM c) < %[9]s
						AND %[1]s AND fts @@ (SELECT tq FROM common)
						AND NOT EXISTS (SELECT 1 FROM c WHERE c.id = memories.id)
					ORDER BY score DESC, id
					LIMIT %[9]s
				)
			) hit
			ORDER BY score DESC, id
			LIMIT %[9]s
		)
		SELECT %[10]s, top.score
		FROM top JOIN memories m ON m.id = top.id
		ORDER BY top.score DESC, m.id`,
		live, bm25CommonDF, query, ns, bm25MaxDocs, tsRankOnce, bm25K1+1, bm25K1, limit,
		prefixed(memoryColumns, "m"))
}
