package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/eleboucher/memini/internal/config"
)

// The launchd label and the systemd unit name of the service file.
const (
	launchdLabel    = "dev.erwanleboucher.memini"
	systemdUnitName = "memini.service"

	kindLaunchd = "launchd"
	kindSystemd = "systemd"
)

var (
	serviceDir    string
	serviceDryRun bool
	serviceForce  bool
	serviceEnv    []string
)

var serviceCmd = &cobra.Command{
	Use:   "service",
	Short: "Write or remove a per-user service file that runs the server",
}

var serviceInstallCmd = &cobra.Command{
	Use:   "install",
	Short: "Write a launchd agent (macOS) or systemd user unit (Linux) that runs the server",
	Long: "Write a service file that runs this memini binary as the current user: a launchd " +
		"agent in ~/Library/LaunchAgents on macOS, a systemd user unit in ~/.config/systemd/user " +
		"on Linux. It only writes the file and prints the command that loads it; it never " +
		"loads, starts or enables anything.\n\n" +
		"With the SQLite backend the file pins MEMINI_SQLITE_PATH to the database this " +
		"command resolves now, as an absolute path, and carries MEMINI_EMBED_MODEL and " +
		"MEMINI_EMBED_DIMS when they are set, so the service opens the same database as your " +
		"shell whatever its working directory. With Postgres it carries the backend name but " +
		"not the DSN. No other setting is copied from the environment (an API key never " +
		"reaches the file on its own): the command lists the ones it left out, and --env " +
		"adds each one the service needs. The file is written with mode 0600.",
	Args: cobra.NoArgs,
	RunE: runServiceInstall,
}

var serviceUninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "Remove the service file written by `memini service install`",
	Long: "Remove the service file and print the command that stops and unloads the " +
		"service. It does not stop anything itself: if the service is loaded, run the " +
		"printed command first (--dry-run prints it without removing the file).",
	Args: cobra.NoArgs,
	RunE: runServiceUninstall,
}

func init() {
	for _, c := range []*cobra.Command{serviceInstallCmd, serviceUninstallCmd} {
		c.Flags().StringVar(&serviceDir, "dir", "",
			"directory of the service file (default: ~/Library/LaunchAgents on macOS, "+
				"$XDG_CONFIG_HOME/systemd/user or ~/.config/systemd/user on Linux)")
		c.Flags().BoolVar(&serviceDryRun, "dry-run", false, "print what would be done and change nothing")
	}
	serviceInstallCmd.Flags().StringArrayVar(&serviceEnv, "env", nil,
		"KEY=VALUE to set in the service's environment (repeatable), e.g. --env MEMINI_EMBED_BASE_URL=http://127.0.0.1:8081/v1")
	serviceInstallCmd.Flags().BoolVar(&serviceForce, "force", false,
		"replace an existing service file whose content differs")
	serviceCmd.AddCommand(serviceInstallCmd, serviceUninstallCmd)
	rootCmd.AddCommand(serviceCmd)
}

// serviceSpec is everything a service file is rendered from.
type serviceSpec struct {
	Binary string            // absolute path of the memini binary
	Env    map[string]string // the service's environment
	Home   string            // the user's home directory (launchd log path)
}

// serviceKind is the service manager of the given GOOS.
func serviceKind(goos string) (string, error) {
	switch goos {
	case "darwin":
		return kindLaunchd, nil
	case "linux":
		return kindSystemd, nil
	}
	return "", fmt.Errorf("memini service supports macOS (launchd) and Linux (systemd), not %s", goos)
}

