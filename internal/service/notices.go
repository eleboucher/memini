package service

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eleboucher/memini/internal/memory"
)

// Notice tells a writer that a character cap acted on its write. The write
// itself succeeded; the notice says what the cap did to it.
type Notice struct {
	Code    string
	Message string
}

// Notice codes.
const (
	// NoticeEmbedTruncated: the content is longer than the embedder's per-item
	// cap, so the text past the cap is not vector-searchable.
	NoticeEmbedTruncated = "embed_truncated"
	// NoticeUnclassifiedWorking: no tier was given and the content was over the
	// auto-classify limit, so it landed in the working tier.
	NoticeUnclassifiedWorking = "unclassified_working"
)

// noticeCaps carries the service's cap settings into writeNotices.
type noticeCaps struct {
	// embedMaxItemChars is the embedder's per-item rune cap; 0 means unknown.
	embedMaxItemChars int
	chunkEmbed        bool
	// classifyMaxChars is the auto-classify rune limit; 0 means classification
	// is off.
	classifyMaxChars int
}

// writeNotices reports which caps acted on a write, from the content and tier
// as the caller sent them (before redaction, sanitising and capture stripping).
func writeNotices(in RememberInput, tier memory.Tier, caps noticeCaps) []Notice {
	var out []Notice
	if n := utf8.RuneCountInString(in.Content); caps.embedMaxItemChars > 0 && !caps.chunkEmbed && n > caps.embedMaxItemChars {
		out = append(out, Notice{Code: NoticeEmbedTruncated, Message: fmt.Sprintf(
			"content is %d characters and only the first %d are embedded: text past that point is stored and returned "+
				"but cannot be found by vector search. Split the content into smaller memories, "+
				"or have the operator turn on MEMINI_CHUNK_EMBED or raise the embed cap.",
			n, caps.embedMaxItemChars)})
	}
	if in.Tier == "" && tier == memory.TierWorking && !isHandoff(in.Tags) && caps.classifyMaxChars > 0 {
		if n := utf8.RuneCountInString(strings.TrimSpace(in.Content)); n > caps.classifyMaxChars {
			out = append(out, Notice{Code: NoticeUnclassifiedWorking, Message: fmt.Sprintf(
				"no tier was given and the content is %d characters, over the %d-character auto-classify limit: "+
					"it was stored in the working tier, %s. Pass tier to keep it longer, or split it into facts under the limit.",
				n, caps.classifyMaxChars, workingExpiryPhrase(in.TTL))})
		}
	}
	return out
}

// workingExpiryPhrase mirrors resolveExpiry for the working tier, as a duration
// rather than a timestamp so it is also true of a memory a fingerprint hit
// returns.
func workingExpiryPhrase(ttl *time.Duration) string {
	d := memory.TierWorking.DefaultTTL()
	if ttl != nil {
		d = *ttl
	}
	if d <= 0 {
		return "with no expiry"
	}
	return "which expires " + d.String() + " after the write"
}

// reportNotices stores n in the caller's out-param, assigning even an empty
// slice so a reused out-param never carries a stale value. nil disables.
func reportNotices(out *[]Notice, n []Notice) {
	if out != nil {
		*out = n
	}
}

// clearNotices empties the out-param: nothing of this write was returned.
func clearNotices(out *[]Notice) {
	if out != nil {
		*out = nil
	}
}

// keepOwnNotices clears *out unless result is the memory this write created.
func keepOwnNotices(out *[]Notice, result *memory.Memory, writtenID string) {
	if result == nil || result.ID != writtenID {
		clearNotices(out)
	}
}
