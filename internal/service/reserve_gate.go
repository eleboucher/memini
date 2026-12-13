//go:build !bench

package service

import "github.com/eleboucher/memini/internal/store"

// reserveGate is empty outside bench builds: the reserve always uses the ratio
// and top-anchor bar. reserve_gate_bench.go adds the adaptive percentile gate
// that bench/reserve_sweep_test.go sweeps.
type reserveGate struct{}

func (reserveGate) bar(_ []store.Scored, _ int, ratioBar float64) float64 { return ratioBar }
