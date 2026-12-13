#!/usr/bin/env node
// SessionEnd hook. Distills the session's buffered tool events into a single
// dense episodic digest ("what I did this session: edited X/Y, ran Z"), so
// SessionStart can surface it next time. Writes nothing when no events were
// buffered (a bare end marker is content-free and only pollutes recall).
// Deletes the buffer and the other per-session files first, either way.

import {
  readStdin,
  parseJSON,
  getSessionContext,
  cacheKeys,
  payloadSessionId,
  payloadCwd,
  postRemember,
  postSupersede,
  readSessionEvents,
  buildSessionDigest,
  deleteSessionBuffer,
  deleteSessionCwd,
  deleteCachedHandshake,
  deleteLastRecallState,
  deleteInjectedState,
  stripPrivate,
  capturePaused,
  setCapturePaused,
  DEBUG,
} from "./_shared.mjs";

async function main() {
  const payload = parseJSON(await readStdin()) || {};
  const sessionId = payloadSessionId(payload) || "unknown";
  const cwd = payloadCwd(payload);
  const reason = payload.reason || "unknown";

  // Local work first, network last. The host gives SessionEnd very little time
  // (Claude Code about 1.5 s, Codex 1 to 3 s) and kills the hook when it runs
  // out, so everything that must happen for the NEXT session to be correct is
  // done from local files before the first request is sent. The digest POST
  // below is best-effort: when it is cut off, the Stop hook's stop:<sessionId>
  // checkpoint from the last turn is what remains of this session.
  const events = readSessionEvents(sessionId);
  // Cache only: the namespace and settings this session has been running on.
  const keys = cacheKeys(payload);
  let ctx = await getSessionContext({ cwd, ...keys, allowNetwork: "never" });

  deleteSessionBuffer(sessionId); // always, even when no digest is written
  deleteLastRecallState(sessionId); // one of the other per-session state files
  deleteInjectedState(sessionId); // ditto — injected-id state dies with the session
  // A session-scoped capture pause ends with its session; read it first.
  const paused = capturePaused({ sessionId, facts: ctx.facts, cwd });
  setCapturePaused("session", { sessionId }, false);

  // Drop this session's recorded project dir AND its cached handshake. A pid is
  // not a durable identity — the OS recycles them, Windows especially fast — so
  // leaving either record behind means a later, unrelated session that inherits
  // the same pid could read it and target the WRONG repo's namespace/settings.
  // Deleting on a clean exit closes that window entirely; only a crash leaves a
  // record behind, and those are bounded by their TTLs (SESSION_CWD_TTL_MS /
  // HANDSHAKE_TTL_MS).
  deleteSessionCwd(process.ppid);
  deleteCachedHandshake(keys.ppid);
  if (keys.legacyPpid !== undefined) deleteCachedHandshake(keys.legacyPpid);

  // No buffered events → nothing to digest; a bare end marker is just noise.
  // No session identity → no write either: a digest tagged session_id:"unknown"
  // shares one exclusion bucket with every other unknown-id session, so
  // cross-session rows would echo into each other.
  if (events.length === 0 || sessionId === "unknown" || paused) return;

  // The cache had lapsed (or never existed): one live handshake, not persisted
  // because the session is over.
  if (!ctx.handshake)
    ctx = await getSessionContext({ cwd, allowNetwork: "always", noPersist: true, timeoutMs: 2000 });
  const project = ctx.namespace;

  const digest = buildSessionDigest(events, project);

  if (DEBUG)
    console.error(
      `[memini] SessionEnd project=${project} session=${sessionId} reason=${reason} events=${digest?.count || 0}`,
    );

  // session_digest off → the operator does not want activity records at all.
  if (digest && ctx.setting("session_digest").value) {
    await postRemember(digest.content, project, {
      tier: "episodic",
      tags: ["session-marker", project],
      id: `session-end:${sessionId}`,
      summary: digest.summary,
      metadata: {
        session_id: sessionId,
        reason,
        files: digest.files,
        commands: digest.commands.map((c) => stripPrivate(c)),
      },
    });
    // Supersede the stop:<sessionId> row the Stop hook emitted this session —
    // identical content when Stop fired on this same final turn, a stale partial
    // checkpoint otherwise; either way the long-lived digest replaces it.
    // postSupersede is a no-op when the target is missing (404 → null), so
    // always call it.
    await postSupersede(`stop:${sessionId}`, `session-end:${sessionId}`, project);
  }
}

main().catch((e) => {
  if (DEBUG) console.error("[memini] SessionEnd error:", e);
});
