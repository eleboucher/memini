package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/jsonedit"
)

const (
	scopeUser    = "user"
	scopeProject = "project"

	keyMCPServers = "mcpServers"
	keyType       = "type"
)

// connectHost describes where one agent host keeps its MCP servers and the
// shape of an entry. Every path and field name here is taken from the host's
// own documentation; see docs/guides/connect/.
type connectHost struct {
	name  string
	title string
	// key is the top-level object holding the servers.
	key string
	// userFile is the per-user config file, "" when the host documents none
	// for this platform.
	userFile func(goos, home string) string
	// projectFile is the per-project config file, relative to the project
	// directory. "" when the host has none.
	projectFile string
	// stdio and http build the entry. http is nil when the host's config file
	// does not take a remote server.
	stdio func(command string, args []string, env map[string]string) map[string]any
	http  func(url string, headers map[string]string) map[string]any
}

func stdioEntry(extra map[string]any) func(string, []string, map[string]string) map[string]any {
	return func(command string, args []string, env map[string]string) map[string]any {
		e := map[string]any{"command": command, "args": args}
		if len(env) > 0 {
			e["env"] = env
		}
		maps.Copy(e, extra)
		return e
	}
}

func httpEntry(urlKey string, extra map[string]any) func(string, map[string]string) map[string]any {
	return func(url string, headers map[string]string) map[string]any {
		e := map[string]any{urlKey: url}
		if len(headers) > 0 {
			e["headers"] = headers
		}
		maps.Copy(e, extra)
		return e
	}
}

func homeFile(parts ...string) func(string, string) string {
	return func(_, home string) string { return filepath.Join(append([]string{home}, parts...)...) }
}

var connectHosts = []connectHost{
	{
		name: "claude-desktop", title: "Claude Desktop", key: keyMCPServers,
		userFile: func(goos, home string) string {
			switch goos {
			case "darwin":
				return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
			case "windows":
				if appData := os.Getenv("APPDATA"); appData != "" {
					return filepath.Join(appData, "Claude", "claude_desktop_config.json")
				}
				return ""
			}
			return filepath.Join(home, ".config", "Claude", "claude_desktop_config.json")
		},
		stdio: stdioEntry(nil),
	},
	{
		name: "claude-code", title: "Claude Code", key: keyMCPServers,
		userFile: homeFile(".claude.json"), projectFile: ".mcp.json",
		stdio: stdioEntry(map[string]any{keyType: "stdio"}),
		http:  httpEntry("url", map[string]any{keyType: "http"}),
	},
	{
		name: "vscode", title: "VS Code", key: keyMCPServers,
		userFile: func(_, home string) string {
			if dir := os.Getenv("COPILOT_HOME"); dir != "" {
				return filepath.Join(dir, "mcp-config.json")
			}
			return filepath.Join(home, ".copilot", "mcp-config.json")
		},
		projectFile: ".mcp.json",
		// "tools": ["*"] is in every example of the portable format.
		stdio: stdioEntry(map[string]any{keyType: "stdio", "tools": []string{"*"}}),
		http:  httpEntry("url", map[string]any{keyType: "http", "tools": []string{"*"}}),
	},
	{
		name: "cursor", title: "Cursor", key: keyMCPServers,
		userFile: homeFile(".cursor", "mcp.json"), projectFile: filepath.Join(".cursor", "mcp.json"),
		stdio: stdioEntry(nil),
		http:  httpEntry("url", nil),
	},
	{
		name: "zed", title: "Zed", key: "context_servers",
		userFile: func(goos, home string) string {
			if goos == "windows" {
				return ""
			}
			return filepath.Join(home, ".config", "zed", "settings.json")
		},
		projectFile: filepath.Join(".zed", "settings.json"),
		stdio:       stdioEntry(nil),
		http:        httpEntry("url", nil),
	},
	{
		name: "gemini-cli", title: "Gemini CLI", key: keyMCPServers,
		userFile: homeFile(".gemini", "settings.json"), projectFile: filepath.Join(".gemini", "settings.json"),
		stdio: stdioEntry(nil),
		http:  httpEntry("httpUrl", nil),
	},
	{
		name: "cline", title: "Cline", key: keyMCPServers,
		userFile: func(_, home string) string {
			if p := os.Getenv("CLINE_MCP_SETTINGS_PATH"); p != "" {
				return p
			}
			return filepath.Join(home, ".cline", "data", "settings", "cline_mcp_settings.json")
		},
		stdio: stdioEntry(nil),
		http:  httpEntry("url", map[string]any{keyType: "streamableHttp"}),
	},
	{
		name: "roo", title: "Roo Code", key: keyMCPServers,
		projectFile: filepath.Join(".roo", "mcp.json"),
		stdio:       stdioEntry(nil),
		http:        httpEntry("url", map[string]any{keyType: "streamable-http"}),
	},
}

