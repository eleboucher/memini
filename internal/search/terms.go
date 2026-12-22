package search

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// stopwords is the English stop list Postgres' 'english' text search
// configuration drops, so both backends ignore the same words.
var stopwords = func() map[string]struct{} {
	words := strings.Fields(`i me my myself we our ours ourselves you your yours yourself yourselves
		he him his himself she her hers herself it its itself they them their theirs themselves
		what which who whom this that these those am is are was were be been being
		have has had having do does did doing a an the and but if or because as until while
		of at by for with about against between into through during before after above below
		to from up down in out on off over under again further then once here there when where why how
		all any both each few more most other some such no nor not only own same so than too very
		s t can will just don should now`)
	set := make(map[string]struct{}, len(words))
	for _, w := range words {
		set[w] = struct{}{}
	}
	return set
}()

// Terms splits s into the lowercased words both stores build their keyword
// queries from: runs of letters, digits and combining marks in any script. A
// single character is dropped as noise unless it is a Han character, which can
// be a word by itself.
func Terms(s string) []string {
	words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
	return slices.DeleteFunc(words, func(w string) bool {
		r, size := utf8.DecodeRuneInString(w)
		return size == len(w) && !unicode.Is(unicode.Han, r)
	})
}

// ContentTerms drops stopwords from terms. A list made only of stopwords is
// returned whole, so such a query still searches.
func ContentTerms(terms []string) []string {
	kept := make([]string, 0, len(terms))
	for _, t := range terms {
		if _, stop := stopwords[t]; !stop {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		return terms
	}
	return kept
}

// maxQueryTerms bounds the distinct terms of one keyword query. The cost of
// ranking grows with every term: over 5,000 memories, 4096 terms took seconds on
// SQLite and longer on Postgres. Tens of thousands crash the SQLite driver and
// exceed Postgres' stack depth and tsquery size limits.
const maxQueryTerms = 256

// QueryTerms drops repeated terms, keeping first occurrences in order, and
// returns at most maxQueryTerms of them.
func QueryTerms(terms []string) []string {
	seen := make(map[string]struct{}, min(len(terms), maxQueryTerms))
	var kept []string
	for _, t := range terms {
		if len(kept) == maxQueryTerms {
			break
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		kept = append(kept, t)
	}
	return kept
}

// Coverage is the share of queryTerms that occur in text, in [0,1]. Terms match
// when equal or when they differ only in a short suffix (see sameStem), which
// approximates the stemming both stores' full-text indexes apply. No query
// terms means nothing to cover: 0.
func Coverage(queryTerms []string, text string) float64 {
	if len(queryTerms) == 0 {
		return 0
	}
	textTerms := Terms(text)
	exact := make(map[string]struct{}, len(textTerms))
	for _, t := range textTerms {
		exact[t] = struct{}{}
	}
	found := 0
	for _, q := range queryTerms {
		if _, ok := exact[q]; ok {
			found++
			continue
		}
		for t := range exact {
			if sameStem(q, t) {
				found++
				break
			}
		}
	}
	return float64(found) / float64(len(queryTerms))
}

// sameStem reports whether two terms share a prefix of at least 4 letters and
// each has at most a short suffix beyond it ("permits"/"permit",
// "cleaned"/"cleaning"). It is a cheap stand-in for a stemmer: it errs towards
// matching, which only makes Coverage more generous.
func sameStem(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	n := 0
	for n < len(a) && a[n] == b[n] {
		n++
	}
	for n < len(a) && !utf8.RuneStart(a[n]) {
		n-- // the terms differ inside a character: it is not shared
	}
	letters := utf8.RuneCountInString
	return letters(a[:n]) >= 4 && letters(a[n:]) <= 2 && letters(b[n:]) <= 4
}
