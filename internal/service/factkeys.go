package service

import "github.com/eleboucher/memini/internal/extract"

// WithFactKeys builds a memory's vector from its content followed by the facts
// the heuristic extractor finds in it (extract.IndexText), instead of from the
// content alone. Recall still returns the stored content. It applies wherever
// the service embeds a memory: writes, repairs of a degraded write,
// consolidation, merges and promotion. Rows written before keep their vectors
// until memini reembed. The vector is also what write-time dedup,
// corroboration and contradiction compare, so those shift with it.
// Experimental and unmeasured.
func WithFactKeys(on bool) Option { return func(s *Service) { s.factKeys = on } }

// indexText is the text embedded for a memory's document vector.
func (s *Service) indexText(content string) string {
	if !s.factKeys {
		return content
	}
	return extract.IndexText(content, s.extractStrict)
}
