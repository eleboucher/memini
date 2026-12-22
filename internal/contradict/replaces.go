package contradict

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/eleboucher/memini/internal/extract"
)

// changeRe matches wording that reports a change to an earlier state, beyond
// the retroCues.
var changeRe = regexp.MustCompile(`(?i)\b(?:` +
	`now (?:defaults?|uses?|is|are|runs?|sends?|has|have|requires?|lives?|takes?|goes)|` +
	`(?:was|were|is|are|been|being|got|we|now) (?:` + changeVerbs + `)|` +
	`(?:` + changeVerbs + `) (?:from|to|by|with|in favou?r of))\b`)

const changeVerbs = `changed|raised|lowered|increased|decreased|reduced|bumped|flipped|switched|replaced|` +
	`removed|dropped|renamed|reverted|restored|moved|migrated|upgraded|downgraded|deprecated|retired|` +
	`disabled|enabled|standardi[sz]ed`

// Fact is a memory's text prepared for Replaces. The zero value replaces
// nothing and is replaced by nothing.
type Fact struct {
	words    map[string]bool // content words; numbers and dates are not a subject
	reported bool            // the text words itself as a change
}

// NewFact prepares text. Text longer than a single fact gives the zero Fact: it
// covers too much for one change phrase to speak for it.
func NewFact(text string) Fact {
	if utf8.RuneCountInString(text) > extract.ClassifyMaxChars {
		return Fact{}
	}
	f := Fact{
		words: map[string]bool{},
		// A question reports nothing.
		reported: !strings.Contains(text, "?") && (retroCue(text) != "" || changeRe.MatchString(text)),
	}
	for tok := range analyze(text).tokens {
		if tok[0] >= 'a' {
			f.words[tok] = true
		}
	}
	return f
}

// Replaces reports whether f, the newer of the two, reads as the later state of
// what old says: it words itself as a change ("was raised from", "no longer",
// "now defaults to") and shares at least half of the shorter text's words. It
// is a hint for ordering two results, not grounds to retire old. The wording is
// English only.
func (f Fact) Replaces(old Fact) bool {
	if !f.reported {
		return false
	}
	shared := len(intersect(f.words, old.words))
	return shared >= 2 && 2*shared >= min(len(f.words), len(old.words))
}
