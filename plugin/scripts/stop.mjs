#!/usr/bin/env node
// Stop hook. Two jobs:
//   1. Write a short-lived (working tier, 24h) checkpoint distilled from the
//      buffered tool events so a long session doesn't lose its tail. Unlike
//      SessionEnd it does NOT delete the buffer — the session may continue and
//      SessionEnd writes the durable digest.
//   2. Auto-save nudge: an event-aware heuristic (evaluateAutoSave). Once per
//      MEMINI_AUTO_SAVE_INTERVAL user messages it may block the agent and ask it
//      to persist durable facts via the memini memory_remember MCP tool — but it
//      SUPPRESSES the nudge when the model already saved this window, DEFERS
//      trivial windows (fewer than MEMINI_AUTO_SAVE_MIN_EVENTS buffered tool
//      events) until the interval doubles, and ANCHORS a real nudge in the
//      session's actual files/commands. On by default; opt out with
//      MEMINI_AUTO_SAVE=0.
//
// SubagentStop is deliberately left unwired: Stop fires only for the main
// agent, so subagent sessions never trigger a nudge.
//
// Modes (argv). Claude Code wires this script twice on Stop:
//   --decision  the synchronous hook: only job 2, the one thing that may block
//               the agent. No server write.
//   --capture   an async hook: only job 1 and the other server writes (turn
//               capture, legacy <memory> blocks, the retry-queue flush), so
//               the agent never waits on them. It hands the payload to a
//               detached copy of itself and exits, because the host kills
//               async hooks that are still running when a non-interactive
//               session ends.
//   (none)      both, in one process, in the order they always ran. Codex and
//               Cursor use this.

import fs from "node:fs";
import crypto from "node:crypto";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";
import {
  readStdin,
  parseJSON,
  getSessionContext,
  hostKind,
  cacheKeys,
  payloadSessionId,
  payloadCwd,
  writeSessionCwd,
  postRemember,
  readSessionEvents,
  buildSessionDigest,
  readSaveState,
  writeSaveState,
  readCaptureState,
  writeCaptureState,
  scanTranscriptStats,
  evaluateAutoSave,
  renderAutoSaveNudge,
  parseMemoryBlocks,
  extractAssistantText,
  extractLastTurn,
  readTranscript,
  buildTurnCapture,
  stripPrivate,
  gateTurnCapture,
  capturePaused,
  envEnabled,
  flushRetryQueue,
  DEBUG,
} from "./_shared.mjs";

// How many scraped <memory> block fingerprints the capture state keeps. A
// fingerprint dropped from this list lets a later Stop post that block again,
// so the bound is sized for a long session's blocks rather than a short one's.
const MAX_INLINE_EXTRACTED = 4096;

const DETACHED = process.argv.includes("--capture-detached");
const CAPTURE_ONLY = DETACHED || process.argv.includes("--capture");
const DECISION_ONLY = !CAPTURE_ONLY && process.argv.includes("--decision");

/**
 * Re-run this script's capture half as a detached process fed the same
 * payload. Returns false when that could not be started, and the caller then
 * captures in this process instead.
 */
function handOffCapture(raw) {
  try {
    const child = spawn(process.execPath, [fileURLToPath(import.meta.url), "--capture-detached"], {
      detached: true,
      stdio: ["pipe", "ignore", "ignore"],
      windowsHide: true,
    });
    child.on("error", () => {});
    child.stdin.on("error", () => {});
    child.stdin.end(raw);
    child.unref();
    return true;
  } catch {
    return false;
  }
}

/**
 * Decide whether to block the agent with an auto-save nudge. Returns a reason
 * string to block with, or null to pass through. Never throws. The decision is
 * an event-aware heuristic (evaluateAutoSave): it scans the transcript once for
 * user-message and memory-save counts, reads the buffered tool events, and folds
 * them against the persisted save-state. It suppresses when the model already
 * saved, defers trivial windows, and anchors a real nudge in the session's
 * files/commands. The auto_save switch, interval, and min-events knobs come from
 * the resolved session context (env override > server setting > default).
 */