// serviceFilePath is where the service file of the given kind lives. dir
// overrides the per-user default directory.
func serviceFilePath(kind, dir, home string) (string, error) {
	name := systemdUnitName
	if kind == kindLaunchd {
		name = launchdLabel + ".plist"
	}
	if dir != "" {
		return filepath.Join(dir, name), nil
	}
	if home == "" {
		return "", errors.New("no home directory to place the service file in; pass --dir")
	}
	if kind == kindLaunchd {
		return filepath.Join(home, "Library", "LaunchAgents", name), nil
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(base) {
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, kindSystemd, "user", name), nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func xmlText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// launchdPlist renders a per-user launchd agent. Keys per launchd.plist(5).
func launchdPlist(spec serviceSpec) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + launchdLabel + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlText(spec.Binary) + `</string>
	</array>
`)
	if len(spec.Env) > 0 {
		b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n")
		for _, k := range sortedKeys(spec.Env) {
			b.WriteString("\t\t<key>" + xmlText(k) + "</key>\n\t\t<string>" + xmlText(spec.Env[k]) + "</string>\n")
		}
		b.WriteString("\t</dict>\n")
	}
	b.WriteString(`	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>StandardErrorPath</key>
	<string>` + xmlText(launchdLogPath(spec.Home)) + `</string>
</dict>
</plist>
`)
	return b.String()
}

// launchdLogPath is where the agent's stderr (the server log) goes.
func launchdLogPath(home string) string {
	return filepath.Join(home, "Library", "Logs", "memini.log")
}

