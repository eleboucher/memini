---
name: capture
description: Pause or resume memini's automatic capture (turn capture, checkpoints, session digests, the auto-save nudge) for this project or this session, or show whether it is paused. Use when the user asks to stop recording, go off the record, or resume recording. Recall keeps working while paused.
---

# capture (memini)

Resolve this skill's directory and run:

```sh
"<skill-directory>/../../scripts/run.sh" "<skill-directory>/../../scripts/capture.mjs" <pause|resume|status>
```

On Windows, `run.sh` is not executable; run `node "<skill-directory>/../../scripts/capture.mjs"` instead.

Run it from the project directory. With no argument it prints the status.

- `pause` stops automatic capture for every session in this project on this
  machine, until `resume`. The project is the git remote when there is one,
  else the git toplevel, else the directory.
- `pause --session <id>` pauses one session only and ends with it. It needs
  the host's session id: on Claude Code that is `${CLAUDE_SESSION_ID}`. If
  that still reads as a placeholder here (Codex, Cursor), session scope is
  not available; use project scope and tell the user.
- `resume` clears the project pause; `resume --session <id>` clears the
  session pause. The output says when the other scope is still paused.

While paused the hooks store nothing on their own: no turn capture, no Stop or
PreCompact checkpoint, no session digest, no tool-event buffering, and no
auto-save nudge. Recall and the session briefing are unchanged. The pause is a
local flag file, so it does not reach other machines or other clients.

It does not stop explicit saves: `memory_remember` still stores what it is
given. While capture is paused, do not call `memory_remember` or
`memory_update` unless the user asks for that specific save.

For one sentence rather than a whole stretch of work, the user can wrap text in
`<private>…</private>` instead; the hooks strip it before capturing.
