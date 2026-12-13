# memini + Codex

## Install the native plugin

```sh
codex plugin marketplace add eleboucher/memini
codex plugin add memini@memini
```

Run the local server first; the bundled MCP server targets `http://localhost:8080/mcp`.

```sh
memini
curl http://localhost:8080/healthz
```

Set authentication and optional static identity before starting Codex:

```sh
export MEMINI_API_KEY="..."
export MEMINI_NAMESPACE="my-project" # optional
export MEMINI_HOME="personal/me"      # optional
```

`MEMINI_API_KEY` is Codex's bearer variable. The legacy `MEMINI_TOKEN` alias is Claude-only because Codex accepts one `bearer_token_env_var`.

Installing does not trust plugin hooks. Open `/hooks`, review the Memini commands, and trust the current definition. Start a new thread after install so Codex discovers all eleven skills, the `memory_*` tools, and lifecycle hooks. Verify with `codex plugin list`, `codex mcp list`, `/hooks`, and a `memory_recall` call.

The plugin provides session briefing and compaction recovery, prompt/file/tool recall, local tool-event buffering, rolling `Stop` checkpoints, PreCompact episodic checkpoints, and skills for remember, recall, recap, forget, pin, handoff, status, namespace, capture, doctor, and backfill. Doctor and backfill require the local `memini` binary.

## Remote or custom server URL

Codex does not expand Claude-style `${VAR:-default}` expressions inside plugin MCP URLs. The bundled endpoint is therefore static. Disable the bundled server and register a project or user MCP server in `config.toml` using [`config.remote.toml`](config.remote.toml). This limitation is tracked in [openai/codex#2680](https://github.com/openai/codex/issues/2680).

```toml
[plugins.memini.mcp_servers.memini]
enabled = false
```

Then configure `[mcp_servers.memini]` with the desired URL and headers. [`config.stdio.toml`](config.stdio.toml) remains available when you prefer the local `memini mcp` process.

## Update

Refresh the marketplace, reinstall `memini@memini`, and start a new thread. Codex loads an installed plugin copy and thread-scoped skills/tools, so an existing thread is not a reliable activation check.

## Stable parity limits

Codex's `SessionEnd` hook runs during teardown with a 1-second default timeout (3 seconds at most) and always reports the reason `other`. The plugin registers it with the 3-second ceiling: local cleanup runs first, and the final digest is queued before it is sent, so one the host cuts off is delivered by the next session and the last `Stop` checkpoint stands in for it until then. Codex releases before July 2026 have no such event and ignore the entry. Codex also does not expose a stable main-session transcript contract: Memini does not parse Codex transcripts for automatic turn capture, legacy inline extraction, or auto-save nudges. Turn capture is available without the transcript as an opt-in: set `MEMINI_CODEX_CAPTURE_TURNS=1` in the environment Codex runs in, and each turn is stored from the hook payloads (the prompt from `UserPromptSubmit`, the reply from `Stop`'s `last_assistant_message`, paired by `turn_id`). Explicit memory writes, recall, tool buffering, Stop checkpoints, and PreCompact recovery remain active. Hooks stay fail-soft when Memini is unreachable.
