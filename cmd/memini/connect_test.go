package main

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/jsonedit"
)

// connectEnvFor points every location `memini connect` can resolve at
// throwaway directories and returns the fake home and project directory.
func connectEnvFor(t *testing.T) (home, project string) {
	t.Helper()
	home, project = t.TempDir(), t.TempDir()
	// macOS temp dirs sit behind a symlink; the command resolves symlinks.
	home, _ = filepath.EvalSymlinks(home)
	project, _ = filepath.EvalSymlinks(project)
	t.Setenv("HOME", home)
	t.Chdir(project)
	t.Setenv("MEMINI_SQLITE_PATH", filepath.Join(home, "db", "memini.db"))
	for _, k := range []string{
		"COPILOT_HOME", "CLINE_MCP_SETTINGS_PATH", "APPDATA", "XDG_CONFIG_HOME",
		"MEMINI_BACKEND", "MEMINI_EMBED_MODEL", "MEMINI_EMBED_DIMS", "MEMINI_EMBED_BASE_URL", "MEMINI_POSTGRES_DSN",
	} {
		t.Setenv(k, "")
	}
	// A key in the environment must never be written anywhere.
	t.Setenv("MEMINI_API_KEY", "key-from-environment")
	return home, project
}

func runConnectCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	connectScope, connectFile, connectURL, connectAPIKey, connectNamespace = "", "", "", "", ""
	connectName, connectEnv, connectDryRun, connectRemove = "memini", nil, false, false
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs(append([]string{"connect"}, args...))
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
	})
	err := rootCmd.Execute()
	return out.String(), err
}

func readJSONPath(t *testing.T, path string, keys ...string) any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	v, ok, err := jsonedit.Get(data, keys...)
	if err != nil || !ok {
		t.Fatalf("%s: %v not found (%v):\n%s", path, keys, err, data)
	}
	return v
}

// The documented file locations, per host and platform.
func TestConnectTargets(t *testing.T) {
	connectEnvFor(t)
	for _, c := range []struct{ host, scope, goos, want string }{
		{"claude-desktop", "", "darwin", "/h/Library/Application Support/Claude/claude_desktop_config.json"},
		{"claude-desktop", "", "linux", "/h/.config/Claude/claude_desktop_config.json"},
		{"claude-code", "", "darwin", "/h/.claude.json"},
		{"claude-code", "project", "linux", ".mcp.json"},
		{"vscode", "", "linux", "/h/.copilot/mcp-config.json"},
		{"vscode", "project", "linux", ".mcp.json"},
		{"cursor", "", "darwin", "/h/.cursor/mcp.json"},
		{"cursor", "project", "darwin", ".cursor/mcp.json"},
		{"zed", "", "darwin", "/h/.config/zed/settings.json"},
		{"zed", "", "linux", "/h/.config/zed/settings.json"},
		{"zed", "project", "linux", ".zed/settings.json"},
		{"gemini-cli", "", "linux", "/h/.gemini/settings.json"},
		{"gemini-cli", "project", "linux", ".gemini/settings.json"},
		{"cline", "", "linux", "/h/.cline/data/settings/cline_mcp_settings.json"},
		{"roo", "", "linux", ".roo/mcp.json"},
		{"roo", "project", "darwin", ".roo/mcp.json"},
	} {
		h, err := findConnectHost(c.host)
		if err != nil {
			t.Fatal(err)
		}
		got, err := connectTarget(h, c.scope, "", c.goos, "/h")
		if err != nil || got != c.want {
			t.Errorf("%s scope=%q %s: got %q, %v; want %q", c.host, c.scope, c.goos, got, err, c.want)
		}
	}
	for _, c := range []struct{ host, scope, goos string }{
		{"claude-desktop", "project", "darwin"}, // no per-project file
		{"cline", "project", "linux"},
		{"roo", "user", "linux"},          // per-user file location not documented
		{"zed", "user", "windows"},        // location on Windows not confirmed
		{"claude-desktop", "", "windows"}, // APPDATA unset
		{"cursor", "everywhere", "linux"},
	} {
		h, _ := findConnectHost(c.host)
		if got, err := connectTarget(h, c.scope, "", c.goos, "/h"); err == nil {
			t.Errorf("%s scope=%q %s: want an error, got %q", c.host, c.scope, c.goos, got)
		}
	}
	h, _ := findConnectHost("vscode")
	t.Setenv("COPILOT_HOME", "/c")
	if got, _ := connectTarget(h, "", "", "linux", "/h"); got != "/c/mcp-config.json" {
		t.Errorf("COPILOT_HOME not honoured: %q", got)
	}
	h, _ = findConnectHost("cline")
	t.Setenv("CLINE_MCP_SETTINGS_PATH", "/x/mcp.json")
	if got, _ := connectTarget(h, "", "", "linux", "/h"); got != "/x/mcp.json" {
		t.Errorf("CLINE_MCP_SETTINGS_PATH not honoured: %q", got)
	}
	if _, err := findConnectHost("windsurf"); err == nil {
		t.Error("an unsupported host must be an error")
	}
}

