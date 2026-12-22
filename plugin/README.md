# memini plugin

A Claude Code / Codex / Cursor / opencode plugin that wires the [memini](../) memory service into the agent's lifecycle. It captures what the agent does, surfaces prior context at session start, and ships skills that teach the agent _when_ to use the memory tools.

## What it does

| Hook event           | What memini does                                                                                                                                                                                   |
| -------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `SessionStart`       | Searches prior context, writes a short block to the agent's input                                                                                                                                  |
| `UserPromptSubmit`   | Recalls memories relevant to what the user just asked (the prompt is the query) and injects the top hits                                                                                           |
| `SubagentStart`      | Claude Code only: gives each subagent a short briefing (pinned memories, facts, how-tos; about 250 tokens), which it otherwise starts without                                                      |
| `PreToolUse`         | Before Edit/MultiEdit/Write/Read/Glob/Grep, surfaces related memories                                                                                                                              |
| `PostToolUse`        | Buffers state-changing tool calls locally (no network, no per-call memory)                                                                                                                         |
| `PostToolUseFailure` | Claude Code only: buffers a shell command that failed, so the digest can mark it `(failed)`. No network, no output                                                                                 |
| `CwdChanged`         | Claude Code only: when a shell command moves the session into another project, refreshes the cached namespace and settings in the background. No output                                            |
| `Stop`               | Distills the buffer into a working-tier checkpoint, captures the last turn as episodic memory, scrapes legacy inline `<memory>` blocks (back-compat), and periodically nudges an auto-save (below) |
| `PreCompact`         | Before context compaction, distills the buffer into an episodic emergency checkpoint (Claude Code only)                                                                                            |
| `SessionEnd`         | Distills the buffer into one durable episodic **session digest**                                                                                                                                   |

