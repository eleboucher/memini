package rest

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

func TestScoredMemoryCarriesRawScoreOnlyWhenPresent(t *testing.T) {
	m := &memory.Memory{ID: "a", Content: "x"}
	out := apiScored([]store.Scored{
		{Memory: m, Score: 0.9, RawScore: 0.61},
		{Memory: m, Score: 0.4},
	}, nil, formatPlain)
	with, _ := json.Marshal(out[0])
	without, _ := json.Marshal(out[1])
	if !strings.Contains(string(with), `"raw_score":0.61`) {
		t.Errorf("raw_score missing from %s", with)
	}
	if strings.Contains(string(without), "raw_score") {
		t.Errorf("raw_score present on a hit without a vector score: %s", without)
	}
}
