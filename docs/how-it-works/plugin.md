# How the plugin works

The short version: the Claude Code / Codex / Cursor plugin is a set of lifecycle hooks (ten events on Claude Code), an MCP server registration, and a shared client core bundled into the plugin. The hooks inject memory into the agent's context at three points (session start, each prompt, each file-tool call) and capture what happened back out (each turn, before compaction, at session end). The MCP registration gives the model explicit tools (`memory_remember`, `memory_recall`, ...) over the same server. One server handshake per session decides the namespace and every behavioral setting; everything else runs off that cached answer. Recalled bullets say when a memory was captured or imported rather than saved by an agent, and when a file it cites no longer contains the cited text.

Installation and configuration live in the [plugin README](../../plugin/README.md); the env-var split between server and client is in [env vars](../reference/env-vars.md). This page is about mechanism: what fires when, what gets injected, and where the sharp edges are.

## The hooks

Claude Code wires all ten events; the three marked Claude exist only there, and on Claude Code the Stop row runs as two hooks: a synchronous one for the save nudge and an `async` one for the server writes. Codex wires seven (its `SessionEnd` runs during teardown with a 3 second ceiling, so the digest is queued before it is sent and the rolling Stop checkpoints cover a cut-off one). Cursor wires six under its native camelCase names (`sessionStart`, `beforeSubmitPrompt`, `postToolUse`, `stop`, `preCompact`, `sessionEnd`) and runs the file-recall script from `postToolUse` rather than `preToolUse`, with the caveats listed under Known limitations.

| Event                       | Network                                                                                                        | What it does                                                                                                                                                             | What it injects                                         |
| --------------------------- | -------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------- |
| SessionStart                | always (live handshake)                                                                                        | Resolves namespace + settings, caches the handshake for every other hook, fetches the briefing                                                                           | The session briefing block plus a save-policy directive |
| UserPromptSubmit            | never (cache only)                                                                                             | Searches memory with the user's own prompt text                                                                                                                          | Top recall hits relevant to what the user just asked    |
| SubagentStart (Claude)      | never for the namespace; at most one briefing request per session every five minutes, inside the recall budget | Fetches a small briefing for a subagent                                                                                                                                  | Pinned memories, facts and how-tos, about 250 tokens    |
| PreToolUse                  | never (cache only, search call gated)                                                                          | Searches memory by file path before file tools run                                                                                                                       | Per-file hits ("we decided X about this file")          |
| PostToolUse                 | never                                                                                                          | Buffers state-changing tool events locally; tracks memory-tool reads for dedupe                                                                                          | Nothing                                                 |
| PostToolUseFailure (Claude) | never                                                                                                          | Buffers a failed shell command (Claude Code runs PostToolUse only after a success), so the digest marks it `(failed)`                                                    | Nothing                                                 |
| CwdChanged (Claude)         | only when the directory belongs to another project                                                             | Replaces the cached handshake with the new project's, in the background                                                                                                  | Nothing                                                 |
| Stop                        | on cache miss                                                                                                  | (Claude Code: in a background hook) Captures the last user→assistant turn as episodic memory; writes a short-lived checkpoint; may nudge the agent to save durable facts | Nothing (may block once with a save nudge)              |
| PreCompact                  | on cache miss                                                                                                  | Writes a pre-compaction checkpoint; resets injection-dedupe state (the context is about to be rebuilt)                                                                   | Nothing                                                 |
| SessionEnd                  | on cache miss                                                                                                  | Writes the final session digest, superseding the Stop checkpoint; deletes all per-session state                                                                          | Nothing                                                 |

Every hook is best-effort: if memini is down or slow, the prompt, tool call, or session proceeds without memory — never blocked, never crashed.

## The handshake

SessionStart is the only hook that always performs a live handshake. It gathers the project's facts — the git remote URL, the repository toplevel path and basename, the working directory basename, the agent name (`MEMINI_AGENT`), and any `MEMINI_NAMESPACE` override — and posts them to the server. The server answers with the resolved namespace (and how it resolved it: pin, env, derived, key default), the caller's identity, the read set, and a fully resolved copy of all behavioral settings.

