package rest

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

func TestApiScoredRerankTruncated(t *testing.T) {
	mk := func(id string, trunc bool) store.Scored {
		return store.Scored{
			Memory: &memory.Memory{ID: id, Namespace: "alice", Content: "c", Tier: memory.TierSemantic,
				CreatedAt: time.Unix(1_700_000_000, 0).UTC()},
			RerankTruncated: trunc,
		}
	}
	out := apiScored([]store.Scored{mk("a", true), mk("b", false)}, nil, formatPlain)
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got[0]["rerank_truncated"] != true {
		t.Errorf("flagged hit: %v", got[0])
	}
	if _, ok := got[1]["rerank_truncated"]; ok {
		t.Errorf("unflagged hit carries the key: %v", got[1])
	}
}
