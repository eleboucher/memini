package importer

import (
	"fmt"

	"github.com/eleboucher/memini/internal/memory"
)

// meminiRecord is memini's own portable shape: a bare array or {"memories": [...]}.
type meminiRecord struct {
	ID         string         `json:"id"`
	Namespace  string         `json:"namespace"`
	Tier       string         `json:"tier"`
	Content    string         `json:"content"`
	Summary    string         `json:"summary"`
	Tags       []string       `json:"tags"`
	Metadata   map[string]any `json:"metadata"`
	Importance float64        `json:"importance"`
	CreatedAt  string         `json:"created_at"`
	UpdatedAt  string         `json:"updated_at"`
	ExpiresAt  string         `json:"expires_at"`

	Authorship    string            `json:"authorship,omitempty"` // the stored value, not the inferred one
	Confidence    *float64          `json:"confidence,omitempty"`
	Citations     []memory.Citation `json:"citations,omitempty"`
	ValidatedAt   string            `json:"validated_at,omitempty"` // RFC3339Nano
	ValidatedHash string            `json:"validated_hash,omitempty"`
	Validation    string            `json:"validation,omitempty"`
}

func parseMemini(data []byte) ([]Record, error) {
	var arr []meminiRecord
	if err := unmarshalList(data, "memories", &arr); err != nil {
		return nil, fmt.Errorf("import: parse memini: %w", err)
	}
	recs := make([]Record, 0, len(arr))
	for _, r := range arr {
		rec := Record{
			ID:         r.ID,
			Namespace:  r.Namespace,
			Tier:       memory.Tier(r.Tier),
			Content:    r.Content,
			Summary:    r.Summary,
			Tags:       r.Tags,
			Metadata:   r.Metadata,
			Importance: r.Importance,
			CreatedAt:  parseTime(r.CreatedAt),
			UpdatedAt:  parseTime(r.UpdatedAt),

			Authorship:    memory.Authorship(r.Authorship),
			Confidence:    r.Confidence,
			Citations:     r.Citations,
			ValidatedHash: r.ValidatedHash,
			Validation:    memory.ValidationState(r.Validation),
		}
		if t := parseTime(r.ExpiresAt); !t.IsZero() {
			rec.ExpiresAt = &t
		}
		if t := parseTime(r.ValidatedAt); !t.IsZero() {
			rec.ValidatedAt = &t
		}
		recs = append(recs, rec)
	}
	return recs, nil
}
