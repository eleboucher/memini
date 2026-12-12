---
name: status
description: Show memini connection health, effective settings, namespace provenance, and read set. Use for configuration or recall diagnostics.
---

# status (memini)

Resolve this skill's directory, then run its bundled script without assuming a
global plugin path:

```sh
"<skill-directory>/../../scripts/run.sh" "<skill-directory>/../../scripts/status.mjs"
```

On Windows, `run.sh` is not executable; run `node "<skill-directory>/../../scripts/status.mjs"` instead.

Pass `--json` when machine-readable output is requested (every setting's value
and source, the namespace provenance, a `degraded` flag). This command is
read-only and redacts secrets, so its output is safe to paste into an issue.

It runs a live handshake and prints these sections: NAMESPACE (the effective
namespace and how it was resolved — `server:pin`, `server:remote`, `env`, or a
`local-…` degraded guess — plus any active pin), IDENTITY, CONNECTION, SETTINGS
(each behavioral setting with its source; the source column is what reveals a
forgotten `MEMINI_*` export overriding the server), SERVER, READ SET, and
WARNINGS.

Lead with the effective namespace and the warnings; the rest is reference.
Explain each warning in plain language with its fix rather than echoing the
table:

- `global-namespace-pin`: `MEMINI_NAMESPACE` overrides the server for every
  repository on this machine that has no pin. Point at the namespace skill: a
  server-side pin beats the environment.
- `degraded-mode`: the server was unreachable, so the namespace is a local
  guess and every setting is a built-in default. Recall and capture are both
  failing, not just slow.
- `cwd-split`: this command's directory and the directory the MCP tools resolve
  from have different git facts, so hooks and MCP tools may target different
  namespaces.