// For every host: add over stdio next to someone else's entry, run again,
// switch to HTTP, and remove, checking the file after each step.
func TestConnectEveryHost(t *testing.T) {
	type shape struct {
		key       string
		stdio     map[string]any // fields beyond command/args/env
		httpURL   string         // name of the URL field; "" when HTTP is refused
		httpExtra map[string]any
	}
	shapes := map[string]shape{
		"claude-desktop": {key: "mcpServers"},
		"claude-code":    {key: "mcpServers", stdio: map[string]any{"type": "stdio"}, httpURL: "url", httpExtra: map[string]any{"type": "http"}},
		"vscode": {key: "mcpServers", stdio: map[string]any{"type": "stdio", "tools": []any{"*"}}, httpURL: "url",
			httpExtra: map[string]any{"type": "http", "tools": []any{"*"}}},
		"cursor":     {key: "mcpServers", httpURL: "url"},
		"zed":        {key: "context_servers", httpURL: "url"},
		"gemini-cli": {key: "mcpServers", httpURL: "httpUrl"},
		"cline":      {key: "mcpServers", httpURL: "url", httpExtra: map[string]any{"type": "streamableHttp"}},
		"roo":        {key: "mcpServers", httpURL: "url", httpExtra: map[string]any{"type": "streamable-http"}},
	}
	if len(shapes) != len(connectHosts) {
		t.Fatalf("%d hosts registered, %d covered here", len(connectHosts), len(shapes))
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	self, _ = filepath.EvalSymlinks(self)

	for _, h := range connectHosts {
		t.Run(h.name, func(t *testing.T) {
			home, _ := connectEnvFor(t)
			sh := shapes[h.name]
			path, err := connectTarget(h, "", "", "linux", home)
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(t.TempDir(), "config.json")
			// What the user already has: comments, their own server, other settings.
			original := "// my settings\n{\n  \"theme\": \"dark\",\n  \"" + sh.key +
				"\": {\n    \"theirs\": {\"command\": \"other\", \"args\": [\"--x\"]} // keep me\n  },\n  \"last\": 1.0\n}\n"
			if err := os.WriteFile(file, []byte(original), 0o640); err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(path, filepath.Base(path)) || path == "" {
				t.Fatalf("no default path for %s", h.name)
			}

			// stdio
			out, err := runConnectCmd(t, h.name, "--file", file, "--env", "MEMINI_EMBED_MODEL=m")
			if err != nil {
				t.Fatalf("connect: %v\n%s", err, out)
			}
			want := map[string]any{
				"command": self, "args": []any{"mcp"},
				"env": map[string]any{"MEMINI_EMBED_MODEL": "m", "MEMINI_SQLITE_PATH": filepath.Join(home, "db", "memini.db")},
			}
			maps.Copy(want, sh.stdio)
			if got := readJSONPath(t, file, sh.key, "memini"); !reflect.DeepEqual(got, want) {
				t.Errorf("stdio entry = %v\nwant %v", got, want)
			}
			afterAdd, _ := os.ReadFile(file)
			// Everything that was there is still there, in place.
			for _, keep := range []string{"// my settings\n{\n  \"theme\": \"dark\",", `"theirs": {"command": "other", "args": ["--x"]}, // keep me`, "\"last\": 1.0\n}\n"} {
				if !strings.Contains(string(afterAdd), keep) {
					t.Errorf("lost %q:\n%s", keep, afterAdd)
				}
			}
			if strings.Contains(string(afterAdd), "key-from-environment") {
				t.Errorf("the API key from the environment was written:\n%s", afterAdd)
			}
			if bak, _ := os.ReadFile(file + backupSuffix); string(bak) != original {
				t.Errorf("backup = %q, want the original", bak)
			}
			if info, _ := os.Stat(file); info.Mode().Perm() != 0o640 {
				t.Errorf("mode = %v, want the file's own 0640", info.Mode().Perm())
			}

			// Again: nothing changes, not even the backup.
			out, err = runConnectCmd(t, h.name, "--file", file, "--env", "MEMINI_EMBED_MODEL=m")
			if again, _ := os.ReadFile(file); err != nil || string(again) != string(afterAdd) || !strings.Contains(out, "nothing to do") {
				t.Errorf("second run: %v\n%s", err, out)
			}

			// HTTP
			out, err = runConnectCmd(t, h.name, "--file", file, "--url", "http://localhost:8080/mcp",
				"--api-key", "explicit-key", "--namespace", "team/app")
			if sh.httpURL == "" {
				if err == nil {
					t.Errorf("want --url refused for %s, got: %s", h.name, out)
				}
			} else {
				if err != nil {
					t.Fatalf("connect --url: %v\n%s", err, out)
				}
				want := map[string]any{
					sh.httpURL: "http://localhost:8080/mcp",
					"headers":  map[string]any{"Authorization": "Bearer explicit-key", "X-Memini-Namespace": "team/app"},
				}
				maps.Copy(want, sh.httpExtra)
				if got := readJSONPath(t, file, sh.key, "memini"); !reflect.DeepEqual(got, want) {
					t.Errorf("http entry = %v\nwant %v", got, want)
				}
				if strings.Contains(out, "explicit-key") {
					t.Errorf("the key was printed: %s", out)
				}
				if bak, _ := os.ReadFile(file + backupSuffix); string(bak) != string(afterAdd) {
					t.Error("the backup is not the version before this change")
				}
			}

			// Remove: the file is byte for byte what the user had.
			if out, err = runConnectCmd(t, h.name, "--file", file, "--remove"); err != nil {
				t.Fatalf("remove: %v\n%s", err, out)
			}
			if got, _ := os.ReadFile(file); string(got) != original {
				t.Errorf("after remove:\n%s\nwant the original:\n%s", got, original)
			}
			if out, err = runConnectCmd(t, h.name, "--file", file, "--remove"); err != nil || !strings.Contains(out, "nothing to remove") {
				t.Errorf("second remove: %v\n%s", err, out)
			}
		})
	}
}

func TestConnectCreatesAMissingFileAtTheDefaultLocation(t *testing.T) {
	home, project := connectEnvFor(t)

	out, err := runConnectCmd(t, "cursor", "--dry-run")
	if err != nil || !strings.Contains(out, "would add") {
		t.Fatalf("dry-run: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor")); err == nil {
		t.Fatal("--dry-run created the directory")
	}

	if out, err = runConnectCmd(t, "cursor"); err != nil {
		t.Fatalf("connect: %v\n%s", err, out)
	}
	userFile := filepath.Join(home, ".cursor", "mcp.json")
	data, err := os.ReadFile(userFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]map[string]map[string]any
	if err := json.Unmarshal(data, &doc); err != nil || doc["mcpServers"]["memini"]["command"] == nil {
		t.Errorf("new file is not plain JSON with the entry (%v):\n%s", err, data)
	}
	if info, _ := os.Stat(userFile); info.Mode().Perm() != 0o600 {
		t.Errorf("mode of a new file = %v, want 0600", info.Mode().Perm())
	}
	if _, err := os.Stat(userFile + backupSuffix); err == nil {
		t.Error("a backup was written for a file that did not exist")
	}

	if out, err = runConnectCmd(t, "cursor", "--scope", "project", "--name", "mem"); err != nil {
		t.Fatalf("connect --scope project: %v\n%s", err, out)
	}
	readJSONPath(t, filepath.Join(project, ".cursor", "mcp.json"), "mcpServers", "mem")
}

func TestConnectLeavesAFileItCannotParseUntouched(t *testing.T) {
	connectEnvFor(t)
	for name, body := range map[string]string{
		"truncated":         `{"mcpServers": {"a": {`,
		"not an object":     `["x"]`,
		"servers not a map": `{"mcpServers": 7}`,
		"yaml":              "mcpServers:\n  a: 1\n",
	} {
		file := filepath.Join(t.TempDir(), "c.json")
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"cursor", "--file", file}, {"cursor", "--file", file, "--remove"}} {
			out, err := runConnectCmd(t, args...)
			// Valid JSON of the wrong shape has nothing to remove; the file
			// is checked below either way.
			if err == nil && !strings.Contains(out, "nothing to remove") {
				t.Errorf("%s %v: accepted: %s", name, args, out)
			}
		}
		if got, _ := os.ReadFile(file); string(got) != body {
			t.Errorf("%s: the file was changed to %q", name, got)
		}
		if _, err := os.Stat(file + backupSuffix); err == nil {
			t.Errorf("%s: a backup was written though nothing changed", name)
		}
	}
}

