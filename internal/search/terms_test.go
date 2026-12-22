package search

import (
	"fmt"
	"slices"
	"testing"
)

func TestContentTermsDropsStopwordsButNeverEverything(t *testing.T) {
	if got := ContentTerms(Terms("Which office handles the zebra-crossing permits in town?")); !slices.Equal(got,
		[]string{"office", "handles", "zebra", "crossing", "permits", "town"}) {
		t.Errorf("got %v", got)
	}
	if got := ContentTerms(Terms("what is it")); !slices.Equal(got, []string{"what", "is", "it"}) {
		t.Errorf("a query of only stopwords must keep its terms, got %v", got)
	}
}

func TestQueryTermsDropsRepeatsAndCaps(t *testing.T) {
	if got := QueryTerms([]string{"log", "deploy", "log", "log", "zebra", "deploy"}); !slices.Equal(got,
		[]string{"log", "deploy", "zebra"}) {
		t.Errorf("got %v", got)
	}

	distinct := make([]string, maxQueryTerms+1)
	for i := range distinct {
		distinct[i] = fmt.Sprintf("word%d", i)
	}
	if got := QueryTerms(distinct); !slices.Equal(got, distinct[:maxQueryTerms]) {
		t.Errorf("got %d terms, want the first %d", len(got), maxQueryTerms)
	}
}

func TestCoverageToleratesSuffixes(t *testing.T) {
	q := []string{"permits", "cleaning", "zebra", "permanent"}
	// permits~permit, cleaning~cleaned; zebra is absent; permanent must not
	// match permit.
	if got := Coverage(q, "the permit office is cleaned weekly"); got != 0.5 {
		t.Errorf("coverage %v, want 0.5", got)
	}
	if got := Coverage(nil, "anything"); got != 0 {
		t.Errorf("no query terms should cover nothing, got %v", got)
	}
}

func TestTermsKeepsEveryScript(t *testing.T) {
	for in, want := range map[string][]string{
		"foo-bar.baz a bb MixedCASE123": {"foo", "bar", "baz", "bb", "mixedcase123"},
		"cat's Café naïve":              {"cat", "café", "naïve"},
		"cafe\u0301":                    {"cafe\u0301"}, // a combining accent stays with its letter
		"Перезапуск сервера":            {"перезапуск", "сервера"},
		"東京タワーの設定、猫 à é":                {"東京タワーの設定", "猫"}, // one Han character is a word
		"  ,;| ":                        nil,
	} {
		if got := Terms(in); !slices.Equal(got, want) {
			t.Errorf("Terms(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSameStemCountsLettersNotBytes(t *testing.T) {
	// Two shared Cyrillic letters are four bytes, not four letters.
	if sameStem("дома", "доля") {
		t.Error("words sharing two letters matched")
	}
	if !sameStem("сервер", "сервера") {
		t.Error("an inflected form did not match")
	}
}