function autoSaveReasonFor(payload, sessionId, project, ctx) {
  if (!ctx.setting("auto_save").value) return null; // opt-out
  if (payload.stop_hook_active) return null; // loop guard: already in a save cycle
  const tp = payload.transcript_path;
  if (!tp) return null;
  let raw;
  try {
    raw = fs.readFileSync(tp, "utf8");
  } catch {
    return null; // unreadable transcript → never block
  }
  const stats = scanTranscriptStats(raw);
  const events = readSessionEvents(sessionId);
  const state = readSaveState(sessionId);
  const interval = Math.max(1, ctx.setting("auto_save_interval").value || 10);
  const minEvents = Math.max(0, ctx.setting("auto_save_min_events").value ?? 3);
  const result = evaluateAutoSave({ state, stats, events, now: Date.now(), interval, minEvents });

  // Persist the re-baseline (baseline/suppress/nudge) if the heuristic asked for
  // one. Spread the existing state so other fields survive. defer/none carry no
  // nextState, so the deltas keep growing.
  if (result.nextState)
    writeSaveState(sessionId, { ...(state || {}), ...result.nextState, updatedAt: new Date().toISOString() });

  if (result.action !== "nudge") return null;

  const prior = state && typeof state.lastSavedCount === "number" ? state.lastSavedCount : 0;
  const msgs = stats.userMessages - prior;
  let nudgeCtx = { msgs, files: [], commands: [], failedCommands: [] };
  if (result.variant === "specifics") {
    // Anchor on the fresh events only (a null digest → empty anchors).
    const digest = buildSessionDigest(result.fresh, project);
    if (digest)
      nudgeCtx = { msgs, files: digest.renderedFiles, commands: digest.commands, failedCommands: digest.failedCommands };
  }
  return renderAutoSaveNudge(result.variant, nudgeCtx);
}

/**
 * Capture the session's latest user→assistant turn as an episodic memory, so
 * Claude gets the same automatic per-turn recall layer opencode has (via its
 * session.idle hook). On by default; opt out with MEMINI_CAPTURE_TURNS=0.
 * Deduped on the assistant message id stored in the save-state, so the repeated
 * Stop firings of one turn write at most once. Never throws.
 */
async function captureTurn(payload, sessionId, project, ctx, hostTurn) {
  if (!ctx.setting("capture_turns").value) return;
  // A save cycle (the agent re-run after an auto-save block) isn't a real user
  // turn — skip it so we don't capture the nudge handling as conversation.
  if (payload.stop_hook_active) return;
  if (!hostTurn && !payload.transcript_path) return;
  // "unknown" is the defensive fallback for a payload with no session id. A
  // capture tagged with it shares one exclusion bucket with every other
  // unknown-id session (pre-tool-use excludes by exact session_id match), so
  // cross-session turns would echo into each other. No identity → no capture.
  if (!sessionId || sessionId === "unknown") return;
  const turn = hostTurn || extractLastTurn(readTranscript(payload.transcript_path));
  // The gate strips <private> spans, so the dedup key and the cut below only
  // ever see what may be stored.
  const gated = gateTurnCapture({
    capture: ctx.setting("capture").value,
    degraded: ctx.degraded,
    minCaptureChars: ctx.setting("min_capture_chars").value,
    userText: turn.userText,
    assistantText: turn.assistantText,
  });
  if ("skip" in gated) return;
  const { userText, assistantText } = gated;
  const assistantId = turn.assistantId;
  // Dedup key: the assistant message id when present, else a content hash — so a
  // transcript whose entries carry no id/uuid still can't re-capture the same
  // turn on every Stop firing.
  const dedupKey =
    assistantId || crypto.createHash("sha256").update(`${userText}\n${assistantText}`).digest("hex").slice(0, 16);
  const state = readCaptureState(sessionId);
  if (state.lastCapturedTurn === dedupKey) return; // already captured this turn
  // The bounds are server-resolved (capture_user_max_chars /
  // capture_assistant_max_chars), not baked in here: how much of a turn is
  // worth keeping is a property of the deployment's store and recall budget,
  // which the server knows and this hook does not. buildTurnCapture marks a cut
  // and never splits a character — see @memini/client's capture.ts. Note the
  // dedup key above is computed from the untruncated text, so changing a bound
  // can't re-capture a turn already stored.
  const body = buildTurnCapture(
    userText,
    assistantText,
    ctx.setting("capture_user_max_chars").value,
    ctx.setting("capture_assistant_max_chars").value,
  );
  const stored = await postRemember(body, project, {
    tier: "episodic",
    tags: ["turn-capture", project],
    metadata: { source: "turn_capture", session_id: sessionId, format: "turn" },
    queue: true,
  });
  // Re-read: the <memory> scrape may have written its own field meanwhile.
  if (stored !== null)
    writeCaptureState(sessionId, { ...readCaptureState(sessionId), lastCapturedTurn: dedupKey, updatedAt: new Date().toISOString() });
}

