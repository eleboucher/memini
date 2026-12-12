package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/embed"
)

// serialEmbedServer is an OpenAI-compatible embeddings endpoint that serves
// one request at a time, each taking per: a local model on one GPU or CPU.
func serialEmbedServer(t *testing.T, dims int, per time.Duration) *httptest.Server {
	t.Helper()
	slot := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		select {
		case slot <- struct{}{}:
		case <-r.Context().Done():
			return
		}
		defer func() { <-slot }()
		select {
		case <-time.After(per):
		case <-r.Context().Done():
			return
		}
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]item, len(req.Input))
		for i := range data {
			data[i] = item{Index: i, Embedding: make([]float32, dims)}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestRecallQueryKeepsItsBudgetDuringBackgroundBatchesAtDefaultConfig builds
// the embedder exactly as the server does, from default settings, against a
// backend that serves one request at a time. Eight background jobs each push a
// large batch; a recall query issued meanwhile must still finish inside
// MEMINI_RECALL_EMBED_TIMEOUT. Before background calls had their own cap, the
// query queued behind one request per job and timed out.
func TestRecallQueryKeepsItsBudgetDuringBackgroundBatchesAtDefaultConfig(t *testing.T) {
	const per = 400 * time.Millisecond
	srv := serialEmbedServer(t, 8, per)
	t.Setenv("MEMINI_EMBED_BASE_URL", srv.URL)
	t.Setenv("MEMINI_EMBED_DIMS", "8")
	t.Setenv("MEMINI_EMBED_MAX_CONCURRENCY", "")
	t.Setenv("MEMINI_EMBED_BACKGROUND_CONCURRENCY", "")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EmbedMaxConcurrency != 0 {
		t.Fatalf("MEMINI_EMBED_MAX_CONCURRENCY default = %d, want 0", cfg.EmbedMaxConcurrency)
	}
	log, _ := bufLog()
	embedder, err := buildEmbedder(cfg, log, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	bg, stop := context.WithCancel(embed.WithBackground(t.Context()))
	var wg sync.WaitGroup
	for job := range 8 {
		wg.Go(func() {
			texts := make([]string, 10*cfg.EmbedMaxBatch)
			for i := range texts {
				texts[i] = fmt.Sprintf("job %d document %d", job, i)
			}
			_, _ = embedder.Embed(bg, texts)
		})
	}
	defer wg.Wait()
	defer stop()
	time.Sleep(per / 2) // every job has asked for its first sub-batch

	ctx, cancel := context.WithTimeout(t.Context(), cfg.RecallEmbedTimeout)
	defer cancel()
	start := time.Now()
	if _, err := embed.EmbedQueryOne(ctx, embedder, "what did we decide"); err != nil {
		t.Fatalf("recall query failed after %v (budget %v): %v", time.Since(start), cfg.RecallEmbedTimeout, err)
	}
}