That answer is cached per session, keyed by the payload's session id (`hookCacheKey` in `_shared.mjs`; Cursor's `conversation_id`) and matched on the inputs the server resolves the namespace from: the remote and git toplevel inside a repository, the exact directory outside one. Moving into a subdirectory of the same repository is therefore still a hit, while a changed remote or a different repository is a miss. Hooks that handshake themselves (SessionStart, Stop, PreCompact, SessionEnd) treat an entry older than ten minutes as a miss, so Stop refreshes it once per turn and a server-side change reaches a live session at its next turn end. The recall hooks (UserPromptSubmit, PreToolUse) never handshake on their own account and accept an entry up to one hour old, so recall does not stop during a long turn or after a pause; the one exception is a session that moved to another project, where they do a single handshake inside the recall budget. PostToolUse reads only the cache. On Claude Code and Codex the entry is also written under the harness process id, which is the only key the MCP headers helper can look up.

On any handshake failure the client is **degraded**: the namespace it derived locally is a guess, not the server's authority, and recalling against a possibly-wrong namespace is exactly the "recall looks where writes don't land" failure the handshake exists to prevent. So degraded hooks go quiet rather than guessing — the recall surfaces skip entirely and stay network-free until a later turn's refresh succeeds.

The MCP side has the same problem in a harder shape: the headers helper that stamps each MCP connection with the project namespace is started with the plugin's own install directory as its working directory, not the project. It recovers the real project directory through a chain — an explicit project-dir variable if the harness sets one, else the parent process's working directory (the parent is the session, and its cwd is the project), else a per-session cache file a hook recorded. With no project signal at all it sends auth-only headers and lets the server apply the key's default namespace rather than scatter memories into a namespace named after the plugin's version directory.

## Injection surface 1: the session briefing

One query-less, header-scoped briefing call returns a layered view — any waiting session handoff, pinned memories, durable facts, how-to procedures, and recent activity — already ranked server-side, plus a scope header naming the ancestor chain the namespace inherits from. The hook renders it as one read-only block:

```
<memini-context project="acme/phoenix" read-only>
Scope: acme/phoenix ← acme(4)
Handoff waiting (not loaded — fetch to resume):
- [main] (2026-09-09, from claude-code, 212 lines): "execute stage 4" — memory_get 1a2b3c4d5e6f7a8b
Pinned:
- Deploys go through the staging cluster first — never straight to prod [m:9f21ab04]
Decisions & conventions:
- Queue backend is Postgres (SKIP LOCKED), not Redis — decided 2026-03 [m:4c77d1e8]
Recent activity:
- [3d] Refactored the retry loop in the worker pool [m:b0e4429a]
</memini-context>
```

Four details worth knowing:

- **A handoff is a pointer, not content.** A [handoff](../glossary.md) is the full fresh-session prompt a previous session wrote for this one — 100-300 lines, one live prompt per slot. Injecting it every session would swamp the budget and re-issue stale instructions, so the briefing carries only a line naming the slot, its provenance and the id that fetches it. It is listed first, because "what was I doing" is what a fresh session needs before any fact it might reason with, and it is exempt from the token budget on both layers: it is the one item whose absence a fresh session has no way to detect. Handoffs are likewise excluded from recall by default.
- **Token budget with a drop order.** The briefing has a token ceiling (default 600, enforced both server-side and as a client fallback). When it overflows, whole sections are dropped from the tail first: recent, then procedures, then facts. Pinned is the curated top-of-mind set and is never dropped whole — as a last resort its lowest-ranked bullets are trimmed. Any trim, on either layer, is announced with a visible truncation footer.
- **Skip on unchanged content.** SessionStart can fire more than once per session (startup, then resume, clear, or compact). When the briefing is byte-identical to what was already injected, re-injecting only spends tokens, so it is skipped — except right after a compaction, where the original injection was summarized away with the rest of the context and the skip's premise is false. Resume keeps the skip: its context is intact.
- **The directive follows the fire source.** A fresh context (startup, clear) gets the standing save-policy instruction; a resume gets nothing (the transcript replay already carries it); a compaction gets only a short "flush unsaved facts" recovery nudge.

