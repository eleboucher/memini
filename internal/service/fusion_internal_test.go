//go:build !bench

package service

import "testing"

func TestScoreFusionClampsOutsideBench(t *testing.T) {
	for _, tt := range []struct{ in, want float64 }{{-1, 0}, {0.3, 0.3}, {2, 1}} {
		s := &Service{}
		WithScoreFusion(tt.in)(s)
		if s.scoreFusionAlpha != tt.want || s.rankFusion() {
			t.Fatalf("WithScoreFusion(%v): alpha %v rankFusion %v, want %v false", tt.in, s.scoreFusionAlpha, s.rankFusion(), tt.want)
		}
	}
}