func TestConnectEditsTheTargetOfASymlink(t *testing.T) {
	connectEnvFor(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	real := filepath.Join(dir, "dotfiles", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "mcp.json")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if out, err := runConnectCmd(t, "cursor", "--file", link); err != nil {
		t.Fatalf("connect: %v\n%s", err, out)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Error("the symlink was replaced by a file")
	}
	readJSONPath(t, real, "mcpServers", "memini")
}

func TestConnectFlagCombinations(t *testing.T) {
	connectEnvFor(t)
	file := filepath.Join(t.TempDir(), "c.json")
	for _, args := range [][]string{
		{"cursor", "--file", file, "--api-key", "k"},                        // a key without --url
		{"cursor", "--file", file, "--url", "http://x/mcp", "--env", "A=b"}, // env with --url
		{"cursor", "--file", file, "--env", "nope"},
		{"cursor", "--file", file, "--name", ""},
		{"nonesuch", "--file", file},
	} {
		if out, err := runConnectCmd(t, args...); err == nil {
			t.Errorf("%v accepted: %s", args, out)
		}
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("a rejected command wrote the file")
	}
	// Over stdio --namespace pins the namespace through the environment.
	if out, err := runConnectCmd(t, "cursor", "--file", file, "--namespace", "team/app"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	env := readJSONPath(t, file, "mcpServers", "memini", "env").(map[string]any)
	if env["MEMINI_NAMESPACE"] != "team/app" {
		t.Errorf("env = %v", env)
	}
}

// The entry must be able to open the store the shell uses: a store created
// under a non-default embedding model and width refuses any other.
func TestConnectAndServiceEntriesOpenTheShellsStore(t *testing.T) {
	home, _ := connectEnvFor(t)
	dbPath := filepath.Join(home, "db", "memini.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MEMINI_EMBED_MODEL", "fake-model")
	t.Setenv("MEMINI_EMBED_DIMS", "8")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	st, err := buildStore(context.Background(), cfg)
	if err != nil {
		t.Fatalf("creating the shell's store: %v", err)
	}
	_ = st.Close()

	file := filepath.Join(t.TempDir(), "mcp.json")
	out, err := runConnectCmd(t, "cursor", "--file", file)
	if err != nil {
		t.Fatalf("connect: %v\n%s", err, out)
	}
	if !strings.Contains(out, "MEMINI_API_KEY") || strings.Contains(out, "key-from-environment") {
		t.Errorf("want the uncarried MEMINI_API_KEY named, without its value: %s", out)
	}
	env := readJSONPath(t, file, "mcpServers", "memini", "env").(map[string]any)

	serviceDirPath := t.TempDir()
	if out, err = runService(t, "install", "--dir", serviceDirPath); err != nil {
		t.Fatalf("service install: %v\n%s", err, out)
	}
	t.Setenv("HOME", home)
	unit, _ := os.ReadFile(serviceFileIn(t, serviceDirPath))
	for _, want := range []string{dbPath, "fake-model", "MEMINI_EMBED_DIMS"} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("service file lacks %q:\n%s", want, unit)
		}
	}

	// Start from nothing but the entry's own environment, in another directory.
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "MEMINI_") {
			t.Setenv(k, "")
		}
	}
	for k, v := range env {
		t.Setenv(k, v.(string))
	}
	t.Chdir(t.TempDir())
	hostCfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	hostStore, err := buildStore(context.Background(), hostCfg)
	if err != nil {
		t.Fatalf("the written entry cannot open the store: %v", err)
	}
	_ = hostStore.Close()
}

func TestConnectFromAPostgresShellCarriesTheBackendButNotTheDSN(t *testing.T) {
	connectEnvFor(t)
	t.Setenv("MEMINI_SQLITE_PATH", "")
	t.Setenv("MEMINI_BACKEND", "postgres")
	t.Setenv("MEMINI_POSTGRES_DSN", "postgres://u:hunter2@db/memini")
	file := filepath.Join(t.TempDir(), "mcp.json")
	out, err := runConnectCmd(t, "cursor", "--file", file)
	if err != nil {
		t.Fatalf("connect: %v\n%s", err, out)
	}
	data, _ := os.ReadFile(file)
	env := readJSONPath(t, file, "mcpServers", "memini", "env").(map[string]any)
	if env["MEMINI_BACKEND"] != "postgres" || env["MEMINI_SQLITE_PATH"] != nil {
		t.Errorf("env = %v", env)
	}
	if strings.Contains(string(data)+out, "hunter2") {
		t.Errorf("the DSN was written or printed:\n%s\n%s", data, out)
	}
	if !strings.Contains(out, "MEMINI_POSTGRES_DSN") {
		t.Errorf("want MEMINI_POSTGRES_DSN named as not written: %s", out)
	}
}