// systemdQuote writes s as one double-quoted word of a unit file value:
// C-style escapes for the quote and backslash, and %% for a literal percent
// (specifiers are expanded in both ExecStart= and Environment=).
func systemdQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`)
	return `"` + r.Replace(s) + `"`
}

// systemdUnit renders a systemd user unit. In ExecStart= a literal dollar sign
// is written $$; Environment= does no variable expansion.
func systemdUnit(spec serviceSpec) string {
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=memini memory service\n\n[Service]\n")
	b.WriteString("ExecStart=" + strings.ReplaceAll(systemdQuote(spec.Binary), "$", "$$") + "\n")
	for _, k := range sortedKeys(spec.Env) {
		b.WriteString("Environment=" + systemdQuote(k+"="+spec.Env[k]) + "\n")
	}
	b.WriteString("Restart=on-failure\n\n[Install]\nWantedBy=default.target\n")
	return b.String()
}

var envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// parseServiceEnv turns --env KEY=VALUE pairs into a map.
func parseServiceEnv(pairs []string) (map[string]string, error) {
	env := map[string]string{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || !envNameRE.MatchString(k) {
			return nil, fmt.Errorf("--env %q: want KEY=VALUE", p)
		}
		if strings.ContainsAny(v, "\n\r") {
			return nil, fmt.Errorf("--env %s: the value contains a line break", k)
		}
		env[k] = v
	}
	return env, nil
}

// pinStoreEnv adds to env what a process started outside this shell needs to
// open the same store as this shell does: the SQLite path as an absolute path,
// plus the embedding model and width when the environment sets them (a store
// refuses to open under another model or width). A service manager or an agent
// host starts the process with its own working directory and environment, so
// without these it could open, or fail to open, a different database. Values
// already in env win. For Postgres only the backend name is carried: the DSN
// usually holds a password and is never copied.
//
// It returns the names of the MEMINI_* variables set in this environment that
// were not carried, for the caller to list.
func pinStoreEnv(env map[string]string) ([]string, error) {
	_, pathSet := env["MEMINI_SQLITE_PATH"]
	_, backendSet := env["MEMINI_BACKEND"]
	if !pathSet && !backendSet {
		cfg, err := config.Load()
		if err != nil {
			return nil, err
		}
		if cfg.Backend == config.BackendSQLite {
			abs, err := filepath.Abs(cfg.SQLitePath)
			if err != nil {
				return nil, err
			}
			env["MEMINI_SQLITE_PATH"] = abs
		} else {
			env["MEMINI_BACKEND"] = string(cfg.Backend)
		}
	}
	for _, k := range []string{"MEMINI_EMBED_MODEL", "MEMINI_EMBED_DIMS"} {
		if v := os.Getenv(k); v != "" {
			if _, set := env[k]; !set {
				env[k] = v
			}
		}
	}
	var left []string
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if _, carried := env[k]; strings.HasPrefix(k, "MEMINI_") && v != "" && !carried {
			left = append(left, k)
		}
	}
	sort.Strings(left)
	return left, nil
}

// notCarriedNote tells the user which settings of this shell the written
// entry does not have.
func notCarriedNote(left []string) string {
	if len(left) == 0 {
		return ""
	}
	return "set in this shell but not written (pass --env NAME=VALUE for each one it needs): " +
		strings.Join(left, ", ") + "\n"
}

// serviceLoadHint is the command the user runs to load and start the service.
func serviceLoadHint(kind, path string) string {
	if kind == kindLaunchd {
		return "launchctl bootstrap gui/$(id -u) " + shellQuote(path)
	}
	return "systemctl --user daemon-reload && systemctl --user enable --now " + systemdUnitName +
		"\n  (to keep it running while you are logged out: loginctl enable-linger)"
}

// serviceUnloadHint is the command the user runs to stop and unload it.
func serviceUnloadHint(kind string) string {
	if kind == kindLaunchd {
		return "launchctl bootout gui/$(id -u)/" + launchdLabel
	}
	return "systemctl --user disable --now " + systemdUnitName
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func runServiceInstall(cmd *cobra.Command, _ []string) error {
	kind, err := serviceKind(runtime.GOOS)
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	path, err := serviceFilePath(kind, serviceDir, home)
	if err != nil {
		return err
	}
	env, err := parseServiceEnv(serviceEnv)
	if err != nil {
		return err
	}
	binary, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locating the memini binary: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(binary); err == nil {
		binary = resolved
	}
	left, err := pinStoreEnv(env)
	if err != nil {
		return err
	}
	spec := serviceSpec{Binary: binary, Env: env, Home: home}
	content := systemdUnit(spec)
	if kind == kindLaunchd {
		content = launchdPlist(spec)
	}

	out := cmd.OutOrStdout()
	existing, err := os.ReadFile(path)
	switch {
	case err == nil && string(existing) == content:
		fmt.Fprintf(out, "%s is already up to date\n", path) //nolint:errcheck
	case err == nil && !serviceForce:
		return fmt.Errorf("%s exists with different content; pass --force to replace it", path)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	case serviceDryRun:
		fmt.Fprintf(out, "would write %s:\n\n%s\n", path, content) //nolint:errcheck
	default:
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := writeFileAtomic(path, []byte(content), 0o600); err != nil {
			return err
		}
		fmt.Fprintf(out, "wrote %s\n", path) //nolint:errcheck
	}
	fmt.Fprint(out, notCarriedNote(left))                                                               //nolint:errcheck
	fmt.Fprintf(out, "nothing was loaded or started. To load it:\n  %s\n", serviceLoadHint(kind, path)) //nolint:errcheck
	if kind == kindLaunchd {
		fmt.Fprintf(out, "the server log goes to %s\n", launchdLogPath(home)) //nolint:errcheck
	}
	return nil
}

func runServiceUninstall(cmd *cobra.Command, _ []string) error {
	kind, err := serviceKind(runtime.GOOS)
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	path, err := serviceFilePath(kind, serviceDir, home)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(out, "%s does not exist; nothing to remove\n", path) //nolint:errcheck
		return nil
	} else if err != nil {
		return err
	}
	if serviceDryRun {
		fmt.Fprintf(out, "would remove %s\n", path) //nolint:errcheck
	} else {
		if err := os.Remove(path); err != nil {
			return err
		}
		fmt.Fprintf(out, "removed %s\n", path) //nolint:errcheck
	}
	fmt.Fprintf(out, "nothing was stopped. If the service is loaded, stop and unload it with:\n  %s\n", //nolint:errcheck
		serviceUnloadHint(kind))
	return nil
}

// writeFileAtomic writes data to a temporary file in path's directory and
// renames it over path, so a reader never sees a partial file.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // a no-op once renamed
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
