package service

import (
	"strings"

	"github.com/eleboucher/memini/internal/memory"
)

// chunkHeaderMaxRunes caps each of a chunk header's two lines, so the header
// stays a small fraction of a chunk (1200 runes by default) and cannot push a
// chunk past a small embedder's window.
const chunkHeaderMaxRunes = 160

// WithChunkHeaders prefixes each chunk's embedding text with a short header:
// the memory's summary (else its first non-empty line) and its tags, so a
// chunk from the middle of a long memory still carries what the memory is
// about. Only the vector changes; the stored chunk text is the bare segment.
// Existing chunks keep their vectors until they are rebuilt (memini reembed).
// Experimental and unmeasured.
func WithChunkHeaders(on bool) Option { return func(s *Service) { s.chunkHeaders = on } }

// chunkHeader returns m's chunk header, or "" when headers are off or m has
// nothing to put in one.
func (s *Service) chunkHeader(m *memory.Memory) string {
	if !s.chunkHeaders {
		return ""
	}
	title := strings.TrimSpace(m.Summary)
	if title == "" {
		for line := range strings.SplitSeq(m.Content, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				title = line
				break
			}
		}
	}
	title = truncRunes(title, chunkHeaderMaxRunes)
	if len(m.Tags) == 0 {
		return title
	}
	tags := truncRunes("tags: "+strings.Join(m.Tags, ", "), chunkHeaderMaxRunes)
	if title == "" {
		return tags
	}
	return title + "\n" + tags
}