func connectHostNames() []string {
	names := make([]string, 0, len(connectHosts))
	for _, h := range connectHosts {
		names = append(names, h.name)
	}
	sort.Strings(names)
	return names
}

var (
	connectScope     string
	connectFile      string
	connectURL       string
	connectAPIKey    string
	connectNamespace string
	connectName      string
	connectEnv       []string
	connectDryRun    bool
	connectRemove    bool
)

var connectCmd = &cobra.Command{
	Use:   "connect <host>",
	Short: "Add memini to an agent host's MCP configuration file",
	Long: "Write (or with --remove, delete) the memini entry in an agent host's MCP " +
		"configuration file. Hosts: " + strings.Join(connectHostNames(), ", ") + ".\n\n" +
		"By default the entry starts this binary over stdio (`memini mcp`) and pins " +
		"MEMINI_SQLITE_PATH to the database this command resolves now (plus MEMINI_EMBED_MODEL " +
		"and MEMINI_EMBED_DIMS when set), so the host opens the same database as your shell; " +
		"other settings are listed, not copied, and --env adds them. With --url the entry points at a running server's /mcp " +
		"endpoint instead. An API key is written only when you pass --api-key; it is never " +
		"taken from the environment.\n\n" +
		"Only the one entry changes: the rest of the file, including key order, formatting and " +
		"comments, is kept byte for byte. A file that does not parse is left untouched. Before " +
		"an existing file is changed, a copy is saved next to it as <file>.memini.bak. " +
		"Running the command again with the same arguments changes nothing.",
	Args:      cobra.ExactArgs(1),
	ValidArgs: connectHostNames(),
	RunE:      runConnect,
}

func init() {
	f := connectCmd.Flags()
	f.StringVar(&connectScope, "scope", "",
		"user (the host's per-user file) or project (its file in the current directory); "+
			"default user, or project for a host with no per-user file")
	f.StringVar(&connectFile, "file", "", "edit this file instead of the host's default location")
	f.StringVar(&connectURL, "url", "",
		"connect over HTTP to a running server's MCP endpoint, e.g. https://memini.example.com/mcp "+
			"or http://localhost:8080/mcp (default: a local memini over stdio)")
	f.StringVar(&connectAPIKey, "api-key", "",
		"with --url: write this API key into the entry as an Authorization header (stored in the file in plain text)")
	f.StringVar(&connectNamespace, "namespace", "",
		"pin the namespace: an "+config.DefaultNamespaceHeader+" header with --url, MEMINI_NAMESPACE over stdio")
	f.StringVar(&connectName, "name", "memini", "name of the entry")
	f.StringArrayVar(&connectEnv, "env", nil,
		"stdio only: KEY=VALUE to set in the server's environment (repeatable)")
	f.BoolVar(&connectDryRun, "dry-run", false, "print the change and write nothing")
	f.BoolVar(&connectRemove, "remove", false, "remove the entry instead of writing it")
	rootCmd.AddCommand(connectCmd)
}

func findConnectHost(name string) (connectHost, error) {
	for _, h := range connectHosts {
		if h.name == name {
			return h, nil
		}
	}
	return connectHost{}, fmt.Errorf("unknown host %q (want one of %s)", name, strings.Join(connectHostNames(), ", "))
}

// connectTarget resolves the file to edit.
func connectTarget(h connectHost, scope, file, goos, home string) (string, error) {
	if file != "" {
		return file, nil
	}
	if scope == "" {
		scope = scopeUser
		if h.userFile == nil {
			scope = scopeProject
		}
	}
	switch scope {
	case scopeUser:
		if h.userFile == nil {
			return "", fmt.Errorf("%s documents no per-user MCP file that can be edited here; "+
				"use --scope project, or --file with the path its settings screen opens", h.title)
		}
		if home == "" {
			return "", errors.New("no home directory; pass --file")
		}
		p := h.userFile(goos, home)
		if p == "" {
			return "", fmt.Errorf("%s's per-user file location on %s is not known; pass --file", h.title, goos)
		}
		return p, nil
	case scopeProject:
		if h.projectFile == "" {
			return "", fmt.Errorf("%s has no per-project MCP file; use --scope user", h.title)
		}
		return h.projectFile, nil
	}
	return "", fmt.Errorf("--scope %q: want user or project", scope)
}