/**
 * A Codex turn without its transcript: the reply is the Stop payload's
 * last_assistant_message and the prompt is the one UserPromptSubmit set aside
 * for the same turn_id. Null when either is missing or they belong to
 * different turns.
 */
function codexTurn(payload, sessionId) {
  if (typeof payload.last_assistant_message !== "string") return null;
  const pending = readCaptureState(sessionId).pendingPrompt;
  if (!pending || typeof pending.text !== "string") return null;
  if (!payload.turn_id || pending.turnId !== payload.turn_id) return null;
  return { userText: pending.text, assistantText: payload.last_assistant_message, assistantId: payload.turn_id };
}

async function main() {
  const raw = await readStdin();
  if (CAPTURE_ONLY && !DETACHED && handOffCapture(raw)) return;
  const doCapture = !DECISION_ONLY;
  const doDecision = !CAPTURE_ONLY;
  const payload = parseJSON(raw) || {};
  // Transcript features (turn capture, inline <memory> scrape, the auto-save
  // nudge) stay Claude-only: Codex's transcript is outside its stable hook
  // contract, Cursor's is not Claude Code's JSONL, and Cursor's stop
  // followup_message would auto-submit the nudge as a user message.
  const claudeHost = hostKind(payload) === "claude";
  const sessionId = payloadSessionId(payload) || "unknown";
  // A server write tagged session_id:"unknown" shares one exclusion bucket
  // with every other unknown-id session (pre-tool-use excludes by exact
  // session_id match), so cross-session rows would echo into each other. No
  // identity → no server writes; local buffer bookkeeping is unaffected.
  const hasSessionIdentity = sessionId !== "unknown";
  // Every capture write needs a session identity; without one the capture half
  // has nothing to do.
  if (CAPTURE_ONLY && !hasSessionIdentity) return;
  const cwd = payloadCwd(payload);

  // Cache-first namespace + settings: a valid per-session handshake is reused;
  // only a miss (a session started while the server was down, or a 10-min TTL
  // lapse) pays a live handshake. Stop fires once per assistant turn, so this
  // is also what keeps the shared cache fresh for the network-free hot-path
  // hooks (Pre/PostToolUse) through a long session.
  // acceptStale: when that live handshake fails but an older one is on disk,
  // its namespace is used so the turn can be queued instead of dropped. Never
  // in a process that makes the auto-save decision on Claude Code: there a
  // failed handshake must keep meaning "env overrides and built-in defaults",
  // not settings from an hour-old handshake.
  // The detached capture process is not a child of the harness, so its parent
  // pid is no session's legacy cache key: it reads and writes the session key only.
  const keys = DETACHED ? { ppid: cacheKeys(payload).ppid } : cacheKeys(payload);
  const ctx = await getSessionContext({ cwd, ...keys, allowNetwork: "on-miss", timeoutMs: 2000, acceptStale: CAPTURE_ONLY || !claudeHost });
  const project = ctx.namespace;

  // Refresh this session's recorded project dir. Stop fires once per assistant
  // turn, so any session actually in use stays comfortably inside
  // SESSION_CWD_TTL_MS — which is what lets the TTL be short enough to bound
  // pid reuse without ever expiring under a live session. Claude-only: its
  // reader is the Claude MCP headersHelper, and Cursor's per-hook parent pids
  // would litter one orphan crumb per turn.
  if (claudeHost && doDecision) writeSessionCwd(process.ppid, cwd);

  const digest = buildSessionDigest(readSessionEvents(sessionId), project);

  if (DEBUG)
    console.error(`[memini] Stop project=${project} session=${sessionId} events=${digest?.count || 0}`);

  // Degraded: no handshake, so the server is unreachable and `project` is only
  // a local guess. Writing would stall the turn on timeouts or land rows where
  // recall does not look, so every server write below is skipped. The auto-save
  // nudge is local and still runs.
  // Capture paused (the capture skill): no server write and no nudge to save.
  const paused = capturePaused({ sessionId, facts: ctx.facts, cwd });
  const canWrite = doCapture && hasSessionIdentity && !ctx.degraded && !paused;

  // No buffered events → nothing to checkpoint; a bare marker is just noise.
  // session_digest off → no activity records at all (this checkpoint is the
  // crash-safety copy of the SessionEnd digest, so it goes with it).
  // Not queued on failure: the next Stop rewrites it, and a replay arriving
  // after the SessionEnd digest would bring back a checkpoint it superseded.
  if (digest && canWrite && ctx.setting("session_digest").value)
    await postRemember(digest.content, project, {
      tier: "working",
      tags: ["stop-checkpoint", project],
      id: `stop:${sessionId}`,
      summary: digest.summary,
      metadata: { source: "stop_checkpoint", session_id: sessionId },
    });

  // Legacy inline-block scrape (on by default; opt out with MEMINI_INLINE_EXTRACT=0):
  // back-compat fallback for sessions started under the old instruction that asked
  // for <memory> blocks in the reply text. New sessions save via the memory_remember
  // MCP tool directly; any block that still shows up here is persisted once per
  // session as a captured semantic fact.
  if (claudeHost && ctx.setting("inline_extract").value && canWrite && payload.transcript_path) {
    const transcript = readTranscript(payload.transcript_path);
    const assistantTexts = extractAssistantText(transcript);
    const allBlocks = [];
    for (const text of assistantTexts) {
      for (const mem of parseMemoryBlocks(stripPrivate(text))) {
        allBlocks.push(mem.content);
      }
    }
    if (DEBUG && allBlocks.length > 0)
      console.error(`[memini] Inline extraction: ${allBlocks.length} memory block(s) from transcript`);
    // The scrape rereads the whole transcript on every Stop, so remember which
    // blocks were already stored (by content fingerprint, in the save-state)
    // and post each one once per session.
    const scraped = new Set(readCaptureState(sessionId).inlineExtracted || []);
    let stored = false;
    for (const content of allBlocks) {
      const fp = crypto.createHash("sha256").update(content).digest("hex").slice(0, 16);
      if (scraped.has(fp)) continue;
      const saved = await postRemember(content, project, {
        tier: "semantic",
        tags: ["inline-extract", project],
        metadata: { source: "inline_extract", session_id: sessionId },
        // Scraped from reply text, not saved by a tool call: captured, so the
        // server's automatic-write rule applies (no pin, importance capped).
        authorship: "captured",
        queue: true,
      });
      if (saved === null) continue;
      scraped.add(fp);
      stored = true;
    }
    if (stored)
      writeCaptureState(sessionId, {
        ...readCaptureState(sessionId),
        inlineExtracted: [...scraped].slice(-MAX_INLINE_EXTRACTED),
        updatedAt: new Date().toISOString(),
      });
  }

  if (claudeHost && canWrite) await captureTurn(payload, sessionId, project, ctx);
  // Codex, opt-in: the turn comes from the hook payloads, never the transcript.
  if (canWrite && hostKind(payload) === "codex" && envEnabled("MEMINI_CODEX_CAPTURE_TURNS", false)) {
    const turn = codexTurn(payload, sessionId);
    if (turn) {
      await captureTurn(payload, sessionId, project, ctx, turn);
      // The prompt has served its turn; do not leave it on disk.
      const { pendingPrompt: _used, ...rest } = readCaptureState(sessionId);
      writeCaptureState(sessionId, rest);
    }
  }

  if (doDecision) {
    const reason = claudeHost && !paused ? autoSaveReasonFor(payload, sessionId, project, ctx) : null;
    if (reason) process.stdout.write(JSON.stringify({ decision: "block", reason }));
    else if (!claudeHost) process.stdout.write("{}");
  }

  // Writes queued while the server was unreachable, now that it answered.
  if (canWrite) await flushRetryQueue({ budgetMs: 3000 });
}

main().catch((e) => {
  if (DEBUG) console.error("[memini] Stop error:", e);
  if (!CAPTURE_ONLY && hostKind() !== "claude") process.stdout.write("{}");
});
