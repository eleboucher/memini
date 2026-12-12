package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
)

func TestWriteNotices(t *testing.T) {
	caps := noticeCaps{embedMaxItemChars: 8000, chunkEmbed: false, classifyMaxChars: 400}
	long := func(n int) string { return strings.Repeat("a", n) }
	neg := -time.Second
	zero := time.Duration(0)
	hour := time.Hour
	for _, tc := range []struct {
		name  string
		in    RememberInput
		tier  memory.Tier
		caps  noticeCaps
		codes []string
		msg   string // substring of the last notice's message
	}{
		{"short untiered", RememberInput{Content: long(400)}, memory.TierWorking, caps, nil, ""},
		{"untiered one over the classify limit", RememberInput{Content: long(401)}, memory.TierWorking, caps,
			[]string{NoticeUnclassifiedWorking}, "401 characters, over the 400-character auto-classify limit: it was stored in the working tier, which expires 72h0m0s after the write"},
		{"surrounding whitespace does not count", RememberInput{Content: " " + long(400) + "\n"}, memory.TierWorking, caps, nil, ""},
		{"multibyte runes are counted as characters", RememberInput{Content: strings.Repeat("é", 401)}, memory.TierWorking, caps,
			[]string{NoticeUnclassifiedWorking}, "401 characters"},
		{"explicit tier", RememberInput{Content: long(401), Tier: memory.TierWorking}, memory.TierWorking, caps, nil, ""},
		{"handoff", RememberInput{Content: long(401), Tags: []string{maintenance.HandoffTag}}, memory.TierProcedural, caps, nil, ""},
		{"custom ttl is reported", RememberInput{Content: long(401), TTL: &hour}, memory.TierWorking, caps,
			[]string{NoticeUnclassifiedWorking}, "which expires 1h0m0s after the write"},
		{"negative ttl", RememberInput{Content: long(401), TTL: &neg}, memory.TierWorking, caps,
			[]string{NoticeUnclassifiedWorking}, "with no expiry"},
		{"zero ttl is also no expiry", RememberInput{Content: long(401), TTL: &zero}, memory.TierWorking, caps,
			[]string{NoticeUnclassifiedWorking}, "with no expiry"},
		{"classification off", RememberInput{Content: long(401)}, memory.TierWorking,
			noticeCaps{embedMaxItemChars: 8000}, nil, ""},
		{"at the embed cap", RememberInput{Content: long(8000), Tier: memory.TierSemantic}, memory.TierSemantic, caps, nil, ""},
		{"one over the embed cap", RememberInput{Content: long(8001), Tier: memory.TierSemantic}, memory.TierSemantic, caps,
			[]string{NoticeEmbedTruncated}, "content is 8001 characters and only the first 8000 are embedded"},
		{"over the embed cap with chunking on", RememberInput{Content: long(8001), Tier: memory.TierSemantic}, memory.TierSemantic,
			noticeCaps{embedMaxItemChars: 8000, chunkEmbed: true, classifyMaxChars: 400}, nil, ""},
		{"embed cap unknown", RememberInput{Content: long(8001), Tier: memory.TierSemantic}, memory.TierSemantic,
			noticeCaps{classifyMaxChars: 400}, nil, ""},
		{"both, embed first", RememberInput{Content: long(8001)}, memory.TierWorking, caps,
			[]string{NoticeEmbedTruncated, NoticeUnclassifiedWorking}, "auto-classify limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := writeNotices(tc.in, tc.tier, tc.caps)
			var codes []string
			for _, n := range got {
				codes = append(codes, n.Code)
			}
			if !slices.Equal(codes, tc.codes) {
				t.Fatalf("codes = %v, want %v", codes, tc.codes)
			}
			if tc.msg != "" && !strings.Contains(got[len(got)-1].Message, tc.msg) {
				t.Errorf("message %q does not contain %q", got[len(got)-1].Message, tc.msg)
			}
		})
	}
}

// The exact wording is asserted once so a change to it is a deliberate one.
func TestWriteNoticesFullText(t *testing.T) {
	caps := noticeCaps{embedMaxItemChars: 10, classifyMaxChars: 5}
	got := writeNotices(RememberInput{Content: strings.Repeat("a", 12)}, memory.TierWorking, caps)
	if len(got) != 2 {
		t.Fatalf("got %d notices, want 2", len(got))
	}
	want0 := fmt.Sprintf("content is %d characters and only the first %d are embedded: text past that point is stored and returned but cannot be found by vector search. Split the content into smaller memories, or have the operator turn on MEMINI_CHUNK_EMBED or raise the embed cap.", 12, 10)
	want1 := fmt.Sprintf("no tier was given and the content is %d characters, over the %d-character auto-classify limit: it was stored in the working tier, %s. Pass tier to keep it longer, or split it into facts under the limit.", 12, 5, "which expires 72h0m0s after the write")
	if got[0].Message != want0 {
		t.Errorf("embed message = %q", got[0].Message)
	}
	if got[1].Message != want1 {
		t.Errorf("classify message = %q", got[1].Message)
	}
}

func TestNoticeHelpersTolerateNil(t *testing.T) {
	reportNotices(nil, []Notice{{Code: "x"}})
	clearNotices(nil)
	keepOwnNotices(nil, nil, "id")
	out := []Notice{{Code: "x"}}
	keepOwnNotices(&out, &memory.Memory{ID: "id"}, "id")
	if len(out) != 1 {
		t.Fatal("own memory must keep its notices")
	}
	keepOwnNotices(&out, &memory.Memory{ID: "other"}, "id")
	if out != nil {
		t.Fatal("another memory must clear notices")
	}
}

func TestRememberCoalesceClearsNotices(t *testing.T) {
	svc, st := newDedupSvc(t, 0.5, WriteDedupCoalesce)
	svc.embedMaxItemChars = 10
	e := embedtest.New(dedupTestDims)
	existing := putDedupMem(t, st, e, "a", "the sky is actually more green than blue", memory.TierSemantic)

	var notices []Notice
	var reinforced bool
	// A strict word-subset of the stored text, so the gate keeps the existing row.
	got, err := svc.Remember(context.Background(), RememberInput{
		Namespace: "ns", Content: "the sky is green", Tier: memory.TierSemantic,
		Notices: &notices, Reinforced: &reinforced,
	})
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if got == nil || got.ID != existing.ID {
		t.Fatalf("returned %v, want existing %q", got, existing.ID)
	}
	if !reinforced {
		t.Fatal("Reinforced = false: the write did not take the dedup coalesce path")
	}
	if notices != nil {
		t.Fatalf("notices = %v, want nil for another memory", notices)
	}
}
