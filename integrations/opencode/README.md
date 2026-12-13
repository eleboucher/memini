# memini + opencode

[opencode](https://opencode.ai) supports [plugins](https://opencode.ai/docs/plugins/)
— JS/TS modules that hook into its lifecycle. memini ships a native plugin in
[`plugin/`](plugin/) that makes memory automatic: it recalls relevant memories
before each turn and captures completed turns afterward, with no tool calls
required from the model.

## Recommended: the memory plugin

What it wires (two hooks; these are the opencode 1.x names, see
[How the 2.x module differs](#how-the-2x-module-differs)):

- **`chat.message`** — searches memini for the incoming user message and
  prepends the matches as a synthetic context part before the turn runs. It
  excludes this session's own captured turns (already in the live context), so
  they aren't echoed back as memory a turn behind; past sessions still recall.
- **`event` (`session.idle`)** — once the session goes idle, stores the
  completed user/assistant turn back into memini (tagged with the session id) so
  it can be recalled later.

The 1.x plugin also listens to `experimental.session.compacting`: compaction
replaces the messages that carried recalled memories with a summary, so the
plugin forgets what that session was shown and the next prompt can recall those
memories again instead of holding them back for the rest of the cooldown. It
does not change the compaction prompt. opencode 2.x has no such hook.

### Install

opencode 2.x (the current release) loads plugins from the `plugins` array of
`opencode.json(c)` — a project file to scope it to one repo, or
`~/.config/opencode/opencode.jsonc` for every project:

```jsonc
{
  "$schema": "https://opencode.ai/config.json",
  "plugins": ["@eleboucher/opencode-memini@latest"],
}
```

`opencode plugin add @eleboucher/opencode-memini@latest` writes the entry for
you. Keep the `@latest`: opencode 2 follows `name@latest` and version ranges,
but a bare package name stays on the version it first installed until you run
`opencode plugin update`.

`@eleboucher/opencode-memini` exports both the 2.x (`{ id, setup }`) and the
1.x (`{ id, server }`) contract. `@eleboucher/opencode-memini-v2` ships only
the 2.x module:

```jsonc
{
  "$schema": "https://opencode.ai/config.json",
  "plugins": ["@eleboucher/opencode-memini-v2@latest"],
}
```

To run from a checkout, point at the plugin **directory**. opencode 2 skips a
configured path that names a single file. It does not install dependencies for
path-loaded plugins; this one has none, so nothing else is needed:

```jsonc
{
  "plugins": ["/absolute/path/to/memini/integrations/opencode/plugin"],
}
```

For options, use the object form:

```jsonc
{
  "plugins": [
    {
      "package": "@eleboucher/opencode-memini@latest",
      "options": { "namespace": "my-project" },
    },
  ],
}
```

### opencode 1.x

opencode 1.x reads the `plugin` (singular) array and installs the package from
npm with Bun at startup:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "plugin": ["@eleboucher/opencode-memini"]
}
```

Options use the `[name, options]` form shown under [Configure](#configure). A
1.x plugin implementation does not run under 2.x and the reverse; this package
carries both, so only the config entry changes when you upgrade (`plugin` to
`plugins`, and the options tuple to the object form).

### How the 2.x module differs

The same options and env vars below apply. Recall injects into the request's
`system` prompt (rather than a synthetic message part).

> **Verified builds.** Written against the 2.x pre-releases
> `v0.0.0-next-16502` through `v0.0.0-beta-18050`: the request hook is
> `context`; user/assistant turns are captured from
> `session.inbox.enqueued`, `session.text.ended`, and `session.execution.*`
> because these builds emit no `session.idle` and expose no session-message list
> method. `next-17444` renamed the first event from `session.input.admitted` and
> moved its text from `input.data` to `item.payload`; the plugin reads both
> shapes, and also registers the hook under `request`, the name the
> pre-release docs used.

The v2 plugin sends diagnostics through the structured `ctx.app.log` logger when
available. Logging is best-effort and remains silent when that logger is absent
or unavailable.

### Configure

On opencode 2.x pass options with the object form shown above. On 1.x use the
`[name, options]` form:

```json
{
  "plugin": [["@eleboucher/opencode-memini", { "namespace": "my-project", "recall_limit": 8 }]]
}
```

| Option                    | Env var                          | Default                                  | Purpose                                                                                                                                                                                                 |
| ------------------------- | -------------------------------- | ---------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `base_url`                | `MEMINI_BASE_URL`                | `http://localhost:8080`                  | memini REST base URL                                                                                                                                                                                    |
| `namespace`               | `MEMINI_NAMESPACE`               | server handshake                         | project the memory is scoped to (`X-Memini-Namespace`)                                                                                                                                                  |
| `home`                    | `MEMINI_HOME`                    | unset                                    | caller's personal namespace, sent as `X-Memini-Home`; unset = no home leg                                                                                                                               |
| `recall`                  | `MEMINI_RECALL`                  | on                                       | `false` disables recall-before-turn                                                                                                                                                                     |
| `capture`                 | `MEMINI_CAPTURE`                 | on                                       | `false` disables capture-after-turn                                                                                                                                                                     |
| `capture_child_sessions`  | `MEMINI_CAPTURE_CHILD_SESSIONS`  | off                                      | capture child sessions; off skips children and unknown ancestry (fail-closed), on records ancestry metadata                                                                                             |
| `min_capture_chars`       | `MEMINI_MIN_CAPTURE_CHARS`       | server, else `0`                         | skips capture when the user message is shorter than this many characters                                                                                                                                |
| `recall_limit`            | `MEMINI_RECALL_LIMIT`            | `3`                                      | max memories injected per turn                                                                                                                                                                          |
| `recall_max_tokens`       | `MEMINI_INJECT_RECALL_MAX_TOK`   | `0`                                      | hard ceiling on the recall-block tokens (`0` = unbounded); the tail is dropped with a `[… N item(s) truncated by token budget]` footer                                                                  |
| `recall_min_score`        | `MEMINI_INJECT_RECALL_MIN_SCORE` | server default `0.5` (`0` pre-handshake) | composite floor (>=) on the final ranked score, sent as `min_rank_score` (server-enforced; stripped + applied client-side on pre-`min_rank_score` servers, and for values ≥ 1)                          |
| `inject_cooldown_ms`      | `MEMINI_INJECT_COOLDOWN_MS`      | `1800000`                                | repeat-injection cooldown, **time** window (ms): an already-injected memory is held back this long before it may re-serve; `0` disables the time dimension                                              |
| `inject_cooldown_prompts` | `MEMINI_INJECT_COOLDOWN_PROMPTS` | `3`                                      | repeat-injection cooldown, **prompt** window (counted per user message); `0` disables the prompt dimension; both cooldown knobs `0` = suppress for the whole session                                    |
| `recall_budget_ms`        | `MEMINI_RECALL_BUDGET_MS`        | `2000`                                   | how long a turn waits for recall before proceeding without it (`0` = wait for the full `timeout_ms`)                                                                                                    |
| `timeout_ms`              | `MEMINI_TIMEOUT_MS`              | `30000`                                  | per-request timeout for memini requests                                                                                                                                                                 |
| `mcp_server`              | —                                | `memini`                                 | v2 plugin only: name of the `mcp` server entry whose `X-Memini-Namespace` header is pointed at this location's namespace (the config pin is the fallback)                                               |
| `mcp_register`            | —                                | off                                      | v2 plugin only: `true` adds the `mcp` server entry named by `mcp_server` when the config has none, from the plugin's URL, `MEMINI_API_KEY` and namespace; an entry the config defines is never replaced |
| `fallback_on_error`       | `MEMINI_FALLBACK`                | on                                       | `false` surfaces errors instead of degrading silently                                                                                                                                                   |
| `auto_update`             | `MEMINI_AUTO_UPDATE`             | on                                       | `false` disables npm auto-update checks (opencode never re-fetches cached plugins otherwise)                                                                                                            |
| —                         | `MEMINI_INJECT_LABELS`           | —                                        | comma-separated label toggles for each bullet: `tier`, `confidence`, `age`, `reason`                                                                                                                    |
| —                         | `MEMINI_API_KEY`                 | —                                        | bearer token, if memini needs auth (env only — secret)                                                                                                                                                  |
| —                         | `MEMINI_REQUIRE_HTTPS`           | —                                        | `1` (or `true`, `yes`, `on`) refuses to send the token over plaintext HTTP                                                                                                                              |

opencode awaits `chat.message` before the model sees the message, so a slow or
unreachable memini would otherwise freeze the turn for the full `timeout_ms`.
Instead, recall races `recall_budget_ms`: if the search hasn't answered in time,
the turn proceeds without memories and eventual results are discarded. Errors
from the background request are still logged. The plugin also pings `/healthz`
once at startup to warm the connection, so the first recall doesn't pay the
DNS/TLS cold-start. Set `recall_budget_ms: 0` to restore fully blocking
same-turn injection.

Automatic captures leave tier selection to the server. Before retrieving
messages, the plugin resolves session ancestry. Root sessions are captured by
default; child sessions and sessions whose ancestry cannot be resolved are
skipped by default. Set `capture_child_sessions` (or
`MEMINI_CAPTURE_CHILD_SESSIONS=1`) to opt in; captures then include
`metadata.session_type` (`root`, `child`, or `unknown`) and child captures also
include `metadata.parent_session_id`.

Text wrapped in `<private>…</private>` is removed from the recall query and
from both sides of a captured turn before anything is sent. An unclosed
`<private>` removes everything after it; a prompt that is private in full is
not searched, and a turn whose user message or reply is private in full is not
captured. The message still reaches the model: the tag keeps text out of
memory, not out of the conversation.

### Repeat-injection cooldown

The two `inject_cooldown_*` knobs are the windowed **repeat-injection
cooldown** (shared with the Claude Code / hermes / openclaw integrations): an
already-injected memory is excluded from recall (server-side via
`exclude_ids`, with a client-side backstop) while it is inside _either_ window
— the time window (`inject_cooldown_ms`) or the prompt window
(`inject_cooldown_prompts`, one prompt = one user message; in the v2 plugin,
one `context`-hook turn) — and is **re-served once both have lapsed**. A
memory whose content was updated in place re-injects immediately (the
content-hash bypass), so a correction is never withheld for the window.

> **Behavior change (was: suppress forever).** Earlier versions suppressed an
> injected memory for the whole session. With the default windows (30 min /
> 3 prompts) a long session is now **re-reminded** of a still-relevant memory
> once enough of the conversation has moved past it. Set both knobs to `0` to
> restore the old suppress-for-the-whole-session behavior.

Inline options win over the env vars. Secrets stay in the environment: set
`MEMINI_API_KEY` (sent as `Authorization: Bearer …`), and optionally
`MEMINI_REQUIRE_HTTPS=1` to refuse plaintext HTTP, in the shell that launches
opencode — not in `opencode.json`.

Every option is optional, `namespace` included: `["@eleboucher/opencode-memini"]`
runs with no config. On plugin load (and again every 10 minutes thereafter),
the plugin calls `POST /v1/handshake` with what it cheaply knows about the
project (the git remote/toplevel, when the worktree is a repo, plus the
worktree basename) and lets the server resolve the namespace and behavioral
settings (`recall`, `capture`, `recall_limit`, the recall-injection budget)
the same way every other memini client does. The call is fail-soft: any
error or a ~2.5s timeout falls back to purely local resolution below, so an
unreachable or older memini never breaks a turn.

### Namespace resolution

In full, in order: the `namespace` option / `MEMINI_NAMESPACE` > the
server's handshake-resolved namespace > the git worktree basename > the
built-in default (`opencode`).

The option/env tier wins over the handshake outright and deliberately: a
`namespace` option in a global `~/.config/opencode/opencode.json`, or a
globally exported `MEMINI_NAMESPACE`, is this integration's own explicit pin
and is honored as such rather than second-guessed by the server. Absent
either, the server's resolution (which can draw on a pin, the git remote, or
an operator's per-key default) wins over this plugin's own git
worktree/default fallback, which only applies when the handshake itself is
unavailable.

Each recall/capture setting follows the same shape: the plugin option beats
`MEMINI_NAMESPACE`'s sibling env vars above beats the server's resolved
`ClientSettings` beats the built-in default baked into this plugin.

### The `memini_status` tool

The plugin registers one tool, `memini_status`: read-only, no arguments. It
reports the namespace in force and where it came from (the namespace option,
`MEMINI_NAMESPACE`, the server's handshake, or the git worktree fallback),
what it would be without the env/option pin, the connection settings (the
API key fingerprinted, never printed), and warnings — a global
`MEMINI_NAMESPACE` pin, a bearer token crossing plaintext HTTP.

There is no `/memini:status` slash command: opencode's plugin contract registers
tools, not commands, and this plugin does not invent an API it does not have.

### Tests

```bash
cd integrations/opencode/plugin && node --test
```

## Alternative: manual MCP wire (tools, not automatic)

Instead of the plugin you can expose memini's `memory_*` tools to the model and
let it call them on demand. opencode reads MCP servers from `opencode.json` under
`mcp`. This wire gives the model the full tool set, including `memory_recall`
(with `tags` / `metadata` filters), `memory_list` (query-less browse by tier /
tags / metadata category), and `memory_remember`. Set `metadata.category` on
writes to browse by subject later — see `docs/categories.md`.

**Remote:** merge [`opencode.json`](opencode.json) into your config.

**Local (stdio):** see [`opencode.local.json`](opencode.local.json) — opencode
spawns `memini mcp`.

Mind the context budget: memini adds a handful of tools, which is light, but
disable other large MCP servers you aren't using. Use the same
`X-Memini-Namespace` as your other agents to share memory. `my-project` is a
placeholder — replace it with your real project name, or drop the header and let
memini auto-resolve from its own working directory.
