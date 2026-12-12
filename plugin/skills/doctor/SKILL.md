---
name: doctor
description: Run read-only memini store and namespace diagnostics. Requires the local memini binary.
---

# doctor (memini)

First verify `memini` is available on `PATH`. If not, say this workflow requires
the local memini binary and point the user to the repository installation docs.
Do not substitute an MCP call.

Run `memini doctor` and explain its namespace, read-set, store-health, and
warning output. `memini doctor` is read-only. Do not run `--fix --yes` without
separate explicit authorization; `--fix` alone is only a preview.

What the output covers:

- **Namespace resolution** for writes versus recall. A mismatch means writes
  land where recall does not look; the usual fix is `MEMINI_DEFAULT_NAMESPACE`.
- **Per-namespace memory counts**. A catch-all namespace (`default`,
  `openclaw`) that has ballooned usually comes from a bulk import collapsing
  many sources into one pool; `memini namespace split` separates it.
- **The effective read set**: a NAMESPACE/ORIGIN/TIERS table of every namespace
  a plain recall or briefing draws from — the namespace itself (`primary`), each
  ancestor in its path (`ancestor`, nearest first), the personal namespace when
  `MEMINI_HOME` is set (`home`), and stored links (`link`). Ancestor, home and
  link legs only carry durable tiers (semantic, procedural); episodic and
  working memories never cross a namespace boundary. This answers "why does
  recall see or miss X".
- **Warnings**. `MEMINI_HOME` unset means `visibility: "personal"` writes error
  and no personal leg merges in. A link to a namespace with no memories yet is
  a note, not a warning.

Explain each warning plainly and give its suggested fix. The `--fix` chain also
backfills missing confidence on legacy durable memories so they enter the
demote lifecycle.
