package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// tagEmbedder returns, for every text, a vector of width dims whose first
// value is tag, and records the texts it embedded. failAfter > 0 makes the
// call that would exceed failAfter texts fail.
type tagEmbedder struct {
	tag       float32
	dims      int
	texts     []string
	failAfter int
}

func (e *tagEmbedder) Dims() int { return e.dims }

func (e *tagEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	if e.failAfter > 0 && len(e.texts)+len(texts) > e.failAfter {
		return nil, errors.New("embedder down")
	}
	e.texts = append(e.texts, texts...)
	out := make([][]float32, len(texts))
	for i := range texts {
		v := make([]float32, e.dims)
		v[0] = e.tag
		out[i] = v
	}
	return out, nil
}

// keepStore opens a store at path the way openStore does with
// MEMINI_EMBED_KEEP_RETIRED set.
func keepStore(t *testing.T, path string, dims int) *sqlitevec.Store {
	t.Helper()
	st, err := sqlitevec.Open(context.Background(), path, dims, sqlitevec.WithVectorResize())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return st
}

func keepCfg(model string, dims int) *config.Config {
	return &config.Config{EmbedModel: model, EmbedDims: dims, EmbedBaseURL: "http://x",
		ReembedOnModelChange: true, EmbedKeepRetired: true}
}

func writeMem(t *testing.T, st store.Store, id, content string, vec []float32) {
	t.Helper()
	now := time.Unix(1_700_000_000, 0).UTC()
	if err := st.Upsert(context.Background(), &memory.Memory{
		ID: id, Namespace: "ns", Content: content, Tier: memory.TierSemantic,
		Embedding: vec, CreatedAt: now, UpdatedAt: now, LastAccessedAt: now,
	}); err != nil {
		t.Fatalf("upsert %s: %v", id, err)
	}
}

func tagged(tag float32, dims int) []float32 {
	v := make([]float32, dims)
	v[0] = tag
	return v
}

func vecOf(t *testing.T, st store.Store, id string) []float32 {
	t.Helper()
	v, err := st.GetEmbedding(context.Background(), "ns", id)
	if err != nil {
		t.Fatalf("get embedding %s: %v", id, err)
	}
	return v
}

// A→B→A: going back to A embeds only the memory edited and the one written
// under B; the unchanged one gets its A vector back without an embed call.
func TestSwitchBackEmbedsOnlyWhatChanged(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "s.db")
	st := keepStore(t, path, 4)
	defer func() { _ = st.Close() }()
	if err := st.SetEmbedModel(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	writeMem(t, st, "same", "unchanged fact", tagged(1, 4))
	writeMem(t, st, "edit", "fact before the edit", tagged(1, 4))

	b := &tagEmbedder{tag: 2, dims: 4}
	if err := reconcileEmbedModel(ctx, st, b, keepCfg("b", 4), quietLog()); err != nil {
		t.Fatalf("switch to b: %v", err)
	}
	if len(b.texts) != 2 || vecOf(t, st, "same")[0] != 2 {
		t.Fatalf("switch to b embedded %d texts, same=%v; want 2 and a b vector", len(b.texts), vecOf(t, st, "same"))
	}
	writeMem(t, st, "edit", "fact after the edit", tagged(2, 4))
	writeMem(t, st, "new", "fact written under b", tagged(2, 4))

	a := &tagEmbedder{tag: 1, dims: 4}
	if err := reconcileEmbedModel(ctx, st, a, keepCfg("a", 4), quietLog()); err != nil {
		t.Fatalf("switch back to a: %v", err)
	}
	slices.Sort(a.texts)
	if want := []string{"fact after the edit", "fact written under b"}; !slices.Equal(a.texts, want) {
		t.Fatalf("switch back embedded %q, want %q", a.texts, want)
	}
	for _, id := range []string{"same", "edit", "new"} {
		if v := vecOf(t, st, id); v[0] != 1 {
			t.Fatalf("%s vector after switching back = %v, want an a vector", id, v)
		}
	}
	sets, err := st.ListVectorSets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sets) != 1 || sets[0].Model != "b" || sets[0].Rows != 3 {
		t.Fatalf("kept sets = %+v, want only b with 3 vectors (a was restored and deleted)", sets)
	}
	if m, _ := st.EmbedModel(ctx); m != "a" {
		t.Fatalf("recorded model = %q, want a", m)
	}
}

// Same model, new width: the tables are resized and every memory re-embedded;
// going back restores the old width's vectors.
func TestSwitchWidth(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "w.db")
	st := keepStore(t, path, 4)
	if err := st.SetEmbedModel(ctx, "m"); err != nil {
		t.Fatal(err)
	}
	writeMem(t, st, "x", "a fact", tagged(1, 4))
	_ = st.Close()

	st = keepStore(t, path, 3)
	wide := &tagEmbedder{tag: 3, dims: 3}
	if err := guardEmbedModel(ctx, st, keepCfg("m", 3)); err == nil {
		t.Fatal("the one-shot guard must refuse a width the vectors do not have")
	}
	if err := reconcileEmbedModel(ctx, st, wide, keepCfg("m", 3), quietLog()); err != nil {
		t.Fatalf("switch width: %v", err)
	}
	if v := vecOf(t, st, "x"); len(v) != 3 || len(wide.texts) != 1 {
		t.Fatalf("after the width switch x=%v, embedded %d", v, len(wide.texts))
	}
	_ = st.Close()

	st = keepStore(t, path, 4)
	defer func() { _ = st.Close() }()
	back := &tagEmbedder{tag: 1, dims: 4}
	if err := reconcileEmbedModel(ctx, st, back, keepCfg("m", 4), quietLog()); err != nil {
		t.Fatalf("switch back: %v", err)
	}
	if v := vecOf(t, st, "x"); len(v) != 4 || v[0] != 1 || len(back.texts) != 0 {
		t.Fatalf("after switching back x=%v, embedded %d; want the kept 4-wide vector and no embed", v, len(back.texts))
	}
}

