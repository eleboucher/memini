---
name: namespace
description: Show, set, clear, or migrate memini namespace pins with provenance. Use when project memories resolve to the wrong namespace.
---

# namespace (memini)

Resolve this skill's directory and run:

```sh
"<skill-directory>/../../scripts/run.sh" "<skill-directory>/../../scripts/namespace.mjs" <arguments>
```

On Windows, `run.sh` is not executable; run `node "<skill-directory>/../../scripts/namespace.mjs"` instead.

No arguments shows the namespace and provenance. A namespace argument pins this
project server-side; `--clear` removes its pin; `--migrate` migrates legacy
overrides. Pins require a reachable server and beat `MEMINI_NAMESPACE`.

Pins live on the memini server, keyed by the project's git remote and/or
toplevel path, so a pin follows the user across machines and every client (the
hooks, the MCP tools, the `memini` CLI) resolves the same namespace from it.
The scope is the project, not the session: two sessions open in the same
repository share the pin. A pin beats `MEMINI_NAMESPACE` on purpose — a globally
exported variable would otherwise pin every repository on the machine and make
this command do nothing where it is needed most.

When the server is unreachable the command says so. The offline escape hatch is
to export `MEMINI_NAMESPACE=<ns>` as a machine-local override until the server
is back.

After setting or clearing a pin, always tell the user two things:

1. The hooks pick it up on their next invocation (the per-session handshake
   cache is invalidated when the pin changes).
2. The MCP tools keep the old namespace until they reconnect, and until then
   hooks and tools point at different namespaces. In Claude Code, tell the user
   to run `/reload-plugins`. In Codex, MCP configuration is established for a
   thread, so tell the user to start a new thread (or restart Codex). In Cursor,
   the namespace header comes from the user's own MCP configuration.

## `--migrate`

Most projects never need it: session start already migrates a matching entry of
the retired `~/.config/memini/overrides.json` to a pin the first time that
project's handshake succeeds. `--migrate` does every entry at once. It prints a
`key -> namespace -> status` table with status `migrated`, `already-pinned`
(an existing pin is left alone), or `failed`. Only when no row failed is the
file renamed to `overrides.json.migrated`; it is never rewritten or deleted,
because older clients may still read it. It also prints any older
`tenantRoots`/`template` config found in `~/.config/memini/config.json`, which
cannot be translated automatically: recreate it as `namespace_prefix` on the
relevant API keys or as per-project pins. That file is only read.

The status skill reports the effective namespace, its source, and any active
pin; check there first when a project's namespace looks wrong.
