package contradict

import (
	"strings"
	"testing"
)

func TestFactReplaces(t *testing.T) {
	const old = "The rerank timeout default was originally 3s."
	for _, tc := range []struct {
		name, newer, older string
		want               bool
	}{
		{"reported change", "The rerank timeout default was raised from 3s to 10s and connections were pooled.", old, true},
		{"now", "The rerank timeout now defaults to 10s so slow pools can drain.", old, true},
		{"retired", "We no longer use a rerank timeout default.", old, true},
		{"restatement", "By default the rerank timeout is 3s.", old, false},
		{"related but no change", "The rerank timeout exists because a slow pool blocked recall.", old, false},
		{"question", "Was the rerank timeout default raised from 3s to 10s?", old, false},
		{"change to something else", "Postgres backups were moved to object storage.", old, false},
		{"only a date in common", "[2026-06-12] Backups were moved to object storage.", "[2026-06-12] Ferns reproduce via spores.", false},
		{"longer than one fact", "The rerank timeout default was raised from 3s to 10s. " + strings.Repeat("Then we had lunch. ", 60), old, false},
	} {
		if got := NewFact(tc.newer).Replaces(NewFact(tc.older)); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
