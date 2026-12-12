package service_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

// flakyBackend is a model server that refuses connections while down and
// otherwise serves one request at a time, each taking per. It records the
// caller class of every document embed it serves.
type flakyBackend struct {
	*embedtest.Fake
	down atomic.Bool
	per  time.Duration
	slot chan struct{}

	refused       atomic.Int64
	backgroundDoc atomic.Int64
	otherDoc      atomic.Int64
}

func (b *flakyBackend) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if b.down.Load() {
		b.refused.Add(1)
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	}
	select {
	case b.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-b.slot }()
	select {
	case <-time.After(b.per):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	switch embed.ClassOf(ctx) {
	case embed.ClassBackground:
		b.backgroundDoc.Add(1)
	case embed.ClassWrite:
		b.otherDoc.Add(1)
	case embed.ClassQuery:
	}
	return b.Fake.Embed(ctx, texts)
}

// TestRepairQueueDrainsPromptlyAfterAnOutage: writes made while the embedder
// is down are stored without a vector. Once it answers again the worker must
// repair them promptly, here inside 3 seconds on a worker polling every 20ms,
// rather than leave each row to its own backoff (5 seconds doubling to 30
// minutes, then parked for an hour). The outage must not have used up the
// rows' attempts, the repairs must run in the background class, and a recall
// issued during the drain must keep its budget.
func TestRepairQueueDrainsPromptlyAfterAnOutage(t *testing.T) {
	const (
		rows         = 20
		per          = 20 * time.Millisecond
		outage       = 1500 * time.Millisecond
		drainWithin  = 3 * time.Second
		recallBudget = 200 * time.Millisecond
	)
	ctx, cancel := context.WithCancel(context.Background())
	st := openRepairStore(t, filepath.Join(t.TempDir(), "m.db"))
	backend := &flakyBackend{Fake: embedtest.New(dims), per: per, slot: make(chan struct{}, 1)}
	gate := embed.NewGate(backend, embed.GateConfig{BackgroundMax: 1})
	svc := service.New(st, gate, service.WithSyncReinforce(),
		service.WithWriteEmbedTimeout(time.Second), service.WithRecallEmbedTimeout(recallBudget))

	if _, err := svc.Remember(ctx, service.RememberInput{
		Namespace: "alice", Content: "hello world", Tier: memory.TierSemantic,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	backend.down.Store(true)
	ids := make([]string, 0, rows)
	for i := range rows {
		m, err := svc.Remember(ctx, service.RememberInput{
			Namespace: "alice", Content: fmt.Sprintf("written during the outage, fact number %d", i),
			Tier: memory.TierSemantic,
		})
		if err != nil {
			t.Fatalf("write %d during the outage: %v", i, err)
		}
		ids = append(ids, m.ID)
	}

	refusedWrites := backend.refused.Load()
	go svc.RunRepairWorker(ctx, 20*time.Millisecond)
	t.Cleanup(func() { cancel(); svc.WaitBackground() })
	time.Sleep(outage)
	probes := backend.refused.Load() - refusedWrites
	writesServed := backend.otherDoc.Load()
	backend.down.Store(false)
	recovered := time.Now()

	// A recall while the backlog drains.
	time.Sleep(3 * per)
	var degraded string
	if _, err := svc.Recall(ctx, service.RecallInput{
		Namespace: "alice", Query: "hello", Limit: 5, Degraded: &degraded,
	}); err != nil {
		t.Fatalf("recall during the drain: %v", err)
	}
	if degraded != "" {
		t.Errorf("recall during the drain degraded as %q, want healthy", degraded)
	}

	pending := func() int {
		n := 0
		for _, id := range ids {
			vec, err := st.GetEmbedding(ctx, "alice", id)
			if err != nil {
				t.Fatalf("get embedding: %v", err)
			}
			if len(vec) == 0 {
				n++
			}
		}
		return n
	}
	// The one row that met the outage first carries its own first backoff (up
	// to 5 seconds); every other row was never tried and is due at once.
	for pending() > 1 {
		if time.Since(recovered) > drainWithin {
			t.Fatalf("%d of %d rows still have no vector %v after the embedder came back", pending(), rows, drainWithin)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for pending() > 0 {
		if time.Since(recovered) > drainWithin+5*time.Second {
			t.Fatalf("the row that met the outage was not repaired after its first backoff")
		}
		time.Sleep(20 * time.Millisecond)
	}

	for _, id := range ids {
		state, attempts, _, err := st.RepairStateOf(ctx, "alice", id)
		if err != nil {
			t.Fatal(err)
		}
		if state == store.RepairFailed {
			t.Errorf("row %s was parked by the outage", id)
		}
		if attempts > 3 {
			t.Errorf("row %s was charged %d attempts across the outage, want the outage to cost a row at most a few", id, attempts)
		}
	}
	if got := backend.backgroundDoc.Load(); got < rows {
		t.Errorf("repairs served in the background class = %d, want at least %d", got, rows)
	}
	if got := backend.otherDoc.Load() - writesServed; got != 0 {
		t.Errorf("%d repair embeds ran outside the background class", got)
	}
	// Backing off: 1.5s of outage at a 20ms poll is 75 ticks. The worker must
	// not have called the dead embedder on every one of them, let alone once
	// per row.
	if probes > 20 {
		t.Errorf("embedder calls during the outage = %d, want the worker to back off", probes)
	}
}
