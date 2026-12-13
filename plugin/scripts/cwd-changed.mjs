#!/usr/bin/env node
// CwdChanged hook (Claude Code). Fires when a shell command in the main
// conversation changes the working directory.
//
// The cached handshake is matched by project, so a move inside one repository
// changes nothing. A move into another project used to be noticed by the next
// prompt or tool recall, which then paid for a handshake inside its 2 s
// budget; this does that handshake as soon as the directory changes, so the
// namespace and settings are already the new project's when recall next runs.
// The session's recorded directory (read by the MCP headers helper when it
// reconnects) follows too.
//
// The event cannot add context and this hook prints nothing. It runs as an
// async hook, so the shell command that triggered it never waits on it.

import { readStdin, parseJSON, getSessionContext, cacheKeys, writeSessionCwd, DEBUG } from "./_shared.mjs";

async function main() {
  const payload = parseJSON(await readStdin()) || {};
  const cwd = typeof payload.new_cwd === "string" && payload.new_cwd ? payload.new_cwd : payload.cwd;
  if (typeof cwd !== "string" || !cwd) return;
  // "stale": a cached entry for this project is kept as is; only an entry for
  // another project is replaced, by one live handshake. No entry at all means
  // the session never reached the server, and stays network-free.
  const ctx = await getSessionContext({ cwd, ...cacheKeys(payload), allowNetwork: "stale", timeoutMs: 2500 });
  writeSessionCwd(process.ppid, cwd);
  if (DEBUG) console.error(`[memini] CwdChanged cwd=${cwd} project=${ctx.namespace} source=${ctx.source}`);
}

main().catch((e) => {
  if (DEBUG) console.error("[memini] CwdChanged error:", e);
});