The table describes the full Claude lifecycle. Codex uses the same shared scripts for its documented events, with a `SessionEnd` the host cuts off after 3 seconds, and omits all transcript-dependent behavior; see [Codex CLI](#codex-cli) for the stable differences. Cursor wires six of them in its native hook format (no `preToolUse`: file recall runs from `postToolUse`, and there is no per-prompt recall) and shares Codex's transcript-related limitations; see [Cursor](#cursor).

### Auto-save (Stop)

Agents forget to save. So the `Stop` hook counts the conversation's user messages (from the transcript) and, at most once every `MEMINI_AUTO_SAVE_INTERVAL` (default 10), **blocks the stop once** with a short instruction: review the conversation for durable decisions/facts/preferences and persist each via the `memory_remember` MCP tool. The agent saves, then stops normally (the next `Stop` carries `stop_hook_active` and passes through — no loop).

The nudge is **event-aware** — it interrupts only when there is likely something to save:

- **Already saving?** If the transcript shows any `memory_remember` / `memory_update` call since the counter last reset — including a subagent's — the nudge is **suppressed** and the counter re-baselines. A session keeping its memory current is never interrupted.
- **Trivial window?** If fewer than `MEMINI_AUTO_SAVE_MIN_EVENTS` (default 3) state-changing tool calls were buffered since that reset, the nudge is **deferred** — the counter keeps growing, not resetting — until the interval **doubles** (2×), at which point it fires a discussion-variant nudge (there may be decisions or preferences worth saving even with no tool activity).
- **Real activity?** When it fires after real work, the nudge **names the actual files edited and commands run** in that window as anchors, so the agent knows what to look back over.

It still nudges at most once per interval even if the agent saves nothing, and never blocks when the transcript is unreadable. On by default; set `MEMINI_AUTO_SAVE=0` to disable, or `MEMINI_AUTO_SAVE_MIN_EVENTS=0` to drop the activity gate and nudge on the message interval alone. Codex sends no transcript path, and Cursor's stop follow-up would auto-submit the nudge as a user message, so the nudge stays Claude-only.

### Session capture: buffer → digest

Rather than POSTing a memory per tool call (noisy — recall ends up full of thin fragments), `PostToolUse` appends one JSON line per state-changing call to a local buffer at `${XDG_CACHE_HOME:-~/.cache}/memini/sessions/<session_id>.jsonl`. At `SessionEnd` the buffer is distilled into a **single** dense, searchable episodic memory — files edited (with counts), commands run, event count. The buffer and the other per-session files are deleted before that request is sent, because the host gives `SessionEnd` only a second or two and kills the hook after that; when the digest is cut off, it stays in the [retry queue](#writes-that-fail-while-the-server-is-unreachable) and the next session delivers it. `Stop` writes the same digest as a 24h working-tier checkpoint without deleting the buffer. `SessionStart` also sweeps away buffers older than 7 days left behind by crashed sessions. Net effect: zero network traffic on the hot path and one dense memory per session instead of dozens.

### Automatic memory capture (Stop)

On Claude Code the `Stop` event runs two hooks. The synchronous one only decides the auto-save nudge above and writes nothing to the server. The other is declared `async`, so the agent does not wait for it: it writes the checkpoint, the turn capture and legacy `<memory>` blocks, and delivers the [retry queue](#writes-that-fail-while-the-server-is-unreachable). It hands its payload to a detached copy of itself and exits at once, because Claude Code kills async hooks still running when a non-interactive (`claude -p`) session ends; the detached process is bounded by the request timeout (`MEMINI_TIMEOUT_MS`) per write. Codex and Cursor have no async hooks here and keep one hook that does both in order.

Two layers run at every `Stop`, both **on by default** so the plugin produces real memories out of the box — not just session digests:

- **Turn capture** (`MEMINI_CAPTURE_TURNS`): the last user→assistant turn is stored as an **episodic** memory (deduped on the assistant message id), the same automatic per-turn recall layer the opencode plugin gets from `session.idle`. Set to `0` to disable. The shared `capture` switch (`MEMINI_CAPTURE`) also turns it off, and `min_capture_chars` skips turns whose user message is too short.
- **Memory directive** (`MEMINI_INLINE_EXTRACT`): `SessionStart` injects a short directive asking the agent to persist durable facts via the `memory_remember` MCP tool (tier `semantic`) instead of printing them into its reply. After a context **compaction**, `SessionStart` re-fires and appends a short **recovery note** to that directive, prompting the agent to flush any durable fact it learned before the compaction — which may have scrolled out of the rebuilt context — but never saved. The note rides this same switch. `Stop` still scans transcripts for legacy `<memory>` blocks and persists those too, as a back-compat fallback for sessions started under the old directive. Model-curated, so it stays low-noise. Set to `0` to disable both.

Plus 11 skills (`remember`, `recall`, `recap`, `forget`, `pin`, `handoff`, `status`, `namespace`, `capture`, `doctor`, `backfill`) the agent invokes directly.

### Capture controls

#### `<private>` spans

Text wrapped in `<private>…</private>` is removed before the plugin stores or sends anything: the captured turn (both the user message and the reply), the `Stop` checkpoint, the `PreCompact` and `SessionEnd` digests, buffered shell commands, legacy `<memory>` blocks, and the per-prompt recall query. It applies on Claude Code, Codex and Cursor.

```text
deploy to staging with <private>token abc123</private> and tell me when it is up
```

The rules err on the side of removing too much:

- an opening tag with no closing tag removes everything after it;
- nested spans are removed as a whole, including text between an inner and the outer closing tag;
- a closing tag with no opening tag removes only the tag;
- the tag name is case-insensitive and may carry attributes;
- a user message that is private in full skips the whole turn capture, reply included.

What it does not cover: the model still reads the text (the tags only affect what the plugin captures), a reply that repeats private text outside the tags is captured as written, and a memory the agent saves itself through `memory_remember` is not filtered by the plugin. The function is `stripPrivate` in `@memini/client`; the pi, OpenClaw, opencode, Hermes and Open WebUI integrations apply the same rule to what they send on their own, pinned by `packages/memini-client/test/fixtures/private-vectors.json`.

#### Pausing capture

`/memini:capture pause` stops automatic capture; `/memini:capture resume` turns it back on; `/memini:capture` alone shows the state. While paused the hooks store nothing on their own: no turn capture, no `Stop` or `PreCompact` checkpoint, no session digest, no tool-event buffering (so the paused stretch never appears in a later digest), and no auto-save nudge. Recall and the session briefing keep working.

| Scope             | Command                        | Lasts until                                                                                                                                                                    |
| ----------------- | ------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Project (default) | `capture pause`                | `capture resume`. Applies to every session in the project on this machine. The project is the git remote when there is one, else the git toplevel, else the directory          |
| Session           | `capture pause --session <id>` | the session ends, or `capture resume --session <id>`. Claude Code only: the skill gets the id from `${CLAUDE_SESSION_ID}`; Codex and Cursor do not give a skill its session id |

The pause is a flag file under `${XDG_CACHE_HOME:-~/.cache}/memini/capture-paused/` (`project-<hash>` or `session-<id>`); deleting the file resumes capture. It is local to the machine and unknown to the server, so other clients and the MCP tools are not affected: an explicit `memory_remember` is still stored (the skill tells the agent not to save on its own while paused). A session that ends while paused writes no digest. Legacy `<memory>` blocks printed during a pause are still picked up by the first `Stop` after a resume, because that scan rereads the whole transcript.

#### Writes that fail while the server is unreachable

A capture write that gets no answer (network error, timeout) or a 5xx is kept on disk and sent again later, instead of being dropped. A 4xx is not retried.

|            |                                                                                                                                                                                             |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Queued     | turn captures, legacy `<memory>` blocks, the `PreCompact` checkpoint, the `SessionEnd` digest and its supersede                                                                             |
| Not queued | the `Stop` checkpoint (the next `Stop` rewrites it), injection telemetry, anything while the session has no server handshake at all (the namespace would be a guess)                        |
| Where      | `${XDG_CACHE_HOME:-~/.cache}/memini/retry-queue/`, one JSON file per write, mode 0600. Each holds the server URL, namespace, request path and body. The API key is never written there      |
| Limits     | 200 writes and 1 MiB in total, oldest dropped first; one write over 256 KiB is not queued; entries older than 7 days are dropped                                                            |
| Sent again | at the next `SessionStart` (up to 2 s) or `Stop` (up to 3 s) that has already had an answer from the server, oldest first, 20 per hook at most. Never from the per-prompt or per-tool hooks |
| Clear it   | `rm -r ~/.cache/memini/retry-queue`                                                                                                                                                         |

Details:

- What is queued has already had `<private>` spans removed.
- A delivered write carries the time it was first attempted as `valid_from`; `created_at` is the delivery time, because the API has no field to backdate it. A server too old for `valid_from` gets the write without it.
- Entries are only sent to the server URL they were queued for, and with the key the delivering session has. A 401, 403, 408 or 429 at delivery leaves the queue as it is.
- The `SessionEnd` digest is written to the queue before its request and removed when the server answers, so when the host kills the hook mid-request (Claude Code gives `SessionEnd` 1.5 s) the next session delivers the digest.
- When the live handshake fails at `Stop`, `PreCompact` or `SessionEnd` but a handshake from the last hour is cached, its namespace is used and the write goes straight to the queue without waiting on the dead server.
- Two sessions may flush at once: an entry is claimed by an atomic rename and sent by one of them. A claim left by a killed hook is returned to the queue after 10 minutes.
- A turn capture has no id, so a request that timed out after the server had stored it is stored a second time when the queue is delivered.

### Turning session digests off (`MEMINI_SESSION_DIGEST=0`)

Session digests are **activity records**, not knowledge: "edited `auth.go` (3), ran `go test ./...`". They answer "what was I doing in this repo last week", which is genuinely useful to some people and pure noise to others. If you want memini to hold only durable facts, every session otherwise adds a memory that will never answer a question and quietly dilutes recall.

```sh
export MEMINI_SESSION_DIGEST=0
```

That switches off all four write sites at once, since they are the same distilled buffer: the `SessionEnd` episodic digest, the `Stop` working-tier checkpoint, the `PreCompact` rescue copy, and the `PostToolUse` buffering that feeds them (with digests off, nothing would ever read the buffer, so the hot-path write is skipped too).

It is deliberately separate from the knobs it is easy to confuse it with:

| Knob                       | What it controls                                                                                                           |
| -------------------------- | -------------------------------------------------------------------------------------------------------------------------- |
| `MEMINI_SESSION_DIGEST`    | Activity records: what you edited and ran                                                                                  |
| `MEMINI_CAPTURE_TURNS`     | Each user→assistant turn, stored as episodic memory                                                                        |
| `MEMINI_CAPTURE`           | Master capture switch (wire name `capture`, default on): `0` stops per-turn capture even when `MEMINI_CAPTURE_TURNS` is on |
| `MEMINI_MIN_CAPTURE_CHARS` | Skips turn capture when the user message is shorter than this many characters (default `0`)                                |
| `MEMINI_INLINE_EXTRACT`    | The directive asking the agent to save durable facts itself                                                                |

Turning digests off leaves the others alone, so the agent keeps saving decisions and conventions through `memory_remember`. `/memini:status` shows each of them with its current value.

## Slash commands

Each of these is a plugin skill; Claude Code exposes plugin skills as `/memini:<name>`, and the agent can also invoke them on its own.

| Command             | What it does                                                                        |
| ------------------- | ----------------------------------------------------------------------------------- |
| `/memini:status`    | Effective settings, resolved namespace **with provenance**, read set, server health |
| `/memini:namespace` | Show, set, or clear the server-side namespace **pin** for this project              |
| `/memini:remember`  | Save a fact (drives `memory_remember`)                                              |
| `/memini:recall`    | Search memory (drives `memory_recall`)                                              |
| `/memini:pin`       | Pin a memory so it surfaces in every briefing                                       |
| `/memini:handoff`   | Save, list, or resume the fresh-session prompt for this project                     |
| `/memini:forget`    | Delete a memory (confirms first)                                                    |
| `/memini:capture`   | Pause or resume automatic capture for this project or session                       |
| `/memini:doctor`    | Store-level diagnostics — **needs the `memini` binary**                             |
| `/memini:backfill`  | Import past sessions — **needs the `memini` binary**                                |

`status` and `namespace` are implemented in the plugin itself, so they work for plugin-only installs pointed at a remote server — which do not have the `memini` binary at all.

### `/memini:status`

Answers "what is this plugin actually doing right now?", and more usefully _why_. Every setting carries its provenance (`<- env` vs `(default)`), because a list of values alone is nearly useless: it would show `namespace: default` and look fine. What catches a real problem is the line underneath saying git would have given `memini` — which is how a forgotten `MEMINI_NAMESPACE` export (a shell rc, or a fish _universal_ variable) gets found after quietly collapsing every repo on the machine into one shared memory pool.

It cross-checks the three things that must agree — the namespace the **hooks** write to, the namespace the **MCP tools** write to, and the **read set** the server assembles — and warns when they diverge. Secrets are always redacted, so the output is safe to paste into an issue.

### `/memini:namespace`

```
/memini:namespace                # show the namespace and where it came from
/memini:namespace acme/api       # pin it for this project
/memini:namespace --clear        # back to automatic resolution
```

A **pin** lives on the memini server (keyed by the project's git remote / toplevel), so it **follows you across machines** and every client — the hooks, the MCP tools, and the `memini` CLI — resolves the same namespace from it. A pin **beats `MEMINI_NAMESPACE`**: a globally exported `MEMINI_NAMESPACE` pins every repo on the machine to one namespace, and if the environment won, this command would silently do nothing on exactly the machines that most need it.

Two caveats, both stated by the command itself:

- **The hooks pick it up on their next invocation**; the MCP tools need **`/reload-plugins`**. Claude Code runs the MCP `headersHelper` only when the server _connects_, so `memory_remember` / `memory_recall` keep targeting the old namespace until the plugin reconnects.
- **Scope is the project** (its git remote / toplevel), not the session. Two sessions in the same repo share the pin. The `headersHelper` is given no session id, so it cannot tell them apart — per-project is the honest granularity here.

Because pins are server-side, setting or clearing one needs the server reachable. When it is not, the command says so and points you at `MEMINI_NAMESPACE=<ns>` as a machine-local offline override.

## Install

### Claude Code (one block)

```
Install the memini plugin for persistent memory: run `/plugin marketplace add eleboucher/memini`
then `/plugin install memini`. The plugin registers 10 hook events + 11 skills + the memini MCP server
so the agent has memory_remember / memory_recall / memory_get / memory_update / memory_forget /
memory_list / memory_briefing (plus memory_answer, when an LLM is configured) without extra
config. Verify with `curl http://localhost:8080/healthz`.
```

The memory directive makes the agent call `memory_remember` on its own, which triggers a permission prompt on first use. To pre-approve, add the tools to `permissions.allow` in your Claude Code settings, e.g. `"mcp__plugin_memini_memini__memory_remember"` (plugin-shipped MCP tools are namespaced `mcp__plugin_memini_memini__*`).

### Codex CLI

Install through the repository marketplace:

```sh
codex plugin marketplace add eleboucher/memini
codex plugin add memini@memini
```

The bundled server targets `http://localhost:8080/mcp`. Start the server (bare `memini`), set `MEMINI_API_KEY` when needed, review and trust the plugin commands in `/hooks`, then start a new thread. Codex uses `hooks/hooks.codex.json` with `${PLUGIN_ROOT}` and native `Bash`, `apply_patch`, and MCP matchers, and sets an explicit `timeout` (seconds) on every hook; Claude uses `hooks/hooks.claude.json`. The Codex file's top level accepts only `description` and `hooks`, and each handler pairs `command` with a `commandWindows` that calls `node` directly, because Codex runs hooks through `cmd.exe /C` on Windows and cannot execute `scripts/run.sh` there. Each manifest names its own file, and neither is at `hooks/hooks.json`: Claude Code loads that default path _in addition to_ the manifest path, so a file there would run twice under Claude.

For a remote URL, disable the bundled MCP server and use the `config.toml` recipe in [`integrations/codex/`](../integrations/codex/). Codex does not support Claude-style URL interpolation in the bundled MCP file.

Memini does not parse Codex's unstable transcript format, so legacy inline extraction and auto-save nudges remain Claude-only, and turn capture is off unless you opt in: with `MEMINI_CODEX_CAPTURE_TURNS=1` each turn is captured from the hook payloads instead (the prompt from `UserPromptSubmit`, the reply from `Stop`'s `last_assistant_message`, paired by `turn_id`), under the same `MEMINI_CAPTURE`, `MEMINI_CAPTURE_TURNS`, length and `<private>` rules as on Claude Code. Rolling Stop checkpoints and PreCompact recovery work. Codex's `SessionEnd` (added to Codex in July 2026; a Codex without the event ignores the entry) runs during teardown with a ceiling of 3 seconds and always reports the reason `other`. The hook does its local cleanup first and queues the digest before sending it, so a digest the host cuts off is delivered by the next session; until then the last Stop checkpoint stands in for it.

### Cursor

Install locally by copying the plugin directory, then reload the window (**Developer: Reload Window**) and confirm under Customize → Plugins. It has to be a copy: Cursor skips a symlink in `~/.cursor/plugins/local` that points outside that directory. Repeat the copy to pick up changes.

```sh
mkdir -p ~/.cursor/plugins/local
cp -R "$PWD" ~/.cursor/plugins/local/memini   # run from the plugin/ directory
```

Teams can instead import the repository as a marketplace (Dashboard → Plugins → Import from Repo); the repo root carries `.cursor-plugin/marketplace.json`.

Cursor uses `hooks/hooks.cursor.json` — six of the seven events under Cursor's native camelCase names (there is no `preToolUse` entry; file recall runs from `postToolUse`), commands addressed via `${CURSOR_PLUGIN_ROOT}` — and `.mcp.cursor.json`, a static MCP registration pointing at a fixed `http://localhost:8080/mcp`. Plugin-bundled MCP config does **not** interpolate `${env:...}` (the literal placeholder would be sent as the bearer), so the bundled entry carries no headers. For a remote server or one with authentication, disable the plugin's bundled MCP entry under Customize → MCP and add your own to `~/.cursor/mcp.json`, where `${env:...}` interpolation is supported:

```json
{
  "mcpServers": {
    "memini": {
      "url": "https://memini.example.com/mcp",
      "headers": {
        "Authorization": "Bearer ${env:MEMINI_API_KEY}",
        "X-Memini-Namespace": "${env:MEMINI_NAMESPACE}",
        "X-Memini-Home": "${env:MEMINI_HOME}"
      }
    }
  }
}
```

The hooks read `MEMINI_BASE_URL` / `MEMINI_API_KEY` from the environment as usual; a Cursor launched from a shell that exports them uses the same remote server for recall and capture.

Behavior differences from Claude (mechanism and rationale in [docs/how-it-works](../../docs/how-it-works/plugin.md#known-limitations)): `beforeSubmitPrompt` can only return `continue` and `user_message`, so there is no per-prompt recall: the hook just counts the prompt, and the bundled always-apply rule (`rules/memini.mdc`) tells the agent to call `memory_recall` at the start of a task instead; `preToolUse` has no output that reaches the model when the tool is allowed, so per-file recall runs from `postToolUse` and arrives as `additional_context` after the tool result; transcript-dependent features — turn capture, inline `<memory>` extraction, the auto-save nudge — stay Claude-only; `sessionEnd` fires on window close, so the final digest can be skipped (rolling Stop checkpoints bound the loss).

### GitHub Copilot CLI

Not yet run on a real Copilot CLI: the wiring follows GitHub's hooks and plugin reference and is covered by tests against the documented payloads only.

```sh
copilot plugin marketplace add eleboucher/memini
copilot plugin install memini@memini
```

Copilot CLI reads `.github/plugin/plugin.json` before the Claude manifest, and that manifest names `hooks/hooks.copilot.json`: seven events under their PascalCase names (which select the snake_case payloads), each command addressed through `$COPILOT_PLUGIN_ROOT`, with a `powershell` twin that calls `node` directly. `SessionStart` injects the briefing as `additionalContext`. There is no `PreToolUse` entry, because a command hook that crashes there denies the tool call: per-file recall runs from `PostToolUse` on `view`, `edit` and `create` and is appended to the tool result. `UserPromptSubmit` only counts the prompt, since Copilot CLI drops a command hook's output on that event, so there is no per-prompt recall. `Stop` writes the rolling checkpoint and never asks for another turn; `PreCompact` and `SessionEnd` write the checkpoint and the digest. Turn capture, inline `<memory>` extraction and the auto-save nudge stay Claude-only, and memory reads through the MCP tools are not tracked for injection dedupe.

The manifest points at `.mcp.copilot.json`, which bundles no server. Copilot CLI does not expand variables in a plugin's remote MCP config, so a bundled entry could only name a fixed URL with no credentials, and a plugin's server replaces a server of the same name in your own configuration. Add the memory tools yourself, pointing at your server, in `~/.copilot/mcp-config.json` (or with `/mcp add` inside a session):

```json
{
  "mcpServers": {
    "memini": {
      "type": "http",
      "url": "https://memini.example.com/mcp",
      "headers": { "Authorization": "Bearer <your API key>" },
      "tools": ["*"]
    }
  }
}
```

For a server on your own machine use `http://localhost:8080/mcp` and drop the header if it runs without keys. The tools use the namespace the server resolves for the key (add an `X-Memini-Namespace` header to pin one), not the per-project one the hooks resolve.

The hooks read `MEMINI_BASE_URL` / `MEMINI_API_KEY` from the environment Copilot CLI was started in.

### opencode

opencode doesn't use the Claude Code hook protocol; it has its own plugin system, shipped separately at [integrations/opencode/](../integrations/opencode/). That plugin already does automatic memory — recall on `chat.message` and per-turn episodic capture on `session.idle`, both on by default — plus the same `memory_*` MCP tools and skills. Defaults match this plugin (`recall_limit=5`, uncapped); see the opencode recipe for its options.

## Layout

```
plugin/
├── .claude-plugin/plugin.json   # Claude Code manifest
├── .codex-plugin/plugin.json    # Codex manifest
├── .cursor-plugin/plugin.json   # Cursor manifest
├── .github/plugin/plugin.json   # GitHub Copilot CLI manifest
├── .mcp.codex.json              # Codex local HTTP MCP server
├── .mcp.cursor.json             # Cursor local HTTP MCP server (static env headers)
├── .mcp.copilot.json            # Copilot CLI: no bundled MCP server (add your own)
├── hooks/
│   ├── hooks.codex.json         # Codex wiring (${PLUGIN_ROOT}, commandWindows)
│   ├── hooks.cursor.json        # Cursor wiring (${CURSOR_PLUGIN_ROOT}, camelCase events)
│   ├── hooks.copilot.json       # Copilot CLI wiring ($COPILOT_PLUGIN_ROOT, bash + powershell)
│   └── hooks.claude.json        # full Claude Code event set
├── scripts/
│   ├── _shared.mjs              # resolveProject, postJSON/Search/Remember, session buffer + digest
│   ├── session-start.mjs
│   ├── session-end.mjs
│   ├── stop.mjs
│   ├── pre-compact.mjs
│   ├── pre-tool-use.mjs
│   └── post-tool-use.mjs
├── rules/
│   └── memini.mdc               # Cursor always-apply rule: call memory_recall at task start
└── skills/
    └── <eleven plugin-scoped skills>/SKILL.md
```

## How the namespace gets resolved

The **server** is the authoritative namespace resolver. On `SessionStart` the plugin gathers what it knows about the project — the git remote URL, the git toplevel, the cwd basename, an optional `MEMINI_AGENT` suffix, and `MEMINI_NAMESPACE` if set — and POSTs those facts to `/v1/handshake`. The server resolves the effective namespace and returns it (plus the caller's identity and the fully-merged behavioral settings). Resolution order, server-side:

1. A **pin** (`/memini:namespace <ns>`), keyed by the project's git remote / toplevel. It wins outright, including over `MEMINI_NAMESPACE`.
2. `MEMINI_NAMESPACE`, sent as a fact so a pin can still beat it.
3. A declared namespace (gateway/integration callers only).
4. Derivation from the git remote, then the toplevel, then the cwd basename.
5. The API key's bound default namespace, then the server default.

The result is written to a **per-session handshake cache** (`$XDG_CACHE_HOME/memini/sessions/pid-<key>.handshake.json`, where the key is derived from the session id; Claude Code and Codex also write it under the harness pid for the MCP headers helper). Every other hook reads that cache. `Stop` / `PreCompact` / `SessionEnd` treat an entry older than 10 minutes as a miss and refresh it. `UserPromptSubmit` / `PreToolUse` never handshake on their own account and accept an entry up to one hour old, so recall keeps working through a long turn or after a pause; an entry matches any directory of the same git repository, and only a move to a different project makes them do one handshake, inside the recall budget. `PostToolUse` uses the cache only. When the server is unreachable the plugin degrades to local derivation (the same order, minus the pin/key-default legs) and writes no cache; the absence of a cache entry is itself the signal the other hooks read.

### How the MCP tools find the same namespace

The hooks are handed `data.cwd` on stdin, so they always know their project. The MCP `headersHelper` — the only thing that sets `X-Memini-Namespace` for `memory_remember` / `memory_recall` — is not. Measured against a live session:

```
cwd                : <plugin install root>
PWD                : <plugin install root>   <- rewritten; NOT the project
CLAUDE_PROJECT_DIR : unset
CLAUDE_PLUGIN_ROOT : <plugin install root>
process.ppid       : the session's `claude` process, cwd = the project dir
```

So `process.cwd()` and `PWD` are both traps: resolving from either would derive the namespace from the plugin's own version-named directory and scatter memories into namespaces like `0.6.7`.

The helper walks the process tree to recover the **project directory**:

1. `CLAUDE_PROJECT_DIR`, if Claude Code ever provides it.
2. The **parent process's cwd** (Linux `/proc`, macOS `lsof`) — always fresh, and works on the first connect before any hook has run.
3. `$XDG_CACHE_HOME/memini/sessions/pid-<ppid>.cwd`, written by the hooks under the same ppid both sides observe. Portable (Windows), but only exists once a hook has fired.

From that directory it runs the **same handshake flow** the hooks use — reusing the per-session cache `SessionStart` populated, else one bounded live handshake, else env/local derivation. There is deliberately **no global-namespace file**: the old shared file was last-writer-wins across concurrent sessions (two repos, one namespace — the "writes land where recall doesn't look" split), which the per-session cache exists to end. With no project signal at all the helper emits auth-only headers and lets the server apply the key's default namespace.

A pin follows you across machines and every client resolves the same one, so the hooks, the MCP tools, and `memini doctor` can never disagree about which namespace is in force.

## Environment

Past this bootstrap layer, everything else — identity, namespace resolution, and every behavioral knob below — is resolved by the server on every handshake, not derived locally. See [docs/reference/env-vars.md](../docs/reference/env-vars.md) for the full four-layer model this table is one piece of.

| Env var                      | Default                 | Used by     | Description                                                                                                                                                                                                                                                                                                                       |
| ---------------------------- | ----------------------- | ----------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `MEMINI_BASE_URL`            | `http://localhost:8080` | hooks + MCP | memini base URL. No `MEMINI_URL` alias anymore (removed — see below).                                                                                                                                                                                                                                                             |
| `MEMINI_API_KEY`             | —                       | hooks + MCP | bearer token this client sends. No `MEMINI_TOKEN` alias anymore (removed — see below).                                                                                                                                                                                                                                            |
| `MEMINI_NAMESPACE`           | auto (server-resolved)  | hooks + MCP | sent as a fact so the server can weigh it against a pin — a pin still wins over it; also the offline escape hatch when the server is unreachable.                                                                                                                                                                                 |
| `MEMINI_HOME`                | —                       | hooks + MCP | this caller's personal namespace, sent as `X-Memini-Home`; overridden by a bound key's `home` if the API key has one.                                                                                                                                                                                                             |
| `MEMINI_AGENT`               | —                       | hooks + MCP | per-agent namespace suffix, sent as a fact for the server to nest under the resolved namespace.                                                                                                                                                                                                                                   |
| `MEMINI_REQUIRE_HTTPS`       | `0`                     | hooks + MCP | refuse to send `MEMINI_API_KEY` over plaintext HTTP to a non-loopback host (throws).                                                                                                                                                                                                                                              |
| `MEMINI_TIMEOUT_MS`          | `30000`                 | hooks       | how long one memini call may take before the hook gives up. Also a server-pushable setting (`request_timeout_ms`). Keep it **above** the server's `MEMINI_RERANK_TIMEOUT`: the server degrades a slow rerank to composite order, but a client that hangs up first gets nothing at all. The handshake keeps its own ~2.5s timeout. |
| `MEMINI_RECALL_BUDGET_MS`    | `2000`                  | hooks       | how long per-prompt and pre-tool recall may hold up the agent before the turn proceeds without it. `0` removes the budget (only `MEMINI_TIMEOUT_MS` applies). Raise it if your server reranks slowly. Client env only.                                                                                                            |
| `MEMINI_SUBAGENT_BRIEFING`   | on                      | hooks       | Claude Code only: the short briefing each subagent gets at `SubagentStart` (also bounded by `MEMINI_RECALL_BUDGET_MS`). `0` turns it off. Client env only.                                                                                                                                                                        |
| `MEMINI_CODEX_CAPTURE_TURNS` | off                     | hooks       | Codex only: capture each user→assistant turn from the hook payloads (see [Codex CLI](#codex-cli)). `1` turns it on. Client env only.                                                                                                                                                                                              |
| `MEMINI_DEBUG`               | —                       | hooks       | set to `1` for verbose hook logging.                                                                                                                                                                                                                                                                                              |

### Behavior settings (client env = a debug override, not the source of truth)

These knobs are now server data — resolved fresh on every handshake from built-in defaults, overridden by the server's global defaults (`PUT /v1/settings/defaults` or the `MEMINI_CLIENT_DEFAULTS` server env), then by any per-key setting (`PUT /v1/self/settings`). Setting the matching env var below still works, but only as a **local debug override for this one client** — it wins over whatever the server resolved, without touching the server's stored value for anyone else. `/memini:status` shows each knob's actual source (`env-override` / `server (key|global|default)`).

| Env var                              | Default | Description                                                                                                                                                                                        |
| ------------------------------------ | ------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `MEMINI_AUTO_SAVE`                   | on      | periodic auto-save nudge on `Stop`.                                                                                                                                                                |
| `MEMINI_AUTO_SAVE_INTERVAL`          | `10`    | user messages between auto-save nudges.                                                                                                                                                            |
| `MEMINI_AUTO_SAVE_MIN_EVENTS`        | `3`     | min buffered tool events before an auto-save nudge fires; below this it defers and fires a discussion-variant nudge at twice the interval; `0` disables the activity gate (interval-only cadence). |
| `MEMINI_CAPTURE_TURNS`               | on      | auto-capture each user→assistant turn as episodic memory.                                                                                                                                          |
| `MEMINI_CAPTURE_USER_MAX_CHARS`      | `1000`  | truncate the user side of a captured turn to this many characters, marking the cut; `0` captures it whole. Server-resolved by default — the server knows its own store and recall budget.          |
| `MEMINI_CAPTURE_ASSISTANT_MAX_CHARS` | `3000`  | same for the assistant side, which is larger because the answer usually carries the durable content.                                                                                               |
| `MEMINI_PROMPT_QUERY_MAX_CHARS`      | `2000`  | cap the prompt text sent as the recall query, keeping the head (where the intent is); `0` sends the whole prompt.                                                                                  |
| `MEMINI_SESSION_DIGEST`              | on      | record session digests (files edited, commands run); `0` to keep memory to durable facts only.                                                                                                     |
| `MEMINI_INLINE_EXTRACT`              | on      | inject the memory-save directive (`memory_remember`) and scrape legacy `<memory>` blocks.                                                                                                          |
| `MEMINI_INJECT_TELEMETRY`            | on      | after each injection (briefing, prompt recall, pretool context), post one best-effort beacon to `POST /v1/activity/injected` so the server can log what reached the agent; `0` disables.           |
| `MEMINI_TIMEOUT_MS`                  | `30000` | per-request timeout (wire name `request_timeout_ms`); also read at the transport layer, so it bounds calls made before a handshake. Must exceed the server's `MEMINI_RERANK_TIMEOUT` — see above.  |

### Removed variables

Four client-side variables from before this redesign are retired. Each is silently ignored everywhere except `SessionStart`, which prints one combined stderr line if any is set (`[memini] ignored removed env vars: ...`) — see [docs/reference/env-vars.md#removed-variables-warn-and-ignore](../docs/reference/env-vars.md#removed-variables-warn-and-ignore).

| Removed                  | Replacement                                                              |
| ------------------------ | ------------------------------------------------------------------------ |
| `MEMINI_URL`             | `MEMINI_BASE_URL` (no longer an alias — set the real name).              |
| `MEMINI_TOKEN`           | `MEMINI_API_KEY` (no longer an alias — set the real name).               |
| `MEMINI_MCP_URL`         | None — the MCP endpoint is always `${MEMINI_BASE_URL}/mcp`.              |
| `MEMINI_NAMESPACE_SCOPE` | The server-side `namespace_scope` behavior setting — no client override. |

### Tuning injection budgets

The SessionStart and PreToolUse hooks inject context into the agent's prompt. The volume is configurable per-knob — shrink it for small / fast models, grow it where more recall helps. Every knob below is a behavior setting like the ones above (env is a debug override, not the source of truth); defaults match the prior hardcoded behavior, so existing installs see no change.

**SessionStart** (one briefing call → pinned / facts / procedures / recent):

| Env var                             | Default | Description                                                                                                                                                                                                                          |
| ----------------------------------- | ------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `MEMINI_INJECT_BRIEFING_PINNED`     | `5`     | Max pinned memories. `0` disables the section.                                                                                                                                                                                       |
| `MEMINI_INJECT_BRIEFING_FACTS`      | `5`     | Max durable semantic facts. `0` disables.                                                                                                                                                                                            |
| `MEMINI_INJECT_BRIEFING_PROCEDURES` | `5`     | Max procedural how-tos. `0` disables.                                                                                                                                                                                                |
| `MEMINI_INJECT_BRIEFING_RECENT`     | `3`     | Max recent episodic entries. `0` disables.                                                                                                                                                                                           |
| `MEMINI_INJECT_BRIEFING_MAX_TOK`    | `600`   | Token budget, enforced server-side (`max_tokens` on the briefing call — pinned fills first, recent starves first, the drop count folds into the truncation footer) with the client trim kept as the old-server fallback. `0` uncaps. |

**UserPromptSubmit** (one search per user prompt — the prompt is the query):

| Env var                          | Default | Description                                                                                                                                                                                                                                                                  |
| -------------------------------- | ------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `MEMINI_RECALL`                  | on      | Master switch for recall-driven injection. `MEMINI_RECALL=0` disables this hook AND the PreToolUse recall below.                                                                                                                                                             |
| `MEMINI_RECALL_LIMIT`            | `5`     | Max hits injected per prompt.                                                                                                                                                                                                                                                |
| `MEMINI_INJECT_RECALL_MAX_TOK`   | `250`   | Token budget per prompt, enforced server-side (`max_tokens` on the search — the server drops the tail and reports it in the `[+N more]` footer) with the client trim kept as the old-server fallback. `0` uncaps.                                                            |
| `MEMINI_INJECT_RECALL_MIN_SCORE` | `0.5`   | Floor on the composite post-rerank score — the final score shown in the activity feed. Enforced server-side via `min_rank_score` (floored hits appear in the feed marked as filtered); against older servers the plugin filters client-side instead. `0` disables the floor. |

Command-shaped prompts (`/`, `!`, `#` prefixes) and prompts too short to be a useful query are skipped. When the server reports a degraded (keyword-only) search, the block carries a `[memini: ...]` warning line so the model knows the results are incomplete rather than a confident negative.

**Cross-surface injection dedupe.** The three injection surfaces — the `SessionStart` briefing, per-prompt recall, and per-file pretool recall — share one per-session record of which memories are already in context, so no surface re-injects what another already showed. The prompt hook excludes the in-cooldown ids server-side (`exclude_ids`), spending its top hits on memories the conversation doesn't yet carry; pretool filters client-side and **content-aware**, so a memory updated mid-session (its content changed since injection) resurfaces immediately.

Suppression is **windowed, not forever.** An already-injected memory is held back only while it is within EITHER the time window (`MEMINI_INJECT_COOLDOWN_MS`, default 30 min) OR the prompt window (`MEMINI_INJECT_COOLDOWN_PROMPTS`, default 3 user prompts) of its last injection, and is re-admitted once **both** windows have lapsed — so a fact re-surfaces after the conversation has moved on instead of being hidden for the whole session. The two dimensions do different jobs: the time window covers tool-burst context growth (many `PreToolUse` reads with no new prompt), the prompt window counts literal user turns. The prompt counter advances on **every** `UserPromptSubmit` — a short steering turn, a slash command, and even a `MEMINI_RECALL=0` turn all count (except a degraded turn with no resolved namespace, which skips recall entirely and so doesn't bump) — so a window that measures prompts can't silently freeze. Set **both** knobs to `0` to restore the old suppress-for-the-whole-session behavior; `MEMINI_INJECT_DEDUPE=0` disables dedupe entirely and restores always-inject everywhere.

Memories the model pulls itself via the memini MCP read tools (`memory_recall` / `memory_briefing` / `memory_get`) are the one exception to the windows: `PostToolUse` records their ids and they stay suppressed **forever**, never re-pushed by a hook. The model asked for them explicitly, and a concise tool response may truncate content, so their identity can't be compared to re-admit them the way an injected memory's can.

A second, independent knob gates the pretool **server call** itself. `MEMINI_INJECT_PRETOOL_GATE_MS` (default 90 s) skips the `PreToolUse` recall call entirely for a file whose last call was younger than the gate, so an unbroken run of edits on one file no longer makes a recall round-trip every time. It is separate from injection dedupe (which decides whether to render a block once results are back): the tradeoff is that a memory saved about a file mid-session can be invisible on that file for up to the gate window, because no call is made to find it. `0` restores the legacy always-call behavior.

The state self-clears whenever the context is rebuilt (`SessionStart` on startup/clear/compact, `PreCompact`, `SessionEnd`) and survives a resume, whose context is intact.

**Codex.** Codex fires both `UserPromptSubmit` and `PreToolUse`, and both can inject context, so per-prompt recall and the prompt window work as under Claude Code. Its file edits arrive as `apply_patch` (matched as `apply_patch|Edit|Write`), which the pretool hook treats as an edit: it recalls once per file named in the patch, and the call gate applies. Codex has no `Read`-style tool event, so there is no recall on file reads.

**Cursor.** `beforeSubmitPrompt` cannot inject, so the prompt hook only advances the prompt counter (the prompt window still works). Per-file recall runs after the tool, from `postToolUse`, with the same dedupe and call gate.

**PreToolUse** (one search per file; the hook fires for `Edit|MultiEdit|Write|Read|Glob|Grep` but the default allowlist recalls only on `Read|Write|Edit|MultiEdit` — see `MEMINI_INJECT_PRETOOL_TOOLS`; `MEMINI_RECALL=0` disables this hook too):

| Env var                           | Default                        | Description                                                                                                                                                                                                                                                                  |
| --------------------------------- | ------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `MEMINI_INJECT_PRETOOL_ITEMS`     | `3`                            | Max hits surfaced per file.                                                                                                                                                                                                                                                  |
| `MEMINI_INJECT_PRETOOL_MAX_TOK`   | `200`                          | Token budget per file, enforced server-side (`max_tokens` on each search) with the client trim kept as the old-server fallback. `0` uncaps.                                                                                                                                  |
| `MEMINI_INJECT_PRETOOL_MIN_SCORE` | `0.5`                          | Floor on the composite post-rerank score — the final score shown in the activity feed. Enforced server-side via `min_rank_score` (floored hits appear in the feed marked as filtered); against older servers the plugin filters client-side instead. `0` disables the floor. |
| `MEMINI_INJECT_PRETOOL_TOOLS`     | `Read\|Write\|Edit\|MultiEdit` | Pipe- or comma-separated tool allowlist override. `Glob`/`Grep` are out of the default — pattern-derived queries ("Grep on \<pattern\>") are near-zero-signal and each ungated call costs a server embed+rerank — list them to restore the old behavior.                     |
| `MEMINI_INJECT_PRETOOL_GATE_MS`   | `90000`                        | Skip the per-file recall **server call** when the file's last call was younger than this many ms. `0` always calls.                                                                                                                                                          |
| `MEMINI_INJECT_DEDUPE`            | on                             | Master switch for the cross-surface injection dedupe above (and the per-file fingerprint below). `0` restores always-inject everywhere.                                                                                                                                      |
| `MEMINI_INJECT_COOLDOWN_MS`       | `1800000`                      | Time window (ms) an injected memory is suppressed before it may re-inject. `0` disables the time dimension.                                                                                                                                                                  |
| `MEMINI_INJECT_COOLDOWN_PROMPTS`  | `3`                            | Prompt-count window an injected memory is suppressed before it may re-inject. `0` disables the prompt dimension.                                                                                                                                                             |

Repeated tool calls on the same file (e.g. several `Edit`s in a row, or a `Read` followed by an `Edit`) are bounded two ways. The **call gate** (`MEMINI_INJECT_PRETOOL_GATE_MS`, default 90 s) skips the recall call for a file touched again within the gate window; once it lapses the next touch calls again, and results can change between calls. When the call does run, a per-file **fingerprint** suppresses the injection if the served memories are exactly what that file was last injected with THIS session. The fingerprint is keyed by file path and the served (id, content) pairs, and is tool-agnostic (a `Read` then an `Edit` on the same file with identical results counts as a duplicate), so an unbroken sequence of edits doesn't repeat the identical memory block into context on every call. Both layers, plus the windowed cross-surface dedupe above, are governed by the `inject_dedupe` behavior setting (on by default; `MEMINI_INJECT_DEDUPE=0` is the local debug override, like every knob above), and the suppression state self-clears on `SessionStart`, `PreCompact`, and `SessionEnd`.

**Output labels** (both hooks):

| Env var                | Default | Description                                                     |
| ---------------------- | ------- | --------------------------------------------------------------- |
| `MEMINI_INJECT_LABELS` | —       | Comma-separated toggles: `tier`, `confidence`, `age`, `reason`. |

Labels annotate each injected bullet with metadata, e.g. `[semantic · conf=0.85 · 14d · durable fact] use tabs in this project`. Off by default — the unannotated format matches prior installs.

**Tight preset for a small / fast model:**

```sh
export MEMINI_INJECT_BRIEFING_PINNED=2
export MEMINI_INJECT_BRIEFING_FACTS=2
export MEMINI_INJECT_BRIEFING_PROCEDURES=1
export MEMINI_INJECT_BRIEFING_RECENT=0
export MEMINI_INJECT_BRIEFING_MAX_TOK=300
export MEMINI_INJECT_PRETOOL_ITEMS=1
export MEMINI_INJECT_PRETOOL_MIN_SCORE=0.65
export MEMINI_INJECT_PRETOOL_TOOLS="Read|Edit|Write"
export MEMINI_INJECT_LABELS=tier,reason
```

Top-of-mind: tag a memory `pinned` (via `memory_remember` `tags: ["pinned"]` or `memini remember ... --tag pinned`) to make it auto-inject as part of the curated briefing, exempt from demotion, and never excluded by the budget (within `MEMINI_INJECT_BRIEFING_PINNED`). The default cap is small enough that only durable identity / preferences should earn the pin.

## Remote memini

The plugin works against a remote memini with **no code changes** — point it at the server and give it a token:

```sh
export MEMINI_BASE_URL=https://memini.example.com   # MCP /mcp endpoint is derived
export MEMINI_API_KEY=<any valid key; a per-person named key is ideal>
```

This bearer does **not** need to be an admin key: the plugin only reads and writes memories, it never manages keys, so a named non-admin key (ideally bound to your `home` namespace) is the right credential here, not the server's break-glass `MEMINI_API_KEY`. See [docs/api-keys.md](../docs/api-keys.md).

Both the hooks (REST) and the MCP tools then send `Authorization: Bearer $MEMINI_API_KEY`. The **namespace stays per-project** even against one shared remote: the hooks resolve it from `data.cwd`, and the MCP `headersHelper` (`scripts/mcp-headers.mjs`) resolves the _same_ value per connection by walking the process tree (see [above](#how-the-mcp-tools-find-the-same-namespace)) — so capture and recall always target the same namespace, even with several sessions open in different repos. Run the server with `MEMINI_API_KEY` set so `/mcp` (and `/v1`) require the token.

`/memini:status` verifies all of this against the live server and is the fastest way to confirm a remote setup is actually wired the way you think it is.

## Setting the API key in Claude Code

Instead of exporting `MEMINI_API_KEY`, you can enter the key when Claude Code enables the plugin (or later in the plugin's settings). It is stored in Claude Code's secure storage and passed to the hooks as `CLAUDE_PLUGIN_OPTION_API_KEY`. `MEMINI_API_KEY` takes precedence when set, and an explicitly empty `MEMINI_API_KEY` still means "no key". The server URL is still `MEMINI_BASE_URL`.

## Supported Claude Code versions

The manifest declares `"engines": { "claude-code": ">=2.1.83" }`, the first version with every hook event the plugin registers (`CwdChanged` is the newest). Claude Code enforces the range from 2.1.323 on. The range lives in `plugin.json` only: an `engines` key in the marketplace entry would make Claude Code 2.0.15 to 2.1.75 reject the whole marketplace.

## Claude Code 2.1.238 and credential env vars

Claude Code 2.1.238's changelog, verbatim:

> MCP `headersHelper` from a project `.mcp.json`, **plugin**, or agent file runs without inherited credential env vars; user, managed and claude.ai-scope helpers now run from the Claude config dir

This is **intentional security hardening**, not a Claude Code bug — a plugin is third-party marketplace code, and env inheritance handed every installed plugin every `*_API_KEY`/`*_TOKEN` in the shell. Don't file it upstream.

On plugin versions that read the bearer only from `MEMINI_API_KEY`, the effect was nasty because it was **asymmetric and silent**: the hooks (ordinary processes with full env) kept delivering briefings and recall, while the MCP `headersHelper` emitted no `Authorization`, the server 401'd, Claude Code fell into OAuth discovery, and the connection died with `Dynamic Client Registration rejected (HTTP 404)` — so every MCP tool (`memory_remember`/`memory_recall`/`memory_get`/`memory_forget`) silently disappeared. Reads looked healthy; writes were impossible.

That error text is Claude Code's, not memini's, and what it actually means is **no valid bearer reached the server** — the OAuth machinery is a red herring, because memini has never spoken OAuth. Current memini servers answer the probes Claude Code sends during that dance (`POST /register`, and `GET` on `/.well-known/oauth-protected-resource`, `/.well-known/oauth-authorization-server`, `/.well-known/openid-configuration`) with a JSON 404 whose message says exactly that and points back at this section, so what Claude Code surfaces is a diagnosis instead of `{}`. The `/mcp` endpoint is also stateless now, so restarting the server no longer invalidates live sessions and stops forcing every client through the reconnect path in the first place. The operator-side causes — a reverse proxy eating the `Authorization` header, a rotated key — are in [Troubleshooting: Dynamic Client Registration rejected (HTTP 404)](../docs/operations/production.md#troubleshooting-dynamic-client-registration-rejected-http-404).

### The fix (shipped in this plugin)

Filesystem access was never restricted — only env inheritance was. So the `SessionStart` hook (full env) mirrors `MEMINI_API_KEY` into

```
${XDG_CONFIG_HOME:-~/.config}/memini/credentials   # mode 0600, keyed by base URL
```

and the `headersHelper` falls back to it when its own env carries no key. An env-provided key still wins, so the file never shadows a key you actually exported. The path is deliberately **not** configurable via an env var — any name containing `KEY`/`TOKEN`/`SECRET` would be stripped by the same heuristic.

The honest tradeoff: the bearer now also rests on disk, readable by any process running as you. It is memini's own file at `0600`, holds only memini's key, and entries are keyed by base URL so a bearer stored for one server is never sent to another — the upstream hardening targeted inheritance _breadth_ (every plugin seeing every credential), not secrets-at-rest. If that tradeoff is unacceptable in your environment, use the user-scope registration below instead.

If the helper ever finds itself with no key while this session's handshake shows the hooks _are_ authenticated, it says so loudly on stderr (visible in Claude Code's MCP logs) instead of letting the connection die quietly.

### Retiring the stored credential is a three-state decision

The file is supposed to track the environment — but only when the environment says something. `MEMINI_API_KEY` is therefore read as three states at `SessionStart`, not two:

| `MEMINI_API_KEY` in the session's environment | What happens to the stored copy                                                              |
| --------------------------------------------- | -------------------------------------------------------------------------------------------- |
| unset (the variable is absent)                | **kept**, untouched — the sync does no I/O at all                                            |
| set and non-empty                             | **mirrored** for this base URL, replacing whatever was stored for it                         |
| set but empty (`MEMINI_API_KEY=""`)           | **retired** for this base URL, with a `[memini]` line on stderr naming the base URL and file |

Keeping the file when the variable is merely absent is the entire point. A session started from an environment that never carried the key — a desktop or IDE launcher, a systemd user unit, a `cron`-ish wrapper, or Codex running this same hook script through `hooks/hooks.codex.json` — used to delete the credential that every _other_ session's MCP reconnects depended on, and the symptom surfaced later, elsewhere, as `Dynamic Client Registration rejected (HTTP 404)`. An explicit empty value is the retirement signal instead, because it is the one state something has to write on purpose; it is logged rather than silent because some `.env` loaders materialize an unset variable as an empty one, which makes the deliberate signal reachable by accident.

`/memini:status` reports the drift this creates, as two codes in its warnings block:

- **`cred-file-stale`** (warn) — `MEMINI_API_KEY` is set in this environment, but the stored entry for this base URL is missing or holds a different bearer. Until a `SessionStart` mirrors the current value, the MCP `headersHelper` sends nothing (401) or the previous key, while the hooks authenticate fine — the asymmetric failure again. Fix: start a new session from this environment.
- **`cred-file-only`** (info) — no `MEMINI_API_KEY` here, but a stored bearer exists. The MCP tools authenticate from the file; the hooks' REST calls from _this_ environment do not. That is the fallback doing exactly its job — but against a server that requires a bearer it is also the mirror image of the original failure, with writes working and reads 401ing. Export `MEMINI_API_KEY` where this session is launched from to authenticate both. An explicit `MEMINI_API_KEY=""` deliberately raises neither code.

### Workaround for older plugin versions

If you are stuck on a plugin version without the credentials file, register the server at **user scope** — user-scope helpers are exempt from the restriction — reusing the plugin's own helper so per-project namespace resolution is preserved:

```sh
claude mcp add --scope user --transport http memini-user https://memini.example.com/mcp
```

Then set `headersHelper` on that entry in `~/.claude.json`. Resolve the plugin root via the breadcrumb the SessionStart hook writes, **not** a version-pinned path — otherwise the next plugin auto-update silently breaks it again:

```sh
R="${XDG_CACHE_HOME:-$HOME/.cache}/memini/plugin-root"; R=$(cat "$R" 2>/dev/null); \
if [ -n "$R" ] && [ -f "$R/scripts/mcp-headers.mjs" ]; then \
  exec "$R/scripts/run.sh" "$R/scripts/mcp-headers.mjs"; fi; \
printf '{"Authorization":"Bearer %s"}' "$MEMINI_API_KEY"
```

Verify with `claude mcp list` — it performs a live health check, so no session restart is needed. Two caveats:

- The broken `plugin:memini:memini` entry keeps failing in parallel and shows as ✘ in `/mcp`. Harmless but noisy.
- Once you're on a fixed plugin version, **remove `memini-user`** or the session registers two identical tool sets.
