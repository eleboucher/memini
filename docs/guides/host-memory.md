# memini and a host's own memory

Several agent hosts now keep a memory of their own. Run one next to memini and the agent gets two sets of remembered context at the start of a session, and two places where a fact can be saved, with nothing keeping them in step. A correction made in one is not seen by the other.

The short answer: when memini's plugin or integration is installed for a host, turn the host's memory off. The sections below say what each host's memory does, whether it is on by default, how to turn it off, and what memini adds. Each was checked against the host's documentation or source in December 2026; hosts change this often, so check again if a setting below does not exist.

| Host        | Native memory                       | On by default          | Turn it off                                                                            |
| ----------- | ----------------------------------- | ---------------------- | -------------------------------------------------------------------------------------- |
| Claude Code | auto memory                         | yes, in local sessions | `/memory` toggle, `"autoMemoryEnabled": false`, or `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1` |
| Codex       | memories                            | no                     | leave `[features] memories` unset or `false`                                           |
| oh-my-pi    | `memory.backend`                    | no (`off`)             | `memory.backend: off`                                                                  |
| Open WebUI  | Memory (Settings → Personalization) | yes, for the instance  | **Memories** in Settings → Features (admin), or `ENABLE_MEMORIES=False`                |

## What memini adds over all of them

Each native memory lives with one host, and usually on one machine. memini is a server, usually deployed once (on Kubernetes with the Helm chart, behind HTTPS) with each laptop's plugins pointing at it through `MEMINI_BASE_URL` and `MEMINI_API_KEY`: the same memories are recalled from Claude Code, Codex, Cursor, opencode, Pi, OpenClaw, Hermes and Open WebUI, on any machine that reaches it. On top of that it has namespaces per project with a personal home namespace merged into every recall ([scopes](../scopes.md)), memories that age, get promoted or expire by tier ([tiers](../tiers.md)), keys per person or agent for a shared team server ([API keys](../api-keys.md)), handoffs from one session to the next ([handoffs](../handoffs.md)), and an activity log of what was recalled and written.

## Claude Code: auto memory

Claude Code writes notes it decides are worth keeping (your role and preferences, corrections, project decisions) to `~/.claude/projects/<project>/memory/`: one topic file per memory and a `MEMORY.md` index. The first 200 lines of `MEMORY.md` (at most 25 KB) are loaded at the start of every session; the topic files are read on demand. All worktrees of one repository share the directory, and it stays on that machine.

It is on by default in local sessions. With the memini plugin installed, the plugin's session-start briefing and prompt recall cover the same ground, so turn auto memory off in one of three ways:

- run `/memory` in a session and switch auto memory off, which writes `"autoMemoryEnabled": false` to `~/.claude/settings.json`;
- set `"autoMemoryEnabled": false` in a project's `.claude/settings.json` to turn it off for that project only;
- set `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1` in the environment, which overrides the setting for that session.

Turned off, Claude Code stops reading and writing the directory; the files stay. To bring them into memini first, send them from the laptop that holds them to your server, using the same `MEMINI_BASE_URL` and `MEMINI_API_KEY` the plugin uses:

```sh
memini import --source claude-code-memory --namespace <your-project-namespace> --dry-run \
  --remote "$MEMINI_BASE_URL" ~/.claude/projects/<project>/memory
```

then run it again without `--dry-run`. `--token` defaults to `MEMINI_API_KEY`. Each topic file becomes one durable memory and `MEMORY.md` is skipped; re-running skips unchanged files. `--namespace` is required: use the namespace the plugin resolves for that project (`/memini:status` shows it). If memini runs as a single binary on the same machine, drop `--remote` to write to the local store directly; a local import embeds each record, so it then needs `MEMINI_EMBED_BASE_URL`. See [import and export](../operations/import-export.md).

## Codex: memories

When enabled, Codex summarizes past threads once they have been idle for some hours, consolidates the summaries into files under its home directory (`~/.codex` unless `CODEX_HOME` says otherwise), and adds a short memory summary to every new thread's instructions, pointing the model at the rest. It is off by default: the `memories` feature flag defaults to `false`.

If you turned it on, turn it off in `~/.codex/config.toml`:

```toml
[features]
memories = false
```

`[memories] use_memories = false` stops the injection and `generate_memories = false` stops new threads from being summarized, if you want to keep the feature flag on. memini has no importer for Codex's memory files.

What memini adds for Codex specifically: the plugin's hooks recall on each prompt and write the session digest at the end of the session, rather than summarizing a thread hours later, and the memories are shared with your other hosts.

## oh-my-pi: `memory.backend`

oh-my-pi has one memory backend at a time, chosen by `memory.backend` in `~/.omp/config.yml` or the **Memory** tab of its settings: `off` (the default), `local` (summaries and lessons generated from past sessions, per project), `hindsight` (a remote Hindsight server), `mnemopi` (a local SQLite store) or `sharpshooter` (project decision files). The memini Pi extension is not a backend; it adds its own tools and recall on top, so a backend left on runs alongside it.

With the memini extension installed, keep or set:

```yaml
memory:
  backend: off
```

Switching a backend off does not delete what it stored, and nothing moves between backends or into memini.

## Open WebUI: Memory

Open WebUI's Memory feature is on for the instance by default (`ENABLE_MEMORIES`, default `True`), and each user switches it on under **Settings → Personalization**. When on, stored memories are added to the prompt (`ENABLE_MEMORY_SYSTEM_CONTEXT`, default `True`), and with native function calling the model gets tools to add, change, search and delete them.

With the memini filter installed, turn **Memories** off in the **Chats** section of **Settings → Features** (admin section), or set `ENABLE_MEMORIES=False`. That hides Personalization, blocks the memory endpoints and stops memories reaching the model. To turn it off for some users only, use the **Memories** permission under **Features** in **Settings → Groups**. The [Open WebUI integration](../../integrations/openwebui/README.md) says the same.

What memini adds here: one store shared with the coding agents, namespaces per user or team (the filter's `scope_by_user` valve), and memories that expire or get promoted instead of accumulating as a flat list.
