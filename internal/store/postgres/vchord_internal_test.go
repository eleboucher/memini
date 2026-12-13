package postgres

import "testing"

func TestVectorIndexWith(t *testing.T) {
	if got := vectorIndexWith(nil, nil); got != "" {
		t.Fatalf("no lists: clause = %q, want none so the index definition is unchanged", got)
	}
	if got := vectorIndexWith(nil, []int{10}); got != "" {
		t.Fatalf("probes without lists: clause = %q, want none", got)
	}
	const want = " WITH (options = $$\n[build.internal]\nlists = [4096, 262144]\n$$, probes = '40,80')"
	if got := vectorIndexWith([]int{4096, 262144}, []int{40, 80}); got != want {
		t.Fatalf("clause = %q, want %q", got, want)
	}
}

func TestVchordOptionsRejectNonPositive(t *testing.T) {
	if err := WithVchordLists([]int{2000, 0})(&Store{}); err == nil {
		t.Error("lists with a zero accepted")
	}
	if err := WithVchordProbes([]int{-1})(&Store{}); err == nil {
		t.Error("negative probes accepted")
	}
}
