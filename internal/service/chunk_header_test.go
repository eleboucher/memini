package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/chunk"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

// backfillChunkInputs writes one long tagged memory, runs the chunk backfill
// and returns what the backfill sent to the embedder, plus the chunk text the
// store matched for phrase.
func backfillChunkInputs(t *testing.T, phrase string, opts ...service.Option) (inputs []string, content, matched string) {
	t.Helper()
	st := chunkTestStore(t)
	rec := &recordingEmbedder{Embedder: truncatingEmbedder()}
	svc := service.New(st, rec, append([]service.Option{service.WithChunkEmbed(testChunkCfg())}, opts...)...)
	content = "Deploy runbook\n\n" + longMemoryWithBuriedPhrase(phrase)
	if _, err := svc.Remember(context.Background(), service.RememberInput{
		Namespace: "alice", Tier: memory.TierSemantic, Content: content, Tags: []string{"ops", "ci"},
	}); err != nil {
		t.Fatalf("remember: %v", err)
	}
	rec.texts = nil
	if n, err := svc.BackfillChunks(context.Background()); err != nil || n != 1 {
		t.Fatalf("backfill: n=%d err=%v", n, err)
	}
	inputs = rec.texts
	got, err := st.(store.ChunkStore).ChunkVectorSearch(context.Background(), "alice", queryVec(t, phrase), store.Filter{}, 1)
	if err != nil || len(got) == 0 {
		t.Fatalf("chunk search: %v (%d hits)", err, len(got))
	}
	return inputs, content, got[0].MatchedChunk
}

func TestChunkHeadersOffEmbedsBareChunks(t *testing.T) {
	inputs, content, _ := backfillChunkInputs(t, "the flaky test is TestShardRebalance")
	want := chunk.Split(content, testChunkCfg()).Chunks
	if strings.Join(inputs, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("embedder inputs differ from the bare chunks:\ngot  %q\nwant %q", inputs, want)
	}
}

func TestChunkHeadersOnPrefixesEmbeddingTextOnly(t *testing.T) {
	const phrase = "the flaky test is TestShardRebalance"
	inputs, content, matched := backfillChunkInputs(t, phrase, service.WithChunkHeaders(true))
	bare := chunk.Split(content, testChunkCfg()).Chunks
	if len(inputs) != len(bare) {
		t.Fatalf("got %d embedder inputs, want %d", len(inputs), len(bare))
	}
	for i, in := range inputs {
		if want := "Deploy runbook\ntags: ops, ci\n\n" + bare[i]; in != want {
			t.Fatalf("input %d:\ngot  %q\nwant %q", i, in, want)
		}
	}
	if strings.HasPrefix(matched, "Deploy runbook\ntags:") || !strings.Contains(matched, phrase) {
		t.Fatalf("stored chunk text should be the bare segment, got %q", matched)
	}
}
