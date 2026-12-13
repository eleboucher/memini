package importer_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/importer"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// A synthetic ChatGPT export: one conversation whose tree holds an abandoned
// first answer (a1, regenerated as a2), a hidden custom-instructions message, a
// tool call with its output, an image part, and a second conversation with no
// current_node.
const chatgptFixture = `[
 {"id":"conv-1","title":"Postgres tuning","create_time":1750000000.5,"current_node":"a3",
  "mapping":{
   "root":{"id":"root","parent":null,"children":["sys"],"message":null},
   "sys":{"id":"sys","parent":"root","children":["ci"],"message":{"author":{"role":"system"},
     "content":{"content_type":"text","parts":["You are ChatGPT"]}}},
   "ci":{"id":"ci","parent":"sys","children":["u1"],"message":{"author":{"role":"user"},
     "content":{"content_type":"user_editable_context","user_profile":"profile text"},
     "metadata":{"is_visually_hidden_from_conversation":true,"is_user_system_message":true}}},
   "u1":{"id":"u1","parent":"ci","children":["a1","a2"],"message":{"author":{"role":"user"},"create_time":1750000001,
     "content":{"content_type":"multimodal_text","parts":[{"asset_pointer":"file://x"},"How should I size shared_buffers?"]}}},
   "a1":{"id":"a1","parent":"u1","children":[],"message":{"author":{"role":"assistant"},"recipient":"all",
     "content":{"content_type":"text","parts":["ABANDONED first answer"]}}},
   "a2":{"id":"a2","parent":"u1","children":["t1"],"message":{"author":{"role":"assistant"},"recipient":"all",
     "content":{"content_type":"text","parts":["Start at a quarter of RAM."]}}},
   "t1":{"id":"t1","parent":"a2","children":["t2"],"message":{"author":{"role":"assistant"},"recipient":"python",
     "content":{"content_type":"code","text":"print(64/4)"}}},
   "t2":{"id":"t2","parent":"t1","children":["a2b"],"message":{"author":{"role":"tool","name":"python"},
     "content":{"content_type":"execution_output","text":"16.0"}}},
   "a2b":{"id":"a2b","parent":"t2","children":["u2"],"message":{"author":{"role":"assistant"},"recipient":"all",
     "content":{"content_type":"text","parts":["So 16 GB on a 64 GB host."]}}},
   "u2":{"id":"u2","parent":"a2b","children":["a3"],"message":{"author":{"role":"user"},"create_time":1750000100,
     "content":{"content_type":"text","parts":["And work_mem?"]}}},
   "a3":{"id":"a3","parent":"u2","children":[],"message":{"author":{"role":"assistant"},
     "content":{"content_type":"text","parts":["Keep it small and raise it per session."]}}}
  }},
 {"conversation_id":"conv-2","title":"No pointer",
  "mapping":{
   "r":{"id":"r","children":["q"],"message":null},
   "q":{"id":"q","parent":"r","children":["old","new"],"message":{"author":{"role":"user"},
     "content":{"content_type":"text","parts":["Which index type suits a JSONB column?"]}}},
   "old":{"id":"old","parent":"q","children":[],"message":{"author":{"role":"assistant"},
     "content":{"content_type":"text","parts":["ABANDONED older reply"]}}},
   "new":{"id":"new","parent":"q","children":[],"message":{"author":{"role":"assistant"},
     "content":{"content_type":"text","parts":["A GIN index."]}}}
  }},
 {"id":"conv-3","title":"Unanswered","current_node":"only",
  "mapping":{"only":{"id":"only","message":{"author":{"role":"user"},
     "content":{"content_type":"text","parts":["anyone there?"]}}}}}
]`

func TestParseChatGPTFollowsTheCurrentBranch(t *testing.T) {
	recs, err := importer.Parse(importer.SourceChatGPT, []byte(chatgptFixture))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []struct{ id, content string }{
		{"chatgpt:conv-1:0000", "user: How should I size shared_buffers?\nassistant: Start at a quarter of RAM.\nSo 16 GB on a 64 GB host."},
		{"chatgpt:conv-1:0001", "user: And work_mem?\nassistant: Keep it small and raise it per session."},
		{"chatgpt:conv-2:0000", "user: Which index type suits a JSONB column?\nassistant: A GIN index."},
	}
	if len(recs) != len(want) {
		t.Fatalf("got %d records, want %d: %+v", len(recs), len(want), recs)
	}
	for i, w := range want {
		if recs[i].ID != w.id || recs[i].Content != w.content {
			t.Errorf("record %d = %q %q\nwant %q %q", i, recs[i].ID, recs[i].Content, w.id, w.content)
		}
	}
	r := recs[0]
	if r.Tier != memory.TierEpisodic || r.Namespace != "" || r.ExpiresAt == nil {
		t.Errorf("want an episodic record with no namespace and a TTL: %+v", r)
	}
	if !r.CreatedAt.Equal(time.Unix(1750000001, 0)) {
		t.Errorf("CreatedAt = %v, want the user message's create_time", r.CreatedAt)
	}
	if r.Metadata["session_id"] != "conv-1" || r.Metadata["title"] != "Postgres tuning" || r.Metadata["source"] != "chatgpt" {
		t.Errorf("metadata = %v", r.Metadata)
	}
}

