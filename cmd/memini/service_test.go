package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// serviceTestHomes holds one throwaway home per test.
var serviceTestHomes = map[string]string{}

// runService runs `memini service <args>` with a throwaway home, so a missing
// --dir can never reach the real LaunchAgents or systemd directory.
func runService(t *testing.T, args ...string) (string, error) {
	t.Helper()
	if serviceTestHomes[t.Name()] == "" {
		serviceTestHomes[t.Name()] = t.TempDir()
	}
	t.Setenv("HOME", serviceTestHomes[t.Name()])
	t.Setenv("XDG_CONFIG_HOME", "")
	serviceDir, serviceDryRun, serviceForce, serviceEnv = "", false, false, nil
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs(append([]string{"service"}, args...))
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
	})
	err := rootCmd.Execute()
	return out.String(), err
}

// awkward holds the characters each format treats specially.
const awkward = `/tmp/my dir/100% "q" $HOME <a&b> \x/memini`

func TestLaunchdPlistEscapesAndIsValid(t *testing.T) {
	plist := launchdPlist(serviceSpec{
		Binary: awkward,
		Env:    map[string]string{"MEMINI_SQLITE_PATH": awkward + ".db", "B": "2", "A": "1"},
		Home:   "/Users/someone",
	})
	for _, want := range []string{
		"<key>Label</key>\n\t<string>" + launchdLabel + "</string>",
		"<string>/tmp/my dir/100% &#34;q&#34; $HOME &lt;a&amp;b&gt; \\x/memini</string>",
		"<key>RunAtLoad</key>\n\t<true/>",
		"<key>KeepAlive</key>\n\t<true/>",
		"<string>/Users/someone/Library/Logs/memini.log</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist lacks %q:\n%s", want, plist)
		}
	}
	if a, b := strings.Index(plist, "<key>A</key>"), strings.Index(plist, "<key>B</key>"); a < 0 || a > b {
		t.Errorf("environment keys are not sorted:\n%s", plist)
	}
	if runtime.GOOS != "darwin" {
		return
	}
	// The system's own parser must accept it and read the values back intact.
	path := filepath.Join(t.TempDir(), "t.plist")
	if err := os.WriteFile(path, []byte(plist), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("plutil", "-lint", path).CombinedOutput(); err != nil {
		t.Fatalf("plutil -lint: %v: %s", err, out)
	}
	for key, want := range map[string]string{
		"ProgramArguments.0":                      awkward,
		"EnvironmentVariables.MEMINI_SQLITE_PATH": awkward + ".db",
	} {
		got, err := exec.Command("plutil", "-extract", key, "raw", "-o", "-", path).Output()
		if err != nil {
			t.Fatalf("plutil -extract %s: %v", key, err)
		}
		if strings.TrimSuffix(string(got), "\n") != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestSystemdUnitQuotesSpecifiersAndVariables(t *testing.T) {
	unit := systemdUnit(serviceSpec{
		Binary: awkward,
		Env:    map[string]string{"MEMINI_SQLITE_PATH": awkward + ".db", "A": "1"},
	})
	want := `[Unit]
Description=memini memory service

[Service]
ExecStart="/tmp/my dir/100%% \"q\" $$HOME <a&b> \\x/memini"
Environment="A=1"
Environment="MEMINI_SQLITE_PATH=/tmp/my dir/100%% \"q\" $HOME <a&b> \\x/memini.db"
Restart=on-failure

[Install]
WantedBy=default.target
`
	if unit != want {
		t.Errorf("unit:\n%s\nwant:\n%s", unit, want)
	}
}

func TestServiceFilePathPerKind(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	for _, c := range []struct{ kind, dir, want string }{
		{"launchd", "", "/h/Library/LaunchAgents/" + launchdLabel + ".plist"},
		{"systemd", "", "/h/.config/systemd/user/memini.service"},
		{"launchd", "/d", "/d/" + launchdLabel + ".plist"},
		{"systemd", "/d", "/d/memini.service"},
	} {
		got, err := serviceFilePath(c.kind, c.dir, "/h")
		if err != nil || got != c.want {
			t.Errorf("%s dir=%q: got %q, %v; want %q", c.kind, c.dir, got, err, c.want)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", "/x")
	if got, _ := serviceFilePath("systemd", "", "/h"); got != "/x/systemd/user/memini.service" {
		t.Errorf("XDG_CONFIG_HOME not honoured: %q", got)
	}
	if _, err := serviceFilePath("systemd", "", ""); err == nil {
		t.Error("no home and no --dir must be an error")
	}
	if _, err := serviceKind("windows"); err == nil {
		t.Error("an unsupported platform must be an error")
	}
}

func serviceFileIn(t *testing.T, dir string) string {
	t.Helper()
	kind, err := serviceKind(runtime.GOOS)
	if err != nil {
		t.Skip(err)
	}
	path, err := serviceFilePath(kind, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestServiceInstallWritesOnlyTheFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agents")
	path := serviceFileIn(t, dir)
	dbDir := t.TempDir()
	t.Chdir(dbDir)
	t.Setenv("MEMINI_SQLITE_PATH", "rel.db")
	// A key in the environment must not be copied into the file.
	t.Setenv("MEMINI_API_KEY", "sekrit-from-env")

	out, err := runService(t, "install", "--dir", dir, "--dry-run")
	if err != nil {
		t.Fatalf("dry-run: %v\n%s", err, out)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("--dry-run created the directory")
	}
	if !strings.Contains(out, "would write "+path) || !strings.Contains(out, "nothing was loaded") {
		t.Errorf("dry-run output: %s", out)
	}

	out, err = runService(t, "install", "--dir", dir, "--env", "MEMINI_EMBED_MODEL=m")
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	// The relative path is pinned as the absolute path it resolves to now.
	abs, _ := filepath.Abs("rel.db")
	for _, want := range []string{abs, "MEMINI_EMBED_MODEL"} {
		if !strings.Contains(body, want) {
			t.Errorf("service file lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "sekrit-from-env") || strings.Contains(body, "MEMINI_API_KEY") {
		t.Errorf("the API key from the environment reached the file:\n%s", body)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("want only the service file in %s, got %v", dir, entries)
	}

	// Same request again: no change, no error.
	out, err = runService(t, "install", "--dir", dir, "--env", "MEMINI_EMBED_MODEL=m")
	if err != nil || !strings.Contains(out, "already up to date") {
		t.Errorf("second install: %v\n%s", err, out)
	}
	// A different request does not replace the file without --force.
	if out, err = runService(t, "install", "--dir", dir); err == nil {
		t.Errorf("want a refusal to replace a differing file, got: %s", out)
	}
	if again, _ := os.ReadFile(path); string(again) != body {
		t.Error("the refused install changed the file")
	}
	if _, err = runService(t, "install", "--dir", dir, "--force"); err != nil {
		t.Errorf("--force: %v", err)
	}
	if again, _ := os.ReadFile(path); strings.Contains(string(again), "MEMINI_EMBED_MODEL") {
		t.Error("--force did not replace the file")
	}
}

func TestServiceInstallRejectsBadEnv(t *testing.T) {
	dir := t.TempDir()
	serviceFileIn(t, dir)
	for _, bad := range []string{"NOVALUE", "1X=y", "A B=c", "K=line\nbreak"} {
		if out, err := runService(t, "install", "--dir", dir, "--env", bad); err == nil {
			t.Errorf("--env %q accepted: %s", bad, out)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("a rejected install wrote %v", entries)
	}
}

func TestServiceUninstallRemovesOnlyTheFile(t *testing.T) {
	dir := t.TempDir()
	path := serviceFileIn(t, dir)
	t.Setenv("MEMINI_SQLITE_PATH", filepath.Join(t.TempDir(), "m.db"))
	other := filepath.Join(dir, "someone-elses.plist")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if out, err := runService(t, "uninstall", "--dir", dir); err != nil || !strings.Contains(out, "nothing to remove") {
		t.Errorf("uninstall with no file: %v\n%s", err, out)
	}
	if _, err := runService(t, "install", "--dir", dir); err != nil {
		t.Fatal(err)
	}
	out, err := runService(t, "uninstall", "--dir", dir, "--dry-run")
	if err != nil || !strings.Contains(out, "would remove "+path) {
		t.Errorf("dry-run: %v\n%s", err, out)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("--dry-run removed the file")
	}
	out, err = runService(t, "uninstall", "--dir", dir)
	if err != nil || !strings.Contains(out, "removed "+path) || !strings.Contains(out, "nothing was stopped") {
		t.Errorf("uninstall: %v\n%s", err, out)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the service file is still there")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("uninstall removed a file it did not write")
	}
}
