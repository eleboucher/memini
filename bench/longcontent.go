package bench

import (
	"fmt"
	"strings"
	"time"
)

// The long-content fixture is generated rather than stored, so no multi-kilobyte
// text is hand-written or reformatted. It holds synthetic memories whose answer
// sits past the classify limit, past one chunk, and past the embed cap. The
// answers are lexical, so it works on the offline embedder.
//
// The generator is fixed text: pinned numbers in the tests depend on every word.

var longContentWords = strings.Fields("harbor lantern meadow copper violet timber saddle orchard pebble ribbon canyon ember " +
	"willow anchor marble thistle falcon cedar granite linen cobalt juniper saffron tundra " +
	"bramble compass dapple estuary fennel gossamer hollow inkwell jasper kestrel lichen mallow " +
	"nettle osprey parsley quarry russet sorrel tallow umber vellum wicker yarrow zinnia")

// prefix: filler characters before the answer sentence. total: target length.
// The limits each band sits past: MEMINI_CLASSIFY_MAX_CHARS 400, MEMINI_CHUNK_SIZE 1200,
// MEMINI_EMBED_MAX_ITEM_CHARS 8000. Generated lengths overshoot the totals by a few characters
// (the filler ends on a whole word): control 299-306, past-classify 901-905,
// past-chunk 3999-4003, past-embed 9500-9502.
var longContentBands = []struct {
	name          string
	prefix, total int
}{
	{"control", 0, 300},
	{"past-classify", 500, 900},
	{"past-chunk", 2500, 4000},
	{"past-embed", 8500, 9500},
}

var longContentSubjects = []string{"zephyrgate", "moonlatch", "driftspool", "cinderwick"}

func longContentFiller(seed, n int) string {
	var b strings.Builder
	for j := 0; b.Len() < n; j++ {
		w := longContentWords[(seed*5+j%12)%len(longContentWords)]
		if j%12 == 11 {
			w += "."
		}
		b.WriteString(w)
		b.WriteByte(' ')
	}
	return b.String()
}

// LongContent returns the long-content fixture: 16 items and 16 questions in
// four categories, one per band, every subject, answer and query unique.
func LongContent() (*Dataset, *CodingAgentMeta) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ds := &Dataset{Name: "longcontent_v1"}
	i := 0
	for bi, band := range longContentBands {
		for si, subj := range longContentSubjects {
			name := fmt.Sprintf("%s%d", subj, bi+1)
			id := fmt.Sprintf("lc-%s-%d", band.name, si)
			answer := fmt.Sprintf("We decided the %s rollout token is value%d%d.", name, bi+1, si)
			content := longContentFiller(i, band.prefix) + answer + " "
			content += longContentFiller(i+1, band.total-len(content))
			ds.Items = append(ds.Items, Item{
				ID: id, Content: strings.TrimSpace(content), Group: suiteLongContent,
				Time: base.Add(time.Duration(i) * time.Hour), Session: "lc-" + band.name, Source: "synthetic",
			})
			ds.Questions = append(ds.Questions, Question{
				Query: "what is the " + name + " rollout token", Gold: []string{id}, Group: suiteLongContent,
				Category: band.name, Answer: answer, Now: base.Add(31 * 24 * time.Hour),
			})
			i++
		}
	}
	return ds, &CodingAgentMeta{Kind: map[string]string{}, SupersededBy: map[string]string{}}
}
