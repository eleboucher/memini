//go:build bench

package main

import (
	"context"
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"log/slog"
	"os"
	"sync"

	"github.com/eleboucher/memini/internal/embed"
)

// diskCache wraps an Embedder with a persistent content-hashed cache, so
// identical text is embedded once across process runs. Safe for concurrent use.
type diskCache struct {
	inner embed.Embedder
	path  string

	mu        sync.Mutex
	cache     map[string][]float32
	dirty     bool
	lastSaved int
}

// autosaveEvery flushes to disk after this many new vectors accumulate.
const autosaveEvery = 500

// newDiskCache wraps inner, loading any existing cache at path. A corrupt
// cache file is discarded (and logged) rather than half-loaded.
func newDiskCache(inner embed.Embedder, path string) *diskCache {
	d := &diskCache{inner: inner, path: path, cache: map[string][]float32{}}
	if f, err := os.Open(path); err == nil {
		if err := gob.NewDecoder(f).Decode(&d.cache); err != nil {
			slog.Warn("embed disk cache: discarding corrupt cache file", "path", path, "err", err)
			d.cache = map[string][]float32{}
		}
		_ = f.Close()
	}
	return d
}

// Dims returns the wrapped embedder's dimensionality.
func (d *diskCache) Dims() int { return d.inner.Dims() }

// Len reports how many vectors are cached.
func (d *diskCache) Len() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.cache)
}

// Embed serves cache hits and embeds only misses, recording new vectors.
func (d *diskCache) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	var missIdx []int
	var missText []string

	d.mu.Lock()
	for i, t := range texts {
		if v, ok := d.cache[cacheKey(t)]; ok {
			out[i] = v
		} else {
			missIdx = append(missIdx, i)
			missText = append(missText, t)
		}
	}
	d.mu.Unlock()

	if len(missText) > 0 {
		vecs, err := d.inner.Embed(ctx, missText)
		if err != nil {
			return nil, err
		}
		d.mu.Lock()
		for j, v := range vecs {
			out[missIdx[j]] = v
			d.cache[cacheKey(missText[j])] = v
		}
		d.dirty = true
		shouldSave := len(d.cache)-d.lastSaved >= autosaveEvery
		d.mu.Unlock()
		if shouldSave {
			if err := d.Save(); err != nil {
				// Not fatal for this embed, but a persistent save problem means
				// every vector is re-embedded (and re-billed) on the next run.
				slog.Warn("embed disk cache: autosave failed", "path", d.path, "err", err)
			}
		}
	}
	return out, nil
}

// Save persists the cache to disk if it changed.
func (d *diskCache) Save() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.dirty {
		return nil
	}
	tmp := d.path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := gob.NewEncoder(f).Encode(d.cache); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, d.path); err != nil {
		return err
	}
	d.dirty = false
	d.lastSaved = len(d.cache)
	return nil
}

// cacheKey is the key the cache used while it lived in internal/embed, so
// existing cache files still hit.
func cacheKey(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
