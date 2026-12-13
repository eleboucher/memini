package tokens_test

import (
	"testing"

	"github.com/eleboucher/memini/internal/tokens"
)

func TestCharBudget(t *testing.T) {
	for in, want := range map[int]int{
		4096: 12240, 8192: 24528, 512: 1488, 256: 720,
		17: 3, 16: 0, 0: 0, -5: 0,
	} {
		if got := tokens.CharBudget(in); got != want {
			t.Errorf("CharBudget(%d) = %d, want %d", in, got, want)
		}
	}
}