// A switch that fails halfway leaves the old set kept and the switch marked;
// configuring the old model again finishes cleanly with no embed for the
// unchanged memories, and nothing half-switched is ever kept.
func TestSwitchBackOutOfAFailedSwitch(t *testing.T) {
	ctx := context.Background()
	st := keepStore(t, filepath.Join(t.TempDir(), "f.db"), 4)
	defer func() { _ = st.Close() }()
	if err := st.SetEmbedModel(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	writeMem(t, st, "m1", "first", tagged(1, 4))
	writeMem(t, st, "m2", "second", tagged(1, 4))

	broken := &tagEmbedder{tag: 2, dims: 4, failAfter: 1}
	if err := reconcileEmbedModel(ctx, st, broken, keepCfg("b", 4), quietLog()); err == nil {
		t.Fatal("the switch to b should fail")
	}
	if err := guardEmbedModel(ctx, st, keepCfg("a", 4)); err == nil {
		t.Fatal("a store with a switch under way must not serve")
	}

	a := &tagEmbedder{tag: 1, dims: 4}
	if err := reconcileEmbedModel(ctx, st, a, keepCfg("a", 4), quietLog()); err != nil {
		t.Fatalf("back to a: %v", err)
	}
	if len(a.texts) != 0 {
		t.Fatalf("going back embedded %q, want nothing", a.texts)
	}
	for _, id := range []string{"m1", "m2"} {
		if v := vecOf(t, st, id); v[0] != 1 {
			t.Fatalf("%s = %v, want its a vector", id, v)
		}
	}
	if sets, _ := st.ListVectorSets(ctx); len(sets) != 0 {
		t.Fatalf("kept sets = %+v, want none: the half-switched b vectors must not be kept", sets)
	}
	if err := guardEmbedModel(ctx, st, keepCfg("a", 4)); err != nil {
		t.Fatalf("guard after going back: %v", err)
	}
}

// With the setting off nothing is kept and the width check is unchanged.
func TestSwitchSettingOff(t *testing.T) {
	ctx := context.Background()
	st := openModelStore(t)
	if err := st.SetEmbedModel(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	writeMem(t, st, "m1", "first", tagged(1, reembedTestDims))
	cfg := &config.Config{EmbedModel: "b", EmbedDims: reembedTestDims, EmbedBaseURL: "http://x", ReembedOnModelChange: true}
	if err := reconcileEmbedModel(ctx, st, &tagEmbedder{tag: 2, dims: reembedTestDims}, cfg, quietLog()); err != nil {
		t.Fatal(err)
	}
	if sets, _ := st.ListVectorSets(ctx); len(sets) != 0 {
		t.Fatalf("kept sets with the setting off = %+v", sets)
	}
}

// The first boot with MEMINI_DISTILL_PERSONAL_TO_HOME records the time; later
// boots read it back unchanged, and the setting off returns zero.
func TestPersonalToHomeSince(t *testing.T) {
	ctx := context.Background()
	st := openModelStore(t)
	if got, err := personalToHomeSince(ctx, st, &config.Config{}); err != nil || !got.IsZero() {
		t.Fatalf("off: %v (%v), want zero", got, err)
	}
	on := &config.Config{DistillPersonalToHome: true}
	first, err := personalToHomeSince(ctx, st, on)
	if err != nil || first.IsZero() {
		t.Fatalf("first boot: %v (%v)", first, err)
	}
	again, err := personalToHomeSince(ctx, st, on)
	if err != nil || !again.Equal(first) {
		t.Fatalf("second boot: %v (%v), want %v", again, err, first)
	}
}

// With MEMINI_EMBED_KEEP_RETIRED set, a width change is the vector switch's
// job: the dims migration, which drops the stored vectors, plans nothing.
func TestKeepRetiredSkipsDimsMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "k.db")
	st := keepStore(t, path, 4)
	writeMem(t, st, "m", "a fact", tagged(1, 4))
	_ = st.Close()
	cfg := &config.Config{Backend: config.BackendSQLite, SQLitePath: path, EmbedDims: 8}
	plan, err := planEmbedDims(ctx, cfg)
	if err != nil || !plan.Migrate {
		t.Fatalf("without the setting: plan %+v (%v), want a migration", plan, err)
	}
	cfg.EmbedKeepRetired = true
	plan, err = planEmbedDims(ctx, cfg)
	if err != nil || plan.Migrate || plan.Resume {
		t.Fatalf("with the setting: plan %+v (%v), want none", plan, err)
	}
}
