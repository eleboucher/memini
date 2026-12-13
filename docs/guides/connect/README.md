# Connect an agent host

Any host that speaks MCP can use memini. These pages give, per host, where its MCP configuration lives, the entry to put there, and the rule to add when the agent does not pick up memini's instructions by itself.

| Host           | `memini connect`              | Page                                   |
| -------------- | ----------------------------- | -------------------------------------- |
| Claude Desktop | `claude-desktop` (stdio only) | [claude-desktop.md](claude-desktop.md) |
| Claude Code    | `claude-code`                 | [claude-code.md](claude-code.md)       |
| VS Code        | `vscode`                      | [vscode.md](vscode.md)                 |
| Cursor         | `cursor`                      | [cursor.md](cursor.md)                 |
| Zed            | `zed`                         | [zed.md](zed.md)                       |
| Gemini CLI     | `gemini-cli`                  | [gemini-cli.md](gemini-cli.md)         |
| Cline          | `cline`                       | [cline.md](cline.md)                   |
| Roo Code       | `roo`                         | [roo.md](roo.md)                       |
| Goose          | by hand (YAML)                | [goose.md](goose.md)                   |
| Continue       | by hand (YAML)                | [continue.md](continue.md)             |

For Claude Code, Cursor, Codex, opencode and the other hosts that have a memini plugin, the plugin is the better integration: it adds automatic recall and capture on top of the MCP tools. See the [README](../../README.md#agent-plugin) and [`integrations/`](../../integrations/).

## Two ways to connect

**stdio (the default).** The host starts `memini mcp` itself and talks to it over standard input and output. Nothing has to be running beforehand. The entry holds the absolute path of the `memini` binary that ran the command, and pins `MEMINI_SQLITE_PATH` to the database that binary resolves at that moment, because a host starts the process from its own working directory with its own environment. `MEMINI_EMBED_MODEL` and `MEMINI_EMBED_DIMS` are carried too when your shell sets them, since a store only opens under the model and width it was created for. From a shell configured for Postgres the entry carries `MEMINI_BACKEND` but not the DSN. Every other `MEMINI_*` variable of your shell is named in the output and left out; pass the ones the server needs with `--env`, for example `--env MEMINI_EMBED_BASE_URL=http://127.0.0.1:8081/v1`.

**HTTP (`--url`).** The entry points at the `/mcp` endpoint of a server that is already running, for example one kept up by [`memini service install`](../solo-laptop.md#keep-it-running). Several hosts then share one server process.

A stdio entry in several hosts that are open at the same time means several memini processes on one SQLite file, each with its own background jobs, and SQLite lets one of them write at a time. One running server with `--url` in each host is the better arrangement.

## What the command does

```sh
memini connect <host> [--scope user|project] [--file PATH]
                      [--url URL [--api-key KEY]] [--namespace NS]
                      [--env KEY=VALUE]... [--name memini]
                      [--dry-run] [--remove]
```

- It changes one entry, `memini` (or `--name`), under the host's servers key. Every other byte of the file stays as it was: other servers, other settings, key order, indentation, and comments in the files that allow them.
- A file that does not parse is left untouched and the command fails with the reason.
- Before it changes an existing file it saves the current version next to it as `<file>.memini.bak`, with the same permissions. If that version held an API key, so does the backup: delete it once you no longer need it.
- The new file replaces the old one in a single rename, so the host never reads a half-written file. A symlinked config file is edited at its target.
- Running it twice with the same arguments changes nothing. `--remove` deletes the entry and nothing else.
- `--dry-run` prints the file it would change and the entry, and writes nothing.
- An API key is written only when you pass `--api-key`. `MEMINI_API_KEY` in the environment is never copied into a file. The key is stored in the host's file in plain text, so prefer the host's own way of referring to an environment variable where it has one (the host pages note it), and never commit a project-scope file that holds a key.

The full flag list is in the [CLI reference](../../reference/cli.md#memini-connect).

## Hosts not covered

Windsurf is not supported: its MCP documentation has moved and no longer states the file format, so there was nothing to check an entry against. If your host is not listed, it most likely accepts one of the shapes on these pages; the Cursor page shows the most common one.