func TestParseChatGPTRejectsOtherJSON(t *testing.T) {
	for _, data := range []string{`{"not":"an array"}`, `[{"uuid":"x","chat_messages":[]}]`} {
		if _, err := importer.Parse(importer.SourceChatGPT, []byte(data)); err == nil {
			t.Errorf("accepted %s", data)
		}
	}
	if recs, err := importer.Parse(importer.SourceChatGPT, []byte(`[]`)); err != nil || len(recs) != 0 {
		t.Errorf("an empty export: %v, %v", recs, err)
	}
}

// A synthetic Claude export: a newer-style message with typed content blocks,
// an older-style one with only "text", and an unanswered conversation.
const claudeFixture = `[
 {"uuid":"c-1","name":"Trip planning","created_at":"2026-03-01T10:00:00Z","chat_messages":[
   {"uuid":"m1","sender":"human","text":"What is the best month to visit Kyoto?","created_at":"2026-03-01T10:00:01.123456Z",
    "content":[{"type":"text","text":"What is the best month to visit Kyoto?"}]},
   {"uuid":"m2","sender":"assistant","text":"IGNORED when blocks exist","created_at":"2026-03-01T10:00:05Z",
    "content":[{"type":"thinking","thinking":"private reasoning"},{"type":"text","text":"November, for the autumn leaves."},
               {"type":"tool_use","name":"search"},{"type":"text","text":"April is the other good choice."}]},
   {"uuid":"m3","sender":"human","text":"How many days do I need?","created_at":"2026-03-01T10:01:00Z"},
   {"uuid":"m4","sender":"assistant","text":"Three full days covers the main sights.","created_at":"2026-03-01T10:01:04Z"}
 ]},
 {"uuid":"c-2","name":"","chat_messages":[{"sender":"human","text":"hello?"}]}
]`

func TestParseClaudeExport(t *testing.T) {
	recs, err := importer.Parse(importer.SourceClaude, []byte(claudeFixture))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []struct{ id, content string }{
		{"claude:c-1:0000", "user: What is the best month to visit Kyoto?\nassistant: November, for the autumn leaves.\n\nApril is the other good choice."},
		{"claude:c-1:0001", "user: How many days do I need?\nassistant: Three full days covers the main sights."},
	}
	if len(recs) != len(want) {
		t.Fatalf("got %d records, want %d: %+v", len(recs), len(want), recs)
	}
	for i, w := range want {
		if recs[i].ID != w.id || recs[i].Content != w.content {
			t.Errorf("record %d = %q %q\nwant %q %q", i, recs[i].ID, recs[i].Content, w.id, w.content)
		}
	}
	if got := recs[0].CreatedAt; got.Format(time.RFC3339) != "2026-03-01T10:00:01Z" {
		t.Errorf("CreatedAt = %v", got)
	}
	if recs[0].Metadata["session_id"] != "c-1" || recs[0].Metadata["title"] != "Trip planning" {
		t.Errorf("metadata = %v", recs[0].Metadata)
	}
	if strings.Contains(recs[0].Content, "private reasoning") {
		t.Error("thinking blocks must not be imported")
	}
	if _, err := importer.Parse(importer.SourceClaude, []byte(chatgptFixture)); err == nil {
		t.Error("a ChatGPT export was accepted as a Claude export")
	}
}