// connectEntry builds the entry the flags ask for, and names the MEMINI_*
// variables of this shell a stdio entry does not carry.
func connectEntry(h connectHost) (map[string]any, []string, error) {
	if connectURL != "" {
		if h.http == nil {
			return nil, nil, fmt.Errorf("%s's configuration file takes local (stdio) servers only; "+
				"run without --url, or add the remote server in the app", h.title)
		}
		if len(connectEnv) > 0 {
			return nil, nil, errors.New("--env applies to stdio only; a remote server has its own environment")
		}
		headers := map[string]string{}
		if connectAPIKey != "" {
			headers["Authorization"] = "Bearer " + connectAPIKey
		}
		if connectNamespace != "" {
			headers[config.DefaultNamespaceHeader] = connectNamespace
		}
		return h.http(connectURL, headers), nil, nil
	}
	if connectAPIKey != "" {
		return nil, nil, errors.New("--api-key applies with --url; over stdio the server opens the local store directly")
	}
	env, err := parseServiceEnv(connectEnv)
	if err != nil {
		return nil, nil, err
	}
	if connectNamespace != "" {
		env["MEMINI_NAMESPACE"] = connectNamespace
	}
	left, err := pinStoreEnv(env)
	if err != nil {
		return nil, nil, err
	}
	binary, err := os.Executable()
	if err != nil {
		return nil, nil, fmt.Errorf("locating the memini binary: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(binary); err == nil {
		binary = resolved
	}
	return h.stdio(binary, []string{"mcp"}, env), left, nil
}

// redactEntry returns the entry as indented JSON with any Authorization
// header masked, for printing.
func redactEntry(entry map[string]any) string {
	shown := entry
	if headers, ok := entry["headers"].(map[string]string); ok && headers["Authorization"] != "" {
		masked := maps.Clone(headers)
		masked["Authorization"] = "Bearer <the key you passed>"
		shown = maps.Clone(entry)
		shown["headers"] = masked
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(shown)
	return strings.TrimSuffix(buf.String(), "\n")
}

func runConnect(cmd *cobra.Command, args []string) error {
	h, err := findConnectHost(args[0])
	if err != nil {
		return err
	}
	if connectName == "" {
		return errors.New("--name must not be empty")
	}
	home, _ := os.UserHomeDir()
	path, err := connectTarget(h, connectScope, connectFile, runtime.GOOS, home)
	if err != nil {
		return err
	}
	// Edit the file a symlink points at, not the link.
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}

	mode := os.FileMode(0o600)
	src, err := os.ReadFile(path)
	switch {
	case err == nil:
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
	case errors.Is(err, fs.ErrNotExist):
		src = nil
	default:
		return err
	}
	exists := err == nil
	refuse := func(err error) error {
		return fmt.Errorf("%s was left untouched: it does not parse as JSON (%w). Fix it, or add the entry by hand", path, err)
	}

	out := cmd.OutOrStdout()
	if connectRemove {
		edited, found, err := jsonedit.Delete(src, h.key, connectName)
		if err != nil {
			return refuse(err)
		}
		if !found {
			fmt.Fprintf(out, "%s has no %q entry; nothing to remove\n", path, connectName) //nolint:errcheck
			return nil
		}
		if connectDryRun {
			fmt.Fprintf(out, "would remove the %q entry from %s\n", connectName, path) //nolint:errcheck
			return nil
		}
		if err := writeConfigWithBackup(path, src, edited, mode); err != nil {
			return err
		}
		fmt.Fprintf(out, "removed the %q entry from %s (previous version: %s)\n", connectName, path, path+backupSuffix) //nolint:errcheck
		return nil
	}

	entry, left, err := connectEntry(h)
	if err != nil {
		return err
	}
	found := false
	if len(bytes.TrimSpace(src)) > 0 {
		if _, found, err = jsonedit.Get(src, h.key, connectName); err != nil {
			return refuse(err)
		}
	}
	edited, err := jsonedit.Set(src, entry, h.key, connectName)
	if err != nil {
		return refuse(err)
	}
	if found && bytes.Equal(edited, src) {
		fmt.Fprintf(out, "%s already has this %q entry; nothing to do\n", path, connectName) //nolint:errcheck
		return nil
	}
	verb, done := "add", "added"
	if found {
		verb, done = "replace", "replaced"
	}
	if connectDryRun {
		fmt.Fprintf(out, "would %s the %q entry under %q in %s:\n\n%s\n", verb, connectName, h.key, path, redactEntry(entry)) //nolint:errcheck
		fmt.Fprint(out, notCarriedNote(left))                                                                                 //nolint:errcheck
		return nil
	}
	if !exists {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
	}
	if err := writeConfigWithBackup(path, src, edited, mode); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s: %s the %q entry under %q:\n\n%s\n", path, done, connectName, h.key, redactEntry(entry)) //nolint:errcheck
	fmt.Fprint(out, notCarriedNote(left))                                                                         //nolint:errcheck
	if exists {
		fmt.Fprintf(out, "previous version: %s\n", path+backupSuffix) //nolint:errcheck
	}
	fmt.Fprintf(out, "restart %s (or reload its MCP servers) to pick it up\n", h.title) //nolint:errcheck
	return nil
}

const backupSuffix = ".memini.bak"

// writeConfigWithBackup saves the file's current content next to it (when
// there is any) and then replaces the file atomically.
func writeConfigWithBackup(path string, old, edited []byte, mode os.FileMode) error {
	if old != nil {
		if err := writeFileAtomic(path+backupSuffix, old, mode); err != nil {
			return fmt.Errorf("saving a backup: %w", err)
		}
	}
	return writeFileAtomic(path, edited, mode)
}
