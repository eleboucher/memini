//go:build bench

package main

import (
	"context"
	"path/filepath"
	"testing"
)

// countingEmbedder counts Embed calls and returns zero vectors.
type countingEmbedder struct {
	dims  int
	calls int
}

func (c *countingEmbedder) Dims() int { return c.dims }

func (c *countingEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	c.calls++
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = make([]float32, c.dims)
	}
	return out, nil
}

func TestDiskCacheRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.gob")
	ctx := context.Background()

	inner := &countingEmbedder{dims: 4}
	dc := newDiskCache(inner, path)
	if _, err := dc.Embed(ctx, []string{"hello", "world"}); err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if dc.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", dc.Len())
	}
	if err := dc.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// A fresh instance over the same path should serve hits without embedding.
	inner2 := &countingEmbedder{dims: 4}
	dc2 := newDiskCache(inner2, path)
	if dc2.Len() != 2 {
		t.Fatalf("loaded Len() = %d, want 2", dc2.Len())
	}
	if _, err := dc2.Embed(ctx, []string{"hello", "world"}); err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if inner2.calls != 0 {
		t.Fatalf("expected cross-instance cache hits, inner called %d times", inner2.calls)
	}
}
