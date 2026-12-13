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
	ValidFrom  string         `json:"valid_from,omitempty"` // RFC3339Nano
	ValidTo    string         `json:"valid_to,omitempty"`   // RFC3339Nano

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

			Authorship:    knownAuthorship(r.Authorship),
			Confidence:    r.Confidence,
			Citations:     r.Citations,
			ValidatedHash: r.ValidatedHash,
			Validation:    knownValidation(r.Validation),
		}
		if t := parseTime(r.ExpiresAt); !t.IsZero() {
			rec.ExpiresAt = &t
		}
		if t := parseTime(r.ValidatedAt); !t.IsZero() {
			rec.ValidatedAt = &t
		}
		if t := parseTime(r.ValidFrom); !t.IsZero() {
			rec.ValidFrom = &t
		}
		if t := parseTime(r.ValidTo); !t.IsZero() {
			rec.ValidTo = &t
		}
		recs = append(recs, rec)
	}
	return recs, nil
}

// knownAuthorship maps an authorship value this build does not know to ""
// (unset), so a hand-edited or newer export cannot store an unknown value.
func knownAuthorship(v string) memory.Authorship {
	if a := memory.Authorship(v); a.Valid() {
		return a
	}
	return ""
}

// knownValidation maps a validation value this build does not know to ""
// (no verdict).
func knownValidation(v string) memory.ValidationState {
	switch s := memory.ValidationState(v); s {
	case memory.ValidationConfirmed, memory.ValidationInvalid:
		return s
	default:
		return memory.ValidationNone
	}
}
