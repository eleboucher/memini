//go:build bench

package service

import (
	"testing"

	"github.com/eleboucher/memini/internal/memory"
)

func TestReserveDurableTiersAdaptiveGate(t *testing.T) {
	tests := []struct {
		name           string
		tiers          []memory.Tier
		scores         []float64
		limit, reserve int
		gatePct        float64
		wantTop        string
	}{
		{
			name:   "off-topic durable below the window percentile is not promoted",
			tiers:  []memory.Tier{ep, ep, ep, se},
			scores: []float64{0.9, 0.8, 0.7, 0.3},
			limit:  3, reserve: 1, gatePct: 10,
			// P10 of {0.7,0.8,0.9} = 0.72 > 0.3: window stays pure relevance.
			wantTop: "abc",
		},
		{
			name:   "durable exactly at the percentile bar is promoted",
			tiers:  []memory.Tier{ep, ep, ep, se},
			scores: []float64{0.9, 0.8, 0.7, 0.72},
			limit:  3, reserve: 1, gatePct: 10,
			// P10 of {0.7,0.8,0.9} = 0.72 <= 0.72: promoted, evicting 'c'.
			wantTop: "adb",
		},
		{
			name:   "durable above the window floor is promoted",
			tiers:  []memory.Tier{ep, ep, ep, se},
			scores: []float64{0.9, 0.8, 0.7, 0.85},
			limit:  3, reserve: 1, gatePct: 50,
			// P50 of {0.7,0.8,0.9} = 0.8 <= 0.85: promoted, evicting 'c'.
			wantTop: "adb",
		},
		{
			name:   "bar is the original window's percentile, not re-derived per eviction",
			tiers:  []memory.Tier{ep, ep, ep, se, se},
			scores: []float64{0.9, 0.8, 0.7, 0.85, 0.82},
			limit:  3, reserve: 2, gatePct: 50,
			// Both durables clear P50=0.8 of the original window {0.7,0.8,0.9}.
			wantTop: "ade",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := reserveDurableTiers(scoredPool(tt.tiers, tt.scores), tt.limit, tt.reserve, defaultReservePromoteRatio, defaultReserveTopAnchor, reserveGate{pct: tt.gatePct})
			top := got
			if len(top) > tt.limit {
				top = top[:tt.limit]
			}
			if ids(top) != tt.wantTop {
				t.Fatalf("top %q, want %q (full: %q)", ids(top), tt.wantTop, ids(got))
			}
		})
	}
}