func TestLoadClaudeCodeMemoryReadsTopicFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"MEMORY.md":           "- [Role](user_role.md) — who the user is\n",
		"user_role.md":        "The user maintains the billing service and prefers small pull requests.\n",
		"feedback_testing.md": "---\nname: testing\n---\nAlways run the integration suite before proposing a merge.\n",
		"empty.md":            "  \n",
		"notes.txt":           "not a memory file",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub.md"), 0o700); err != nil {
		t.Fatal(err)
	}

	recs, err := importer.LoadClaudeCodeMemory(dir)
	if err != nil {
		t.Fatalf("LoadClaudeCodeMemory: %v", err)
	}
	if len(recs) != 2 {
		t.Fatalf("got %d records, want the two topic files: %+v", len(recs), recs)
	}
	// Directory order: feedback_testing.md, then user_role.md.
	if recs[0].Metadata["file"] != "feedback_testing.md" || recs[1].Metadata["file"] != "user_role.md" {
		t.Errorf("files = %v, %v", recs[0].Metadata["file"], recs[1].Metadata["file"])
	}
	// A topic file is stored as written.
	if recs[0].Content != "---\nname: testing\n---\nAlways run the integration suite before proposing a merge." {
		t.Errorf("content = %q", recs[0].Content)
	}
	for _, r := range recs {
		if r.Tier != memory.TierSemantic || r.Namespace != "" || r.ID != "" || r.CreatedAt.IsZero() {
			t.Errorf("want a durable record with no namespace, a content-addressed id and the file time: %+v", r)
		}
	}

	if _, err := importer.LoadClaudeCodeMemory(t.TempDir()); err == nil {
		t.Error("a directory with no topic files must be an error")
	}
	if _, err := importer.Parse(importer.SourceClaudeCodeMemory, []byte("x")); err == nil {
		t.Error("claude-code-memory must refuse file input")
	}
}

// The ChatGPT, Claude and Claude Code memory sources go through the same
// pipeline as the others: provenance tag and metadata, the caller's namespace,
// dry-run, and idempotent re-import.
func TestNewSourcesGoThroughTheImportPipeline(t *testing.T) {
	ctx := context.Background()
	memDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(memDir, "project_layout.md"),
		[]byte("The API handlers live under internal/api and are generated from the OpenAPI file."), 0o600); err != nil {
		t.Fatal(err)
	}
	memRecs, err := importer.LoadClaudeCodeMemory(memDir)
	if err != nil {
		t.Fatal(err)
	}
	gptRecs, err := importer.Parse(importer.SourceChatGPT, []byte(chatgptFixture))
	if err != nil {
		t.Fatal(err)
	}
	claudeRecs, err := importer.Parse(importer.SourceClaude, []byte(claudeFixture))
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		src  importer.Source
		recs []importer.Record
		tier memory.Tier
	}{
		{importer.SourceChatGPT, gptRecs, memory.TierEpisodic},
		{importer.SourceClaude, claudeRecs, memory.TierEpisodic},
		{importer.SourceClaudeCodeMemory, memRecs, memory.TierSemantic},
	} {
		t.Run(string(c.src), func(t *testing.T) {
			st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "import.db"), 32)
			if err != nil {
				t.Fatalf("open store: %v", err)
			}
			defer func() { _ = st.Close() }()
			im := importer.NewLocal(st, embedtest.New(32))
			opts := importer.Options{
				DefaultNamespace: "personal", Source: c.src, DefaultImportance: 0.25,
				SkipExisting: true, DedupContent: true, MinContentLen: 20,
			}

			dry := opts
			dry.DryRun = true
			rep, err := im.Import(ctx, slices.Clone(c.recs), dry)
			if err != nil || rep.Imported != 0 || rep.Namespaces["personal"] != len(c.recs) {
				t.Fatalf("dry run: %+v, %v", rep, err)
			}
			if ms, _ := st.List(ctx, "personal", store.Filter{}, 0); len(ms) != 0 {
				t.Fatalf("dry run wrote %d memories", len(ms))
			}

			rep, err = im.Import(ctx, slices.Clone(c.recs), opts)
			if err != nil || rep.Imported != len(c.recs) || len(rep.Errors) != 0 {
				t.Fatalf("import: %+v, %v", rep, err)
			}
			ms, err := st.List(ctx, "personal", store.Filter{}, 0)
			if err != nil || len(ms) != len(c.recs) {
				t.Fatalf("stored %d, want %d (%v)", len(ms), len(c.recs), err)
			}
			for _, m := range ms {
				if m.Tier != c.tier {
					t.Errorf("tier = %s, want %s", m.Tier, c.tier)
				}
				if m.Metadata["import_source"] != string(c.src) {
					t.Errorf("import_source = %v", m.Metadata["import_source"])
				}
				if !slices.ContainsFunc(m.Tags, func(tag string) bool {
					return strings.HasPrefix(tag, "import:"+string(c.src)+":")
				}) {
					t.Errorf("no provenance tag in %v", m.Tags)
				}
			}

			rep, err = im.Import(ctx, slices.Clone(c.recs), opts)
			if err != nil || rep.Imported != 0 || rep.Duplicates != len(c.recs) {
				t.Errorf("re-import: %+v, %v", rep, err)
			}
		})
	}
}