SessionStart is also where one-time hygiene lives: it warns once on stderr about removed env vars still exported in a shell rc (`MEMINI_URL`, `MEMINI_TOKEN`, `MEMINI_MCP_URL`, `MEMINI_NAMESPACE_SCOPE` — all silently ignored everywhere else; see [env vars](../reference/env-vars.md)).

## Injection surface 2: per-prompt recall

The prompt is the query. Before the model sees each user prompt, the hook searches memory with the user's actual words, so "what did we decide about auth tokens" recalls the auth decision before the model starts answering — something a file-path query can never surface.

This surface is strictly cache-only and fails closed:

- **Degraded means silent.** No usable cached handshake (none at all, or one older than an hour), no recall, no network, no output. It self-heals when a later turn refreshes the cache.
- **Bounded wait.** The search gets a recall budget (`MEMINI_RECALL_BUDGET_MS`, two seconds by default); past it the request is aborted and the prompt proceeds without recalled memories.
- **Prompt-shape gates.** Prompts that start with `/`, `!`, or `#` are commands to the harness, not questions, and are skipped; so are empty prompts and prompts under twelve characters ("yes", "continue" — steering, not queries). Very long prompts are truncated to a head before querying: the head carries the intent, and a pasted stack trace makes a terrible semantic query. The length is the server-resolved setting `prompt_query_max_chars` (default 2000; `0` sends the whole prompt), set like any other [behavior setting](../reference/env-vars.md#4-behavior-settings-layered-server-data).
- **The counter bumps before the gates.** A per-session prompt counter drives the injection cooldown windows, and it advances on every prompt — including the short and slash-prefixed ones that never recall — so a run of steering turns cannot freeze the cooldown into forever-dedupe.

Hits already in context (injected by the briefing, a previous prompt, or a pre-tool block) are excluded while their cooldown windows are open, so the top-k is spent on memories the context does not yet hold.

**Authorship marker.** On this surface and the next, a bullet from a memory whose [authorship](./write-path.md#authorship-who-wrote-a-memory) is `captured` or `imported` carries ` [captured]` or ` [imported]` just before its `[m:…]` handle, so the model can tell a fact someone chose to save from text that was recorded automatically:

```
- (0.71) Staging deploys need the VPN profile loaded first [captured] [m:7e3a91c2]
```

Agent-written memories render unmarked, and so does every hit from a server that predates authorship. Existing memories get the marker too (rows with no stored authorship read as `captured` when they look like a capture). It costs a few tokens per marked item. Only the Claude Code, Codex and Cursor hooks show it, because they share this renderer; the other integrations (hermes, opencode, pi, openclaw, the Open WebUI filter) render their own bullets and do not, and the session briefing shows no marker either.

## Injection surface 3: pre-tool context

Before a file tool runs, the hook queries memory by file path — "Edit on internal/auth.go" — and injects what is known about that file. By default only the file-content tools trigger it (Read, Write, Edit, MultiEdit); the hook is wired to a wider event set that includes Glob and Grep, but those are excluded from the default allowlist because pattern-derived queries are near-zero-signal and each one costs a server embed and rerank. At most three files per tool call are queried.

Two mechanisms keep a burst of edits from spamming the context:

- **A per-file call gate.** After a real search for a file, further touches of the same file within the gate window (default 90 seconds) skip the server call entirely — the file was just recalled and its memories are already in context. The gate tracks the last _call_, not the last injection, and a gated skip never refreshes it, so a file cannot be starved forever.
- **A fingerprint plus a latch.** Each injection is fingerprinted from the served memories' identities (not their rendered text), so serving the same set again is suppressed as a duplicate. The first unchanged re-serve is deliberately let through to the client-side filter — so an in-place content update, which hashes differently, can still resurface — and only that unchanged pass latches the id into server-side exclusion, freeing a result slot on later calls.

The latch has a stated blind spot: once an id is latched into server-side exclusion, a _content update_ to that memory stays invisible on this surface until its cooldown windows lapse (default 30 minutes or three prompts, whichever is later) — the server never returns it, so the client-side content-aware filter never gets the chance to notice the change.

## The citation check

A memory can cite the code it is about: a repository-relative path with a quote or a symbol (see [the write path](./write-path.md#the-pipeline-in-order)). In the prompt and pre-tool hooks, for hits from the project's own namespace, the hook looks for the cited quote (or, with no quote, the cited symbol as a whole word) in the cited file under the git top level of the working directory. Whitespace differences in the quote are ignored, and line numbers are not used: code moves, and a quote that moved is still true.

The check is bounded so it can never slow a prompt down:

| limit                             | value        |
| --------------------------------- | ------------ |
| citations read per hook run       | 8            |
| file size                         | under 256 KB |
| total file-read time per hook run | 50 ms        |

A file it cannot check within those limits is skipped, never reported as a miss. It reads only regular files whose real path (symlinks followed) stays inside the repository, so a FIFO or a device cannot block the hook and a link cannot point it outside the checkout.

When the quote or symbol is not in the file, or the file is gone, the hook appends exactly `[cited text not found in <path>; verify before relying on this]` to that item, and the block gains one line asking the agent to call `memory_validate` if it confirms or disproves the item:

```
<!-- an item marked [cited text not found …] cites text that is not in this repository's copy of that file; it may be stale or about another repository. If you confirm or disprove it, call memory_validate with the id from its [m:…] -->
```

With a read-only key the marker is shown and that line is not, since the agent could not act on it. The hook writes nothing to the server: a missing quote only marks, and the [verdict](./recall.md#verdicts-confirmed-and-invalid) is left to the agent.

Not checked: hits inherited from other namespaces or links (their citations would be read in the wrong repository), anything when the session is outside a git repository, and the session briefing. One caveat: a namespace shared by several repositories has its citations checked in whichever repository the hook runs in, so a marker there may be a false alarm.

## Turn capture and echo suppression

On each Stop, the hook extracts the session's latest user→assistant turn from the transcript and stores it as an episodic memory marked as a turn capture, tagged with the session id. Each side is truncated under server-resolved caps (defaults: one thousand characters of user text, three thousand of assistant text), with any cut visibly marked, and the write is deduplicated on the assistant message id so repeated Stop firings of one turn store at most once.

A turn just captured is still sitting in the live context, so three layers keep it from echoing straight back in:

1. **A server-side fresh-turn window**: recall hides just-captured turns by default.
2. **A client-side filter**: the recall hooks drop any turn-capture hit younger than thirty minutes, catching captures written before a resume or clear rolled the session id.
3. **Per-session exclusion**: every recall the hooks issue excludes rows tagged with this session's id — checkpoints and digests included.

`include_fresh_turns` on `memory_recall` opts back in, for the rare "what did I just say" query. See [MCP tools](../reference/mcp-tools.md).

Stop also writes a short-lived working-tier checkpoint distilled from the buffered tool events, so a long session does not lose its tail to a crash. At SessionEnd the final episodic digest supersedes that checkpoint — one durable "what I did this session" record instead of two overlapping ones.

Every one of these writes (turn captures, Stop checkpoints, the PreCompact copy and the SessionEnd digest) is stored with the authorship `captured`, which the server infers from the turn format and the hooks' id prefixes; pre-compact digests are recognized the same way. So none of them can arrive pinned, handoff-tagged or with a caller-set importance of 0.75 or more (see [what automatic writes cannot do](./write-path.md#what-automatic-writes-cannot-do)). The same goes for the legacy inline `<memory>` blocks Stop scrapes from assistant messages: each block is sent as `captured` and stored once per session, not again on every later Stop that re-reads the transcript.

## Settings: who wins

Every behavioral knob — thirty-one of them, covering capture, recall, injection budgets, cooldowns, and nudges — resolves the same way: a local env override beats the server-merged value (per-key setting over global default) beats the built-in default. The env override is a debug lever and it **silently wins**: nothing in normal operation tells you a forgotten `export MEMINI_RECALL=0` in a shell rc is why recall stopped. The one surface that reveals it is `/memini:status`, which runs a live handshake and prints every setting with its provenance:

```
SETTINGS
  recall                       off                    <- env (overriding server)
  recall_limit                 3                      (default)
  inject_briefing_max_tok      800                    <- server (global)
  capture_turns                on                     (default)
```

An `<- env (overriding server)` row is the tell. The full knob list is in [env vars](../reference/env-vars.md).

## Known limitations

- **Codex's MCP namespace is static.** Codex configures the bundled MCP server with a fixed header-from-env mapping — there is no equivalent of the dynamic per-connection headers helper Claude Code runs — so under Codex the MCP tools' namespace comes from `MEMINI_NAMESPACE` (or the key's default), not from per-project resolution. The Codex _hooks_ still resolve per-project; only the MCP transport is pinned.
- **Cursor's MCP namespace is static, localhost-only by default.** Plugin-bundled MCP config does not interpolate `${env:...}` (the literal placeholder is sent as the bearer and rejected) — only dashboard-set plugin variables substitute there. The bundled entry is a bare `http://localhost:8080/mcp`; auth or a remote URL goes through a user-scope `~/.cursor/mcp.json` override, where `${env:...}` works. No `headersHelper` equivalent exists, so per-project resolution applies to the hooks' REST traffic only.
- **Cursor has no per-prompt recall, and its file recall arrives after the tool.** `beforeSubmitPrompt` can return only `continue` and `user_message`, so the prompt hook does not search there (it only advances the prompt counter); a bundled always-apply rule (`plugin/rules/memini.mdc`) asks the agent to call `memory_recall` at the start of a task instead. `preToolUse` has no output that reaches the model when the tool is allowed, so the file-recall script runs from `postToolUse`, whose `additional_context` is injected after the tool result.
- **Cursor's `sessionEnd` fires on window close**, after shell teardown, so the final session digest can be skipped — the rolling Stop checkpoints bound the loss. Transcript-dependent features (turn capture, inline `<memory>` extraction, the auto-save nudge) stay Claude-only: Codex's transcript is unstable by contract, Cursor's is not Claude Code's JSONL, and Cursor's stop `followup_message` would auto-submit the nudge as a user message.
- **Pin changes need `/reload-plugins` on the MCP side.** Hooks pick up a new or changed pin on their next handshake, but Claude Code resolves MCP headers only when the server connects — until the plugin reconnects, the MCP tools keep writing to the old namespace while the hooks use the new one. That split is exactly what `memini doctor` diagnoses.
- **The pre-tool latch blind spot**, described above: a content update to a latched memory stays invisible on the pre-tool surface until its cooldown windows lapse.
- **Degraded mode is silent by design.** When the handshake fails, the recall hooks do nothing and say nothing (SessionStart prints one stderr notice; the per-prompt and pre-tool hooks just skip). Set `MEMINI_DEBUG=1` to see every hook's decision on stderr.

For where recalled memories come from and how they are ranked, see [recall](./recall.md); for where writes land, [namespaces](./namespaces.md) and [scoping](../scopes.md); for what happens to a captured turn over time, [lifecycle](./lifecycle.md).

## Source map

- `plugin/hooks/hooks.claude.json` — the seven Claude Code events; `plugin/hooks/hooks.codex.json` — the seven Codex events; `plugin/hooks/hooks.cursor.json` — the six Cursor events in Cursor's native camelCase format, commands addressed via `${CURSOR_PLUGIN_ROOT}`; `plugin/hooks/hooks.copilot.json` — the seven GitHub Copilot CLI events (no `PreToolUse`; file recall runs from `PostToolUse`), commands addressed via `$COPILOT_PLUGIN_ROOT`, loaded through `plugin/.github/plugin/plugin.json`. Deliberately not named `hooks.json`: Claude Code loads that default path in addition to the manifest-declared one, so a file there would run every hook twice. The Codex file's top level accepts only `description` and `hooks` — Codex parses it into a `deny_unknown_fields` struct, so a `"//"` comment key rejects the entire file at startup; Claude Code keeps loading its file but warns `hooks.json: unknown key "//" ignored`, so neither file carries one. Each Codex handler also carries a `commandWindows` invoking `node` directly: Codex runs hook commands through `cmd.exe /C` on Windows, which cannot execute the POSIX `scripts/run.sh`. Claude Code has no equivalent field, so `hooks.claude.json` stays on `run.sh`.
- `plugin/.mcp.json` — the Claude Code MCP registration: `${MEMINI_BASE_URL:-http://localhost:8080}/mcp` (flat expansion; the `/mcp` suffix lives outside the braces) plus the `headersHelper` shell snippet. `plugin/.mcp.codex.json` — the static Codex form (`env_http_headers`). `plugin/.mcp.cursor.json` — the static Cursor form: a bare fixed localhost URL (plugin-bundled MCP config does not interpolate `${env:...}`; auth/remote via a user-scope `~/.cursor/mcp.json` override).
- `plugin/scripts/session-start.mjs` — briefing fetch, budget/drop order, unchanged-hash skip, directive selection, removed-vars warning, `migrateOverrideToPin`.
- `plugin/scripts/user-prompt-submit.mjs` — prompt-shape gates, counter bump, cooldown exclusion. `plugin/scripts/pre-tool-use.mjs` — tool allowlist, per-file gate, `pretoolFingerprint`, the latch. `plugin/scripts/stop.mjs` — `captureTurn`, stop checkpoint, `autoSaveReasonFor`. `plugin/scripts/pre-compact.mjs`, `plugin/scripts/session-end.mjs`, `plugin/scripts/post-tool-use.mjs` — checkpoints, digest supersession, event buffering. `plugin/scripts/mcp-headers.mjs` — the headers helper.
- `plugin/scripts/_shared.mjs` — `getSessionContext`, `getBriefing` (header-scoped `GET /v1/namespaces/briefing`), `filterFreshTurnEchoes`, `postInjected` (the telemetry beacon), `renderRecallLines` (bullets plus the citation check). `stop.mjs` keeps the fingerprints of the inline `<memory>` blocks it has posted in the session's capture state (`inlineExtracted`), so each block is sent once per session.
- `packages/memini-client/src/enforce/render.ts` — `formatRecallHit` (the bullet, the ` [captured]` / ` [imported]` marker and the `[m:…]` handle). `packages/memini-client/src/citations.ts` — `checkHitCitations`, `citationTextFound`, `citeMissingMarker`, `CITE_MISSING_NOTICE`, and the limits `CITE_MAX_PER_INVOCATION`, `CITE_MAX_FILE_BYTES`, `CITE_READ_BUDGET_MS`.
- `packages/memini-client/src/` — the shared core bundled into the plugin as `_client.gen.mjs`: `handshake.ts` (`performHandshake`, `readCachedHandshake`, `HANDSHAKE_TTL_MS`), `facts.ts` (`gatherFacts`, `factsFingerprint`), `session.ts` (`resolveHarnessCwd`, `processCwd`), `settings.ts` (`BEHAVIOR_KNOBS`, `effectiveSetting`), `bootstrap.ts`, `capture.ts` (`buildTurnCapture`).
