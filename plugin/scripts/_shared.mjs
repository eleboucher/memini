// Shared utilities for the memini plugin's hook scripts.
//
//   - getSessionContext: the single per-invocation entry point — resolves the
//     namespace + behavioral settings via the server handshake (or a cached
//     one, or local derivation when the server is unreachable).
//   - readStdin:        drain stdin to a UTF-8 string
//   - postJSON/getJSON: REST helpers with bearer-token + namespace headers
//   - postSearch:       POST /v1/search and return {hits, degraded, note}
//   - postRemember:     POST /v1/memories
//   - postSupersede:    POST /v1/memories/{id}/supersede (tombstone)
//   - debug:            gated by MEMINI_DEBUG=1
//
// Hooks are .mjs (not .ts) so they run in plain `node` without a build step.

import { join } from "node:path";
import { homedir, tmpdir } from "node:os";
import crypto from "node:crypto";
import fs from "node:fs";

// The shared client core (packages/memini-client), bundled to a committed,
// dependency-free ESM file so these hooks keep running under a bare `node` with
// no install step. Regenerate with `mise run build-client`.
//
// The injection-enforcement primitives (packages/memini-client/src/enforce/)
// live in the same bundle: identity hashing, the windowed seen/cooldown
// predicate and its state algebra, token budgeting, recall rendering, and the
// telemetry payload builder. They are pure — the file I/O, env, and transport
// adapters around them stay in this file — and their semantics are pinned by
// packages/memini-client/vectors/enforcement.json.
import {
  readBootstrap,
  assertBearerTransportSafe,
  gatherFacts,
  resolveNamespace,
  performHandshake,
  lookupCachedHandshake,
  writeCachedHandshake,
  deleteCachedHandshake,
  invalidateAllHandshakes,
  HANDSHAKE_STALE_MAX_MS,
  BEHAVIOR_KNOBS,
  effectiveSetting,
  writeSessionCwd,
  deleteSessionCwd,
  buildTurnCapture,
  stripPrivate,
  envRecallBudgetMs,
  recallAttemptTimeoutMs,
  gateTurnCapture,
  // enforce/ — identity
  isContentHash,
  injectedIdentity,
  pretoolFingerprint,
  briefingContentHash,
  // enforce/ — seen state
  normalizeInjectedState,
  recordInjected,
  mergeInjectedStates,
  injectedSuppressed,
  cooldownIds,
  pretoolExcludeIds,
  // enforce/ — budget
  approxTokens,
  fitByTokens,
  // enforce/ — render
  RECALL_DETAIL_HEADER,
  escapeMeminiTags,
  truncate,
  memoryHandle,
  formatRecallHit,
  recallHitTruncated,
  recallDropFooter,
  briefingDropFooter,
  // enforce/ — telemetry
  injectedReport,
  // citations — mark-only check of recalled memories
  checkHitCitations,
  newCitationBudget,
  citeMissingMarker,
  CITE_MISSING_NOTICE,
} from "./_client.gen.mjs";

export {
  writeSessionCwd,
  deleteSessionCwd,
  buildTurnCapture,
  stripPrivate,
  gateTurnCapture,
  deleteCachedHandshake,
  invalidateAllHandshakes,
  isContentHash,
  injectedIdentity,
  pretoolFingerprint,
  briefingContentHash,
  recordInjected,
  injectedSuppressed,
  cooldownIds,
  pretoolExcludeIds,
  approxTokens,
  fitByTokens,
  RECALL_DETAIL_HEADER,
  escapeMeminiTags,
  truncate,
  memoryHandle,
  formatRecallHit,
  recallHitTruncated,
  recallDropFooter,
  briefingDropFooter,
  injectedReport,
  checkHitCitations,
  newCitationBudget,
  citeMissingMarker,
  CITE_MISSING_NOTICE,
};

export const DEBUG = process.env["MEMINI_DEBUG"] === "1";

// Client identification sent with every handshake (logging/diagnostics only).
const CLIENT_NAME = "memini-claude-plugin";

/**
 * Resolve everything a hook needs — namespace, provenance, and behavioral
 * settings — once per hook invocation, via the server handshake.
 *
 *   allowNetwork:
 *     "always"  — always POST a live handshake; write the cache on success.
 *                 (SessionStart: the one hook that does the network round-trip.)
 *     "on-miss" — use a valid cached handshake; otherwise POST a live one and
 *                 write the cache on success. (Stop / PreCompact / SessionEnd.)
 *     "never"   — use a valid cached handshake ONLY; never touch the network.
 *                 (PostToolUse — the hot path, kept network-free so a live
 *                 handshake can never race or add latency to a tool call.)
 *     "stale"   — like "never", but a cached handshake is accepted up to
 *                 HANDSHAKE_STALE_MAX_MS old, so recall keeps working between
 *                 two refreshes that are more than the TTL apart (a long
 *                 turn, a pause before the next prompt). The one case that
 *                 touches the network: a cached entry exists but belongs to
 *                 another project (the session changed directory outside a
 *                 repository, or into another one) — then one live handshake,
 *                 bounded by timeoutMs, replaces it. No entry at all stays
 *                 network-free. (UserPromptSubmit / PreToolUse.)
 *
 * `ppid` is the cache key (hookCacheKey: derived from the session id).
 * `legacyPpid`, when given, is the harness pid the cache used to be keyed by:
 * it is read as a fallback (entries written before the key changed, and the
 * ones the MCP headers helper writes) and written alongside, because the
 * headers helper has no hook payload and can only look up by pid.
 *
 * Cache policy: on a live handshake SUCCESS we ALWAYS writeCachedHandshake; on
 * ANY failure we write nothing — the ABSENCE of a cache entry is itself the
 * degraded signal a later hook reads (see `never`, above). `noPersist: true`
 * suppresses that write so a read-only diagnostic (/memini:status) can force a
 * fresh live handshake without mutating the session's cached entry underneath
 * the hooks that own it.
 *
 * The returned `setting(wireKey)` resolves a behavioral knob with provenance:
 * a local MEMINI_* env override beats the server-merged value beats the
 * built-in default (exactly effectiveSetting's precedence). Returns
 * { namespace, source, degraded, facts, handshake, boot, setting }.
 *
 * `acceptStale: true` is for hooks that queue their writes (see "Write retry
 * queue" below). When "on-miss" finds no fresh entry and the live handshake
 * fails, or "never" finds no fresh entry, a cached handshake up to
 * HANDSHAKE_STALE_MAX_MS old is used instead of degrading, so the hook still
 * has the server's namespace to queue under. In the "on-miss" case the server
 * is then marked down for this process and queueable writes go straight to
 * the queue.
 */
export async function getSessionContext({ cwd, ppid, legacyPpid, allowNetwork = "on-miss", timeoutMs, noPersist = false, acceptStale = false, env = process.env } = {}) {
  const boot = readBootstrap(env);
  const facts = gatherFacts(cwd, env);

  const live = async () => {
    // performHandshake runs the plaintext-bearer guard OUTSIDE its own
    // try/catch, so a guard throw (MEMINI_REQUIRE_HTTPS + plaintext + a
    // secret) surfaces here rather than as a silent undefined. A hook must
    // never crash, and refusing to send the bearer is exactly the degraded
    // outcome the guard asks for — so treat the throw as a handshake failure
    // and fall through to local derivation.
    try {
      return await performHandshake(boot, facts, {
        timeoutMs: timeoutMs ?? 2500,
        clientName: CLIENT_NAME,
      });
    } catch {
      return undefined;
    }
  };

  const cached = (maxAgeMs) => {
    const got = lookupCachedHandshake(ppid, cwd, facts, { env, maxAgeMs });
    if (got.result || legacyPpid === undefined) return got;
    const legacy = lookupCachedHandshake(legacyPpid, cwd, facts, { env, maxAgeMs });
    return legacy.result || got.miss === "absent" ? legacy : got;
  };
  const liveAndPersist = async () => {
    const fresh = await live();
    if (fresh) serverSeenUp = true;
    if (fresh && !noPersist) {
      writeCachedHandshake(ppid, cwd, facts, fresh, env);
      if (legacyPpid !== undefined) writeCachedHandshake(legacyPpid, cwd, facts, fresh, env);
    }
    return fresh;
  };

  let hs;
  if (allowNetwork === "never") {
    hs = cached().result;
    if (!hs && acceptStale) hs = cached(HANDSHAKE_STALE_MAX_MS).result;
  } else if (allowNetwork === "stale") {
    const got = cached(HANDSHAKE_STALE_MAX_MS);
    hs = got.result;
    if (!hs && got.miss === "project") hs = await liveAndPersist();
  } else if (allowNetwork === "always") {
    hs = await liveAndPersist();
  } else {
    // "on-miss"
    hs = cached().result ?? (await liveAndPersist());
    if (!hs && acceptStale) {
      hs = cached(HANDSHAKE_STALE_MAX_MS).result;
      if (hs) serverDown = true;
    }
  }

  const resolved = resolveNamespace(boot, facts, hs);
  const serverSettings = hs?.settings;

  const setting = (wireKey) => {
    const knob = BEHAVIOR_KNOBS.find((k) => k.wireKey === wireKey);
    if (!knob) throw new Error(`getSessionContext: unknown behavior knob "${wireKey}"`);
    return effectiveSetting(knob, serverSettings, env);
  };

  // Install this process's REST timeout, so a server that pushes
  // request_timeout_ms (e.g. a deployment running a slow cross-encoder reranker)
  // actually widens the window postJSON/getJSON wait in. Module-level state is
  // honest here rather than sneaky: a hook is a one-shot process with exactly
  // one session context, and getSessionContext is the documented single entry
  // point every hook calls before any REST call. The alternative — threading a
  // timeout through four wrappers and every call site — is noise for no
  // behavioral difference. Precedence is effectiveSetting's:
  // MEMINI_TIMEOUT_MS > server > built-in default.
  requestTimeoutMs = setting("request_timeout_ms").value;

  // Same module-level-state rationale as requestTimeoutMs above: one hook
  // process, one session context, and getSessionContext is the documented single
  // entry point every hook calls before any REST call. `=== true` is deliberate
  // — a handshake that omits the field (an older server) must leave this false.
  readOnlyCredential = hs?.identity?.read_only === true;

  return {
    namespace: resolved.namespace,
    source: resolved.source,
    degraded: resolved.degraded,
    facts,
    handshake: hs,
    boot,
    timeoutMs: requestTimeoutMs,
    setting,
  };
}

/** Drain stdin to a UTF-8 string. */
export async function readStdin() {
  let s = "";
  for await (const chunk of process.stdin) s += chunk;
  return s;
}

/**
 * Safe JSON.parse that returns null on failure.
 * Hooks must not crash the agent because of malformed input.
 */
export function parseJSON(s) {
  try {
    return JSON.parse(s);
  } catch {
    return null;
  }
}

// The REST client's transport is read once, here, from the same bootstrap the
// handshake uses: MEMINI_BASE_URL (no MEMINI_URL alias), MEMINI_API_KEY (no
// MEMINI_TOKEN alias), MEMINI_HOME. The plaintext-bearer guard is the bundle's
// assertBearerTransportSafe — one shared implementation, with the broadened
// accept-1/true/yes/on parsing of MEMINI_REQUIRE_HTTPS.
const boot = readBootstrap();

// How long postJSON/getJSON wait on one call. Seeded from the transport layer
// (MEMINI_TIMEOUT_MS, else the built-in default) so a REST call made before any
// handshake still has a sane bound, then re-resolved by getSessionContext once
// the server's merged settings are known — see the note there.
//
// This MUST stay above the server's own MEMINI_RERANK_TIMEOUT. The server bounds
// a slow reranker and degrades to composite order so recall never fails on the
// reranker's account; a client that hangs up first never receives that fallback
// and gets nothing at all. These hooks used to hardcode 5s against a server that
// would happily spend 10s reranking, which is exactly that bug.
let requestTimeoutMs = boot.timeoutMs;

function authHeaders(extra) {
  const h = { "Content-Type": "application/json", ...(extra || {}) };
  if (boot.apiKey) h["Authorization"] = `Bearer ${boot.apiKey}`;
  if (boot.homeEnv) h["X-Memini-Home"] = boot.homeEnv;
  return h;
}

// --- Read-only credential ------------------------------------------------
//
// Set from the handshake identity by getSessionContext. This is NOISE CONTROL,
// not a security boundary: the server refuses a read-only credential's writes
// with 403 no matter what this says. Skipping them here is what keeps an
// unattended agent from POSTing a capture every turn, eating a 403, and logging
// it to stderr forever — which reads to an operator as "memory is broken".
//
// Defaults to false, and a handshake that omits identity.read_only leaves it
// false: absent means "writable", never "skip". Guessing the other way would
// make the client silently stop saving against a server older than the field.
let readOnlyCredential = false;

// Read-shaped POSTs, mirroring isReadRequest's allowlist in
// internal/api/rest/readonly.go. Kept in sync by hand — the cost of drifting is
// only that a permitted read gets skipped locally (a visible loss of results),
// never that a write escapes, because the server gate is authoritative.
const READ_SHAPED_POSTS = new Set(["/v1/search", "/v1/answer", "/v1/handshake"]);

/**
 * Whether a POST to `path` must be skipped because this session's credential is
 * read-only. Compares the path without query string or trailing slash.
 */
function skipAsReadOnly(path) {
  if (!readOnlyCredential) return false;
  const clean = String(path).split("?")[0].replace(/\/+$/, "");
  return !READ_SHAPED_POSTS.has(clean);
}

/**
 * POST JSON to memini, reporting the HTTP status alongside the parsed body so
 * a caller can tell "the server rejected this request shape" (a 400 — worth
 * retrying without the offending field) from transport failure (status 0).
 * `json` is null on any non-2xx or error. Never throws.
 */
async function postJSONStatus(path, body, namespace, timeoutMs = requestTimeoutMs) {
  if (skipAsReadOnly(path)) {
    // Deliberately silent at default verbosity: for a read-only credential this
    // is expected steady state, and one line per turn is exactly the noise this
    // exists to remove. Status 0 matches the transport-failure shape callers
    // already handle, so no caller needs to learn a new outcome.
    if (DEBUG) console.error(`[memini] skipping POST ${path}: read-only credential`);
    return { status: 0, json: null };
  }
  try {
    assertBearerTransportSafe(boot.baseUrl, boot.apiKey);
  } catch (e) {
    // Refusing to send the bearer is not an outage: never queued for retry.
    console.error(`[memini] POST ${path} failed:`, e?.message || e);
    return { status: 0, json: null };
  }
  try {
    const res = await fetch(`${boot.baseUrl}${path}`, {
      method: "POST",
      headers: authHeaders({ "X-Memini-Namespace": namespace }),
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(timeoutMs),
    });
    if (!res.ok) {
      // Degrade but never silently: a swallowed 401/500 on a capture or recall
      // looks like "memory isn't working" with nothing to debug. The response
      // body stays DEBUG-only on stderr; a 400's is kept on the result so a
      // caller can tell an unknown body field from any other refusal.
      const t = DEBUG || res.status === 400 ? await res.text().catch(() => "") : "";
      console.error(`[memini] POST ${path} -> ${res.status}${DEBUG && t ? `: ${t.slice(0, 200)}` : ""}`);
      const out = { status: res.status, json: null, retryable: res.status >= 500 };
      if (res.status === 400) out.error = t;
      return out;
    }
    serverSeenUp = true;
    return { status: res.status, json: await res.json() };
  } catch (e) {
    console.error(`[memini] POST ${path} failed:`, e?.message || e);
    // `retryable` marks the two outcomes the retry queue takes: the request
    // never got an answer (network error, timeout), or the server answered 5xx.
    return { status: 0, json: null, retryable: true };
  }
}

/**
 * rejectsField reports whether res is a 400 whose error names `field` as an
 * unknown body field: what a server older than that field answers.
 */
function rejectsField(res, field) {
  if (res?.status !== 400 || typeof res.error !== "string") return false;
  let msg = res.error;
  try {
    const parsed = JSON.parse(msg);
    if (typeof parsed?.error === "string") msg = parsed.error;
  } catch {}
  return msg.includes(`unknown field "${field}"`);
}

/**
 * POST JSON to memini. `namespace` is sent as X-Memini-Namespace. Returns
 * parsed JSON on 2xx, null otherwise. Never throws — hooks must not crash
 * the agent.
 */
export async function postJSON(path, body, namespace, timeoutMs = requestTimeoutMs) {
  return (await postJSONStatus(path, body, namespace, timeoutMs)).json;
}

/**
 * POST /v1/search and return { hits, degraded, note }.
 *
 * `hits` is an array of {content, summary, score, memory, tier} ([] on
 * failure). `degraded`/`note` pass through the server's degradation signal —
 * "keyword_only" + a prose note when the query embed failed and results came
 * from the keyword leg alone — so callers can tell the model the results are
 * incomplete rather than a confident negative. Both are "" on a healthy
 * search and on transport failure (an unreachable server proves nothing
 * about the search pipeline).
 *
 * `minRankScore` (>= 0) sets a per-call floor on the FINAL composite score —
 * the score the response `score` field and the activity feed carry, and the one
 * the knob user sees in the UI. It is enforced SERVER-side via `min_rank_score`
 * (floored hits stay in the activity feed marked as filtered), so a server that
 * accepts it is authoritative and its result set is NOT re-filtered here. 0 /
 * unset disables it. A knob >= 1 is out of the server's valid range, so it is
 * clamped to a client-only floor (sent as nothing, filtered client-side). The
 * client-side filter is otherwise a compatibility fallback ONLY — it runs when
 * an older server 400s the `min_rank_score` field and the retry strips it.
 *
 * `excludeIds` drops specific memories server-side (e.g. ones already
 * injected into this session's context), freeing the top-k for hits the
 * context does not already carry. Trimmed to the server's 512-id cap,
 * most-recent kept. An older server that doesn't know the field 400s the
 * whole request — retried without it, degrading to "no server-side
 * dedupe" instead of "no recall at all".
 *
 * Every search asks for `response_format: "concise"` (progressive
 * disclosure): the server serves summary-or-boundary-cut content plus
 * `content_truncated` on cut memories, and the model pulls full text on
 * demand via memory_get using the rendered [m:id] handle.
 *
 * `maxTokens` (> 0) is the SERVER-enforced token budget (PR-F): sent as the
 * body's max_tokens, the server fills results in rank order until the
 * estimated cost would exceed it, drops the tail, and reports the count in
 * the response's `omitted` (returned here; 0 when absent). The caller keeps
 * its own fitByTokens trim as the old-server fallback and render-skeleton
 * guard — same knob, two layers.
 *
 * `deadline` (epoch ms, see recallDeadline) bounds the whole call including
 * the retry chain; once it passes the search is aborted and the result is
 * empty. Unset means only the request timeout applies.
 *
 * Old servers reject unknown body fields with a 400. The fallback chain
 * strips ONE field per retry, newest field first — min_rank_score, then
 * max_tokens, then exclude_ids, then response_format — degrading a search
 * to progressively older wire shapes instead of "no recall at all". A
 * stripped min_rank_score falls back to the client-side composite floor
 * below.
 */
export async function postSearch(query, namespace, { limit = 5, tiers, exclude, minRankScore, source, excludeIds, maxTokens, deadline } = {}) {
  const body = { query, limit, response_format: "concise" };
  if (tiers) body.tiers = tiers;
  // min_rank_score floors the FINAL composite score server-side. The server
  // rejects >= 1 as out of range, and store.ClientSettings.validate only
  // enforces >= 0, so a mis-set knob reaches here: clamp to client-only rather
  // than 400 every search.
  const rankFloorInRange = typeof minRankScore === "number" && minRankScore > 0 && minRankScore < 1;
  if (rankFloorInRange) body.min_rank_score = minRankScore;
  // source is the recall's "why" — recorded on the activity event so the feed
  // can show which integration asked. Passed through verbatim; the server never
  // validates it, so a future caller's unknown value is logged, not rejected.
  if (source) body.source = source;
  // exclude drops memories carrying any of these metadata key=value pairs, e.g.
  // {session_id} so a session's own captured digests aren't recalled back at it
  // while still in the live context.
  if (exclude && Object.keys(exclude).length) body.exclude_metadata = exclude;
  if (Array.isArray(excludeIds) && excludeIds.length) body.exclude_ids = excludeIds.slice(-MAX_RECALL_EXCLUDE_IDS);
  if (Number.isFinite(maxTokens) && maxTokens > 0) body.max_tokens = maxTokens;
  // One attempt of the chain below, bounded by what is left of `deadline`: the
  // budget covers the whole chain, and aborts the request rather than racing
  // it — a hook is a one-shot process, so a fetch left pending would keep it
  // (and the agent waiting on it) alive until the request timeout anyway.
  const search = () => {
    const timeoutMs = recallAttemptTimeoutMs(deadline, Date.now(), requestTimeoutMs);
    if (timeoutMs === 0) return { status: 0, json: null };
    return postJSONStatus("/v1/search", body, namespace, timeoutMs);
  };
  let res = await search();
  // Newer-than-server optional fields: an older server's DisallowUnknownFields
  // decoder 400s any request carrying one, so the chain above (doc comment)
  // strips one field per retry. A stripped min_rank_score is remembered so the
  // client-side composite floor below takes over for that response.
  let rankFloorStripped = false;
  if (res.status === 400 && body.min_rank_score !== undefined) {
    rankFloorStripped = true;
    delete body.min_rank_score;
    res = await search();
  }
  if (res.status === 400 && body.max_tokens) {
    delete body.max_tokens;
    res = await search();
  }
  if (res.status === 400 && body.exclude_ids) {
    delete body.exclude_ids;
    res = await search();
  }
  if (res.status === 400 && body.response_format) {
    delete body.response_format;
    res = await search();
  }
  if (!res.json || !Array.isArray(res.json.results)) return { hits: [], degraded: "", note: "", omitted: 0 };
  const resBody = res.json;
  // Composite-scale floor. The server enforces it when min_rank_score was sent
  // and accepted; the client re-filters ONLY as a fallback — the knob was
  // clamped to client-only (>= 1), or the retry stripped the field for an old
  // server. A server that enforced the floor is authoritative and not re-filtered.
  const serverEnforcedFloor = rankFloorInRange && !rankFloorStripped;
  const floor = typeof minRankScore === "number" && minRankScore > 0 && !serverEnforcedFloor ? minRankScore : 0;
  const hits = resBody.results
    .map((r) => ({
      content: r?.memory?.content || "",
      summary: r?.memory?.summary || "",
      score: typeof r?.score === "number" ? r.score : 0,
      memory: r?.memory || null,
      tier: r?.memory?.tier || "",
      // Provenance: "" for the project's own namespace, else the ancestor,
      // personal or link namespace the hit was inherited from. The citation
      // check reads only the project's own hits.
      from: typeof r?.from === "string" ? r.from : "",
      // Concise-wire markers, normalized onto the hit whether the server put
      // them on the memory (canonical) or the result wrapper (tolerated).
      content_truncated: r?.memory?.content_truncated === true || r?.content_truncated === true,
      ...(typeof r?.content_hash === "string" && r.content_hash ? { content_hash: r.content_hash } : {}),
    }))
    .filter((r) => r.score >= floor);
  return {
    hits,
    degraded: typeof resBody.degraded === "string" ? resBody.degraded : "",
    note: typeof resBody.note === "string" ? resBody.note : "",
    // How many ranked results the server's max_tokens budget dropped — the
    // count the hooks fold into their "[+N more]" drop footer (summed with
    // any client-side fitByTokens drops). 0 when absent: an old server (or an
    // unbudgeted call) reports nothing, and the wire omits the field when
    // everything fit.
    omitted: Number.isInteger(resBody.omitted) && resBody.omitted > 0 ? resBody.omitted : 0,
  };
}

/**
 * When a recall that blocks the agent must give up: now + the recall budget
 * (MEMINI_RECALL_BUDGET_MS, default 2 s). Undefined when the budget is 0
 * (disabled). The prompt and pre-tool hooks take it once at startup and pass
 * it to every search, so a slow or unreachable server costs a turn at most
 * the budget instead of the request timeout.
 */
export function recallDeadline(env = process.env, now = Date.now()) {
  const budget = envRecallBudgetMs(env["MEMINI_RECALL_BUDGET_MS"]);
  return budget > 0 ? now + budget : undefined;
}

// Server-side cap on exclude_ids per search; a longer list is rejected, so
// callers trim to the most recent before sending.
const MAX_RECALL_EXCLUDE_IDS = 512;

/**
 * How fresh a turn capture must be to count as "still part of this
 * conversation's live context" and be dropped from injection even when the
 * session-id exclusion misses it (resume/clear/compact roll the session id,
 * so old rows carry an id the exact-match exclusion can't name).
 */
export const TURN_ECHO_WINDOW_MS = 30 * 60 * 1000;

/**
 * Render recall hits as bullets, with the mark-only citation check: a hit from
 * this project's own namespace whose cited text is gone from the checkout under
 * `root` gets citeMissingMarker(path) appended to its line. Returns the lines
 * and the set of marked lines, so a caller can tell after fitByTokens whether a
 * marked line survived whole. Reads files only under `root` (undefined outside
 * a git repository: nothing is read) and sends nothing to the server.
 */
export function renderRecallLines(hits, labels, root, budget) {
  const lines = [];
  const marked = new Set();
  for (const h of hits) {
    const line = formatRecallHit(h, labels);
    if (!line) continue;
    const missing = checkHitCitations(h, root, budget);
    if (typeof missing === "string") {
      const m = `${line} ${citeMissingMarker(missing)}`;
      marked.add(m);
      lines.push(m);
    } else {
      lines.push(line);
    }
  }
  return { lines, marked };
}

/** Drop turn-format captures younger than the echo window from recall hits. */
export function filterFreshTurnEchoes(hits, now = Date.now()) {
  const freshCutoff = now - TURN_ECHO_WINDOW_MS;
  return (hits || []).filter(
    (h) => !(h?.memory?.metadata?.format === "turn" && Date.parse(h?.memory?.created_at || "") > freshCutoff),
  );
}

// formatRecallHit / RECALL_DETAIL_HEADER / recallHitTruncated (and the
// memoryHandle + drop-footer builders) live in the shared enforcement core —
// packages/memini-client/src/enforce/render.ts — re-exported above.

/**
 * GET JSON from memini. `namespace` is sent as X-Memini-Namespace. Returns
 * parsed JSON on 2xx, null otherwise. Never throws.
 */
export async function getJSON(path, namespace, timeoutMs = requestTimeoutMs, opts = {}) {
  try {
    assertBearerTransportSafe(boot.baseUrl, boot.apiKey);
    const res = await fetch(`${boot.baseUrl}${path}`, {
      method: "GET",
      headers: authHeaders({ "X-Memini-Namespace": namespace }),
      signal: AbortSignal.timeout(timeoutMs),
    });
    if (!res.ok) {
      // `quiet` is for probes whose failure is a legitimate answer rather than a
      // fault — e.g. /healthz behind an ingress that only routes /v1 and /mcp,
      // where a 404 means "not exposed", not "server down". Callers that probe
      // must not print an alarming line for an expected miss.
      if (!opts.quiet) console.error(`[memini] GET ${path} -> ${res.status}`);
      return null;
    }
    serverSeenUp = true;
    return await res.json();
  } catch (e) {
    if (!opts.quiet) console.error(`[memini] GET ${path} failed:`, e?.message || e);
    return null;
  }
}

/**
 * GET /v1/namespaces/briefing — a layered session-start summary
 * {namespace, facts, procedures, recent, pinned}. Returns null on failure.
 *
 * The route is header-scoped: there is NO namespace path segment — the
 * namespace rides in X-Memini-Namespace (getJSON sends it, along with the
 * bearer and X-Memini-Home, exactly like every other REST helper here). This
 * matches api/openapi.yaml and how integrations/pi and integrations/openclaw
 * call it. The old path-param form (/v1/namespaces/<ns>/briefing) does not
 * exist server-side; against a real deployment it fell through to the admin
 * UI's SPA catch-all, which 200s with HTML and made this helper silently
 * return null — SessionStart then injected only the memory directive, never
 * real briefing context.
 *
 * `opts` controls per-section caps. Each field is an int; omit (or 0) to use
 * the server default (5). Pass an explicit 0 to disable that section (REST
 * only — MCP can't distinguish omitted from zero).
 *
 * `opts.max_tokens` (> 0) is the SERVER-enforced briefing budget (PR-F),
 * sent as the ?max_tokens query param: the server fills whole items in
 * section order pinned → facts → procedures → recent, drops the tail, and
 * reports the count in the response's `omitted`. Old servers ignore unknown
 * query params (no fallback needed) and the caller's own token trim remains
 * the guard for them.
 */
export async function getBriefing(namespace, opts = {}) {
  const params = new URLSearchParams();
  // Progressive disclosure: ask for concise items (280-rune summaries with
  // content_hash identity); the model recovers full text via memory_get with
  // the rendered [m:id] handles. An old server ignores the unknown query
  // param and serves full content — no fallback needed.
  params.set("format", "concise");
  // A "per_section_default" opt acts as the catch-all; per-section fields
  // win when set. This matches the REST contract exactly.
  const fallback = opts.per_section_default ?? opts.perSection ?? 5;
  const pick = (v) => (Number.isInteger(v) && v > 0 ? v : fallback);
  params.set("per_section", String(fallback));
  if (Number.isInteger(opts.per_section_pinned) && opts.per_section_pinned >= 0) {
    params.set("per_section_pinned", String(opts.per_section_pinned));
  } else if (Number.isInteger(opts.pinned) && opts.pinned >= 0) {
    params.set("per_section_pinned", String(opts.pinned));
  } else {
    params.set("per_section_pinned", String(pick(opts.pinned)));
  }
  const setIf = (key, v) => {
    if (Number.isInteger(v) && v >= 0) params.set(key, String(v));
  };
  setIf("per_section_facts", opts.per_section_facts ?? opts.facts);
  setIf("per_section_procedures", opts.per_section_procedures ?? opts.procedures);
  setIf("per_section_recent", opts.per_section_recent ?? opts.recent);
  const maxTokens = opts.max_tokens ?? opts.maxTokens;
  if (Number.isInteger(maxTokens) && maxTokens > 0) params.set("max_tokens", String(maxTokens));
  // `timeoutMs` bounds the call for a caller with its own deadline (the
  // SubagentStart hook); unset, the request timeout applies.
  return getJSON(`/v1/namespaces/briefing?${params.toString()}`, namespace, opts.timeoutMs ?? requestTimeoutMs);
}

// --- Injection telemetry (POST /v1/activity/injected) ---------------------
//
// Each injection surface (briefing / prompt / pretool) reports what it served
// — and what it withheld — so the server's activity feed can show injection
// volume next to recall volume. Best-effort BY DESIGN: the beacon is bounded
// by its own tight abort, every failure is swallowed (a DEBUG-only stderr
// note), and it never writes to stdout — a telemetry hiccup must never crash,
// fail, or slow a hook beyond the bound, nor corrupt the hook's context
// payload. Hooks send it AFTER their stdout payload is fully composed and
// written, and AWAIT it before exiting: a hook is a short-lived process, so a
// true fire-and-forget request would die with it.

/**
 * The beacon's abort bound. Deliberately far below requestTimeoutMs: the
 * beacon rides after the hook's real work, so this window is the only latency
 * telemetry may ever add to a hook.
 */
export const INJECTED_BEACON_TIMEOUT_MS = 500;

// injectedReport (the pure beacon-payload builder) lives in the shared
// enforcement core — packages/memini-client/src/enforce/telemetry.ts —
// re-exported above. Only the transport below stays here.

/**
 * POST an injection report (see injectedReport) to /v1/activity/injected —
 * same base-url/API-key resolution and header building as every other REST
 * helper here; the server replies 204. Skips silently (no request) when the
 * report names no session or has nothing to report (no injected ids AND no
 * suppressed counts); callers gate on the inject_telemetry setting themselves,
 * since only they hold a session ctx. Never throws, never writes stdout.
 * Callers MUST await it before the hook process exits.
 */
export async function postInjected(report, { namespace, timeoutMs = INJECTED_BEACON_TIMEOUT_MS } = {}) {
  if (!report || !report.session_id) return;
  // /v1/activity/injected is a write, and this helper builds its own fetch
  // rather than going through postJSONStatus, so it needs the gate explicitly.
  // Telemetry is the most per-turn-chatty write there is, which makes it the
  // single biggest source of 403 noise for a read-only credential.
  if (skipAsReadOnly("/v1/activity/injected")) {
    if (DEBUG) console.error("[memini] skipping POST /v1/activity/injected: read-only credential");
    return;
  }
  const suppressedAny =
    report.suppressed && Object.values(report.suppressed).some((v) => Number.isFinite(v) && v > 0);
  if ((!Array.isArray(report.injected_ids) || report.injected_ids.length === 0) && !suppressedAny) return;
  try {
    assertBearerTransportSafe(boot.baseUrl, boot.apiKey);
    const res = await fetch(`${boot.baseUrl}/v1/activity/injected`, {
      method: "POST",
      headers: authHeaders({ "X-Memini-Namespace": namespace }),
      body: JSON.stringify(report),
      signal: AbortSignal.timeout(timeoutMs),
    });
    // 204 expected, body ignored. Unlike postJSONStatus, a non-2xx here is
    // DEBUG-only noise: telemetry must never make a sound recall wouldn't.
    if (!res.ok && DEBUG) console.error(`[memini] POST /v1/activity/injected -> ${res.status}`);
  } catch (e) {
    if (DEBUG) console.error(`[memini] POST /v1/activity/injected failed:`, e?.message || e);
  }
}

// --- Injection budget ----------------------------------------------------
//
// Per-hook env knobs let an operator shrink auto-injected context without
// changing code. Defaults match today's behavior; the existing tests +
// callers keep working unchanged. New knobs:
//
//   MEMINI_INJECT_BRIEFING_*        per-section caps for SessionStart
//   MEMINI_INJECT_BRIEFING_MAX_TOK  hard ceiling on briefing injection tokens
//   MEMINI_INJECT_PRETOOL_ITEMS     max items per file in PreToolUse
//   MEMINI_INJECT_PRETOOL_MAX_TOK   hard ceiling on per-tool injection tokens
//   MEMINI_INJECT_PRETOOL_MIN_SCORE floor on the final ranked composite score
//   MEMINI_INJECT_PRETOOL_TOOLS     pipe-separated tool allowlist
//   MEMINI_INJECT_LABELS            comma-separated label toggles: tier,
//                                   confidence, age, reason

/**
 * intEnv parses a positive integer env var (>= 0) and returns `default` when
 * unset or malformed. A negative value also falls back — env values are user
 * input and shouldn't crash a hook.
 */
export function intEnv(name, defaultValue) {
  const raw = process.env[name];
  if (raw == null || raw === "") return defaultValue;
  const n = Number.parseInt(raw, 10);
  if (!Number.isFinite(n) || n < 0) return defaultValue;
  return n;
}

/**
 * envEnabled parses a boolean env var with an explicit default. Unset/empty
 * falls back to `defaultOn`; "0", "false", "no", "off" (case-insensitive) are
 * false; anything else is true. Lets a feature ship default-on while staying
 * opt-out via MEMINI_FOO=0.
 */
export function envEnabled(name, defaultOn, env = process.env) {
  const raw = env[name];
  if (raw == null || raw === "") return defaultOn;
  return !/^(0|false|no|off)$/i.test(String(raw).trim());
}

/**
 * floatEnv parses a non-negative float env var and returns `default` when
 * unset or malformed. A generic parser (rank-score floors, etc.).
 */
export function floatEnv(name, defaultValue) {
  const raw = process.env[name];
  if (raw == null || raw === "") return defaultValue;
  const n = Number.parseFloat(raw);
  if (!Number.isFinite(n) || n < 0) return defaultValue;
  return n;
}

/**
 * listEnv parses a pipe- or comma-separated env var into a non-empty string
 * array (trimmed, lowercased). Empty / unset returns [].
 */
export function listEnv(name) {
  const raw = process.env[name];
  if (!raw) return [];
  return raw
    .split(/[|,]/)
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean);
}

/**
 * labelsEnv parses MEMINI_INJECT_LABELS into a Set of enabled labels.
 * Recognized: "tier", "confidence", "age", "reason". Empty/unset returns an
 * empty Set — the format helpers then skip every label.
 */
export function labelsEnv(name = "MEMINI_INJECT_LABELS") {
  return new Set(listEnv(name));
}

// approxTokens / fitByTokens live in the shared enforcement core —
// packages/memini-client/src/enforce/budget.ts — re-exported above.

/**
 * POST /v1/memories. Returns the saved Memory on success, null otherwise.
 *
 * Every hook write goes through here, so this is where <private> spans are
 * removed from the content and summary (stripPrivate). Content that is empty
 * once stripped is not sent at all.
 */
export async function postRemember(content, namespace, opts = {}) {
  content = stripPrivate(content);
  if (typeof content !== "string" || !content.trim()) return null;
  const body = { content, tier: opts.tier || "episodic" };
  if (opts.tags) body.tags = opts.tags;
  if (opts.summary) body.summary = stripPrivate(opts.summary);
  if (typeof opts.importance === "number") body.importance = opts.importance;
  if (opts.id) body.id = opts.id;
  if (opts.metadata) body.metadata = opts.metadata;
  // visibility: "project" (default, omitted) | "personal" | an ancestor
  // namespace name. Episodic/working writes are clamped to project
  // server-side regardless, so hooks that always write episodic (the
  // session/turn capture path) have no reason to set this — it exists for
  // callers (e.g. a future /remember command) that let the user choose.
  if (opts.visibility) body.visibility = opts.visibility;
  let send = body;
  if (opts.authorship) {
    send = { ...body, authorship: opts.authorship };
    if (!serverDown) {
      // A server older than the authorship field rejects it as an unknown
      // body field with a 400. Send the write again without it: the write
      // matters more than the label. Any other 400 is final.
      const first = await postJSONStatus("/v1/memories", send, namespace);
      if (rejectsField(first, "authorship")) send = body;
      else if (first.retryable) serverDown = true;
      else return first.json;
    }
  }
  if (opts.queue) return postOrQueue("/v1/memories", send, namespace, opts.queue);
  // An outage already seen in this process: do not wait out another timeout.
  if (serverDown) return null;
  return postJSON("/v1/memories", send, namespace);
}

/**
 * POST /v1/memories/{id}/supersede. Tombstones a memory so default recall
 * hides it; the row stays for the audit chain and is hard-deleted by the
 * sweeper after TombstoneTTL. `id` is percent-encoded because the
 * session-end / stop: prefixes carry `:`.
 */
export async function postSupersede(id, by, namespace, opts = {}) {
  const enc = encodeURIComponent(id);
  if (opts.queue) return postOrQueue(`/v1/memories/${enc}/supersede`, { by }, namespace, opts.queue);
  return postJSON(`/v1/memories/${enc}/supersede`, { by }, namespace);
}

// --- Write retry queue -------------------------------------------------------
//
// A capture write that fails because the server is unreachable (no answer, or
// a 5xx) is kept on disk and sent again by a later hook, instead of being
// lost. One JSON file per write in retry-queue/, mode 0600:
//   { v, base_url, namespace, path, body, queued_at }
// The bearer is never stored; a flush uses the current one, and only sends
// entries whose base_url is the server this process talks to.
//
// Opt-in per call (postRemember/postSupersede `queue`), because status 0 also
// means "skipped for a read-only credential" or "bearer refused over plaintext"
// and neither is an outage:
//   queue: true     enqueue when the attempt fails retryably
//   queue: "ahead"  enqueue first, send, then remove — for SessionEnd, which
//                   the host kills mid-request, so nothing after the request
//                   can be relied on to run
// A queued call returns { queued: true } so callers that treat non-null as
// "handled" do not send the same content again on the next turn.
//
// Bounds: RETRY_MAX_ENTRIES files and RETRY_MAX_BYTES in total, oldest dropped
// first; one write above RETRY_MAX_ENTRY_BYTES is not queued; entries older
// than RETRY_MAX_AGE_MS are dropped at the next flush. A write with a memory
// id replaces an older queued write for the same id.
//
// Concurrency: every step is one atomic filesystem operation. Enqueue writes a
// temp file and renames it in; a flush claims an entry by renaming it to
// <name>.sending-<pid>, and only the process whose rename succeeded sends it.
// A claim left by a killed flush is returned to the queue after
// RETRY_CLAIM_STALE_MS.

export const RETRY_MAX_ENTRIES = 200;
export const RETRY_MAX_BYTES = 1024 * 1024;
const RETRY_MAX_ENTRY_BYTES = 256 * 1024;
const RETRY_MAX_AGE_MS = 7 * 24 * 60 * 60 * 1000;
const RETRY_CLAIM_STALE_MS = 10 * 60 * 1000;

// Set once a request in this process got a 2xx: the proof a flush waits for.
let serverSeenUp = false;
// Set once a queueable write failed retryably, or the handshake did (see
// acceptStale): later queueable writes skip the attempt and its timeout.
let serverDown = false;
let retrySeq = 0;

/** Directory holding the queued writes. */
export function retryQueueDir() {
  return join(meminiCacheDir(), "retry-queue");
}

function retryKeyHash(path, namespace, body) {
  // Only writes that name a memory can be coalesced: the id is in the body
  // (an upsert) or in the path (a supersede).
  const id = typeof body?.id === "string" && body.id ? body.id : path !== "/v1/memories" ? path : "";
  if (!id) return crypto.randomBytes(4).toString("hex");
  return crypto.createHash("sha256").update(`${boot.baseUrl}\n${namespace}\n${path}\n${id}`).digest("hex").slice(0, 8);
}

/**
 * Queue one write. Returns the entry's path, or "" when it was not queued
 * (too large, or the filesystem refused). Never throws.
 */
export function enqueueWrite(path, body, namespace, now = Date.now()) {
  try {
    const dir = retryQueueDir();
    const data = JSON.stringify({
      v: 1,
      base_url: boot.baseUrl,
      namespace,
      path,
      body,
      queued_at: new Date(now).toISOString(),
    });
    if (Buffer.byteLength(data) > RETRY_MAX_ENTRY_BYTES) return "";
    fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
    const key = retryKeyHash(path, namespace, body);
    // Zero-padded time then sequence: a directory listing sorts oldest first,
    // and two writes queued by one hook keep their order.
    const name = `${String(now).padStart(15, "0")}-${String(retrySeq++).padStart(3, "0")}-${process.pid}-${key}.json`;
    const tmp = join(dir, `.tmp-${process.pid}-${retrySeq}`);
    fs.writeFileSync(tmp, data, { mode: 0o600 });
    fs.renameSync(tmp, join(dir, name));
    let entries = fs.readdirSync(dir).filter((n) => n.endsWith(".json")).sort();
    // A newer write for the same memory replaces the queued one.
    for (const n of entries) {
      if (n !== name && n.endsWith(`-${key}.json`)) fs.rmSync(join(dir, n), { force: true });
    }
    entries = entries.filter((n) => n === name || !n.endsWith(`-${key}.json`));
    const sizes = entries.map((n) => {
      try {
        return fs.statSync(join(dir, n)).size;
      } catch {
        return 0;
      }
    });
    let total = sizes.reduce((a, b) => a + b, 0);
    for (let i = 0; i < entries.length - 1 && (entries.length - i > RETRY_MAX_ENTRIES || total > RETRY_MAX_BYTES); i++) {
      fs.rmSync(join(dir, entries[i]), { force: true });
      total -= sizes[i];
    }
    return join(dir, name);
  } catch (e) {
    if (DEBUG) console.error("[memini] enqueueWrite failed:", e?.message || e);
    return "";
  }
}

async function postOrQueue(path, body, namespace, mode) {
  if (skipAsReadOnly(path)) return null;
  if (mode === "ahead") {
    const entry = enqueueWrite(path, body, namespace);
    if (serverDown) return entry ? { queued: true } : null;
    const res = await postJSONStatus(path, body, namespace);
    if (res.retryable) {
      serverDown = true;
      return entry ? { queued: true } : null;
    }
    if (entry) fs.rmSync(entry, { force: true });
    return res.json;
  }
  if (!serverDown) {
    const res = await postJSONStatus(path, body, namespace);
    if (!res.retryable) return res.json;
    serverDown = true;
  }
  return enqueueWrite(path, body, namespace) ? { queued: true } : null;
}

/**
 * Send queued writes, oldest first. Runs only when this process has already
 * had a 2xx from the server, and stops at `budgetMs`, at `max` entries, or at
 * the first entry the server cannot take right now. Returns how many were
 * delivered. Never throws and never writes stdout.
 *
 * Per entry: 2xx removes it. A 400 on a write that carries the original time
 * (valid_from, which the flush adds) is sent once more without it, and without
 * its authorship label too when the 400 names authorship or valid_from as an
 * unknown field, for a server older than the fields. Any other 4xx removes
 * it, except 401/403 (a missing or wrong key in this one process says nothing
 * about the write) and 408/429 (the server is asking for a later attempt),
 * which stop the flush and keep the queue.
 */
export async function flushRetryQueue({ budgetMs = 2000, max = 20 } = {}) {
  let sent = 0;
  try {
    if (!serverSeenUp || serverDown || readOnlyCredential) return 0;
    const dir = retryQueueDir();
    let names;
    try {
      names = fs.readdirSync(dir).sort();
    } catch {
      return 0;
    }
    const now = Date.now();
    const deadline = now + budgetMs;
    for (const n of names) {
      // A claim whose owner died: back into the queue for a later flush.
      const claim = n.match(/^(.+\.json)\.sending-\d+$/);
      if (!claim) continue;
      try {
        if (now - fs.statSync(join(dir, n)).mtimeMs > RETRY_CLAIM_STALE_MS) fs.renameSync(join(dir, n), join(dir, claim[1]));
      } catch {}
    }
    for (const name of names) {
      if (!name.endsWith(".json")) continue;
      if (sent >= max || Date.now() >= deadline) break;
      const file = join(dir, name);
      const queuedAt = Number.parseInt(name.slice(0, 15), 10);
      if (Number.isFinite(queuedAt) && now - queuedAt > RETRY_MAX_AGE_MS) {
        fs.rmSync(file, { force: true });
        continue;
      }
      let entry;
      try {
        entry = parseJSON(fs.readFileSync(file, "utf8"));
      } catch {
        continue; // another flush took it
      }
      if (!entry || typeof entry.path !== "string" || !entry.path.startsWith("/v1/") || typeof entry.namespace !== "string") {
        fs.rmSync(file, { force: true });
        continue;
      }
      if (entry.base_url !== boot.baseUrl) continue; // queued for another server
      const mine = `${file}.sending-${process.pid}`;
      try {
        fs.renameSync(file, mine);
        // The claim's age is measured from now, not from when it was queued.
        fs.utimesSync(mine, new Date(), new Date());
      } catch {
        continue; // another flush claimed it first
      }
      const left = () => Math.max(1, Math.min(deadline - Date.now(), requestTimeoutMs));
      let body = entry.body;
      const stamped = entry.path === "/v1/memories" && body && typeof body === "object" && body.valid_from === undefined && typeof entry.queued_at === "string";
      if (stamped) body = { ...body, valid_from: entry.queued_at };
      let res = await postJSONStatus(entry.path, body, entry.namespace, left());
      // The label is dropped only for a server that names it, or the older
      // valid_from, as an unknown field: one that predates valid_from
      // predates authorship too.
      const unlabel = entry.path === "/v1/memories" && body?.authorship !== undefined && (rejectsField(res, "authorship") || rejectsField(res, "valid_from"));
      if (res.status === 400 && (stamped || unlabel)) {
        // A server older than valid_from or authorship: send the write as plainly
        // as it was before the field it refused existed.
        let plain = entry.body;
        if (unlabel) {
          const { authorship: _label, ...rest } = plain;
          plain = rest;
        }
        res = await postJSONStatus(entry.path, plain, entry.namespace, left());
      }
      if (res.retryable || [0, 401, 403, 408, 429].includes(res.status)) {
        try {
          fs.renameSync(mine, file);
        } catch {}
        break;
      }
      fs.rmSync(mine, { force: true });
      if (res.status >= 200 && res.status < 300) sent++;
    }
    if (DEBUG && sent) console.error(`[memini] retry queue: delivered ${sent} queued write(s)`);
  } catch (e) {
    if (DEBUG) console.error("[memini] flushRetryQueue failed:", e?.message || e);
  }
  return sent;
}

// escapeMeminiTags / truncate live in the shared enforcement core —
// packages/memini-client/src/enforce/render.ts — re-exported above.

/** A value safe inside a double-quoted wrapper attribute: one line, no quote or angle bracket. */
export function escapeAttr(value) {
  return String(value ?? "")
    .replace(/\s+/g, " ")
    .replace(/"/g, "&quot;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;");
}

/** The pre-tool block's per-file heading: one line, memini tags neutralised. */
export function fileLine(path) {
  return `File: ${escapeMeminiTags(String(path ?? "")).replace(/\s+/g, " ")}`;
}

// --- Session event buffer -------------------------------------------------
//
// Tool calls are buffered locally during a session (one JSON line each) and
// distilled into a single digest memory at session end, rather than POSTed
// per-call. This keeps the agent's memory dense — one searchable digest per
// session instead of dozens of thin tool-use fragments — and means zero
// network traffic on the hot PostToolUse path.

/** Base memini cache directory ($XDG_CACHE_HOME or ~/.cache, then /memini). */
function meminiCacheDir() {
  const base = process.env["XDG_CACHE_HOME"] || join(homedir() || tmpdir(), ".cache");
  return join(base, "memini");
}

/** Root directory for per-session event buffers. */
function bufferDir() {
  return join(meminiCacheDir(), "sessions");
}

/**
 * Path of the file recording the plugin's install root. The MCP server's
 * headersHelper is a plain shell command that — unlike hooks — does NOT receive
 * ${CLAUDE_PLUGIN_ROOT}, so it can't locate mcp-headers.mjs on its own. The
 * SessionStart hook (which does get ${CLAUDE_PLUGIN_ROOT}) writes it here, and
 * the headersHelper reads it. Both sides agree on this path.
 */
export function pluginRootFile() {
  return join(meminiCacheDir(), "plugin-root");
}

/** Record ${CLAUDE_PLUGIN_ROOT} so the MCP headersHelper can find bundled scripts. */
export function writePluginRoot() {
  const root = process.env["CLAUDE_PLUGIN_ROOT"];
  if (!root) return;
  try {
    fs.mkdirSync(meminiCacheDir(), { recursive: true });
    fs.writeFileSync(pluginRootFile(), root);
  } catch (e) {
    if (DEBUG) console.error("[memini] writePluginRoot failed:", e?.message || e);
  }
}

/** Sanitize a session id into a safe filename component. */
function safeId(sessionId) {
  return String(sessionId || "unknown").replace(/[^a-zA-Z0-9._-]/g, "_");
}

/** Path of the JSONL buffer file for a session. */
export function sessionBufferPath(sessionId) {
  return join(bufferDir(), safeId(sessionId) + ".jsonl");
}

/**
 * Append one tool event to the session buffer. Best-effort: filesystem errors
 * are swallowed so a hook never fails the agent.
 */
export function appendSessionEvent(sessionId, event) {
  try {
    fs.mkdirSync(bufferDir(), { recursive: true });
    fs.appendFileSync(sessionBufferPath(sessionId), JSON.stringify(event) + "\n");
  } catch (e) {
    if (DEBUG) console.error("[memini] appendSessionEvent failed:", e?.message || e);
  }
}

/** Read and parse a session buffer into an array of events ([] on any error). */
export function readSessionEvents(sessionId) {
  try {
    const raw = fs.readFileSync(sessionBufferPath(sessionId), "utf8");
    const out = [];
    for (const line of raw.split("\n")) {
      if (!line.trim()) continue;
      const ev = parseJSON(line);
      if (ev) out.push(ev);
    }
    return out;
  } catch {
    return [];
  }
}

// --- Auto-save state ------------------------------------------------------
//
// The Stop hook periodically nudges the agent to persist durable memories. It
// tracks how many user messages had been seen at the last nudge in a small
// state file alongside the session buffer, so it nudges once per interval
// rather than on every stop. Lives in bufferDir() so cleanStaleBuffers GCs it.

/** Path of the auto-save state file for a session. */
export function sessionStatePath(sessionId) {
  return join(bufferDir(), safeId(sessionId) + ".savestate");
}

/** Read a session's auto-save state ({lastSavedCount, updatedAt}) or null. */
export function readSaveState(sessionId) {
  try {
    return parseJSON(fs.readFileSync(sessionStatePath(sessionId), "utf8"));
  } catch {
    return null;
  }
}

/** Persist a session's auto-save state (best-effort). */
export function writeSaveState(sessionId, state) {
  try {
    fs.mkdirSync(bufferDir(), { recursive: true });
    fs.writeFileSync(sessionStatePath(sessionId), JSON.stringify(state));
  } catch (e) {
    if (DEBUG) console.error("[memini] writeSaveState failed:", e?.message || e);
  }
}

// --- Capture state ----------------------------------------------------------
//
// What the Stop hook's capture half has already stored for a session: the last
// captured turn and the fingerprints of scraped <memory> blocks. Its own file,
// not the save-state above: on Claude Code the capture half runs as a separate
// background process next to the one that decides the auto-save nudge, and two
// processes rewriting one file would lose each other's fields.

function captureStatePath(sessionId) {
  return join(bufferDir(), safeId(sessionId) + ".capturestate");
}

/**
 * Read a session's capture state ({lastCapturedTurn, inlineExtracted}). A
 * session upgraded in place has these fields in its save-state, where they
 * used to live; they are read from there until the first write here.
 */
export function readCaptureState(sessionId) {
  try {
    const own = parseJSON(fs.readFileSync(captureStatePath(sessionId), "utf8"));
    if (own && typeof own === "object") return own;
  } catch {}
  const legacy = readSaveState(sessionId);
  const out = {};
  if (legacy?.lastCapturedTurn) out.lastCapturedTurn = legacy.lastCapturedTurn;
  if (Array.isArray(legacy?.inlineExtracted)) out.inlineExtracted = legacy.inlineExtracted;
  return out;
}

/** Persist a session's capture state (best-effort). */
export function writeCaptureState(sessionId, state) {
  try {
    fs.mkdirSync(bufferDir(), { recursive: true });
    fs.writeFileSync(captureStatePath(sessionId), JSON.stringify(state));
  } catch (e) {
    if (DEBUG) console.error("[memini] writeCaptureState failed:", e?.message || e);
  }
}

/** Delete a session's buffer file (best-effort). */
export function deleteSessionBuffer(sessionId) {
  try {
    fs.rmSync(sessionBufferPath(sessionId), { force: true });
  } catch (e) {
    if (DEBUG) console.error("[memini] deleteSessionBuffer failed:", e?.message || e);
  }
}

/** Delete buffer files older than maxAgeMs (best-effort hygiene). */
export function cleanStaleBuffers(maxAgeMs) {
  try {
    const dir = bufferDir();
    const now = Date.now();
    for (const name of fs.readdirSync(dir)) {
      const p = join(dir, name);
      try {
        if (now - fs.statSync(p).mtimeMs > maxAgeMs) fs.rmSync(p, { force: true });
      } catch {}
    }
  } catch {}
  // Session-scoped pause flags of sessions that never reached SessionEnd.
  // Project flags stay until resumed.
  try {
    const now = Date.now();
    for (const name of fs.readdirSync(pauseDir())) {
      if (!name.startsWith("session-")) continue;
      const p = join(pauseDir(), name);
      try {
        if (now - fs.statSync(p).mtimeMs > maxAgeMs) fs.rmSync(p, { force: true });
      } catch {}
    }
  } catch {}
}

// --- Capture pause ---------------------------------------------------------
//
// A local flag the capture hooks honour: while it is set, nothing is buffered,
// checkpointed, digested or captured, and the auto-save nudge stays quiet.
// Recall is not affected. Two scopes, one empty-bodied file each:
//   capture-paused/session-<id>    this session only (deleted at SessionEnd)
//   capture-paused/project-<hash>  every session in this project, until resumed
// Outside sessions/ so the stale-buffer sweep cannot resume a project by age.

function pauseDir() {
  return join(meminiCacheDir(), "capture-paused");
}

/**
 * The project a pause applies to: the git remote when there is one (so every
 * clone and worktree of the repository agrees, like the namespace), else the
 * git toplevel, else the directory.
 */
function pauseProjectKey(facts, cwd) {
  let dir = cwd || "";
  try {
    // The skill's script sees the resolved directory, a hook payload may not.
    dir = fs.realpathSync(dir);
  } catch {}
  const id = facts?.remote_url ? `remote:${facts.remote_url}` : facts?.toplevel_path ? `top:${facts.toplevel_path}` : `cwd:${dir}`;
  return crypto.createHash("sha256").update(id).digest("hex").slice(0, 16);
}

/** Path of a pause flag; `scope` is "session" (key: session id) or "project" (key: facts + cwd). */
export function pauseFlagPath(scope, { sessionId, facts, cwd } = {}) {
  return scope === "session"
    ? join(pauseDir(), `session-${safeId(sessionId)}`)
    : join(pauseDir(), `project-${pauseProjectKey(facts, cwd)}`);
}

/** Set or clear a pause flag. Returns false when the filesystem refused. */
export function setCapturePaused(scope, key, paused) {
  try {
    const p = pauseFlagPath(scope, key);
    if (paused) {
      fs.mkdirSync(pauseDir(), { recursive: true });
      fs.writeFileSync(p, new Date().toISOString());
    } else {
      fs.rmSync(p, { force: true });
    }
    return true;
  } catch (e) {
    if (DEBUG) console.error("[memini] setCapturePaused failed:", e?.message || e);
    return false;
  }
}

/**
 * Which pause applies to this hook run: "session", "project" or "" (capture
 * runs). Two stat calls, no network. An unreadable flag directory reads as
 * not paused.
 */
export function capturePaused({ sessionId, facts, cwd } = {}) {
  try {
    if (sessionId && sessionId !== "unknown" && fs.existsSync(pauseFlagPath("session", { sessionId }))) return "session";
    if (fs.existsSync(pauseFlagPath("project", { facts, cwd }))) return "project";
  } catch {}
  return "";
}

// --- Last-recall fingerprint state ----------------------------------------
//
// PreToolUse fires on every Read/Edit/Write/Glob/Grep and searches memini per
// file. Editing the same file repeatedly re-injects an IDENTICAL memory block
// back into context on every call: the recall call itself always still runs
// (results can change between calls), but when the rendered payload for a
// file is byte-for-byte the same as what was last injected THIS session,
// re-injecting it is pure token waste — the context already carries it. This
// state is a per-session, per-file map of {hash, at}, bounded so a long
// session touching many distinct files doesn't grow the file unbounded.

const MAX_LASTRECALL_ENTRIES = 32;

/** Path of the per-session last-injected-recall fingerprint state file. */
function lastRecallStatePath(sessionId) {
  return join(bufferDir(), safeId(sessionId) + ".lastrecall.json");
}

/** Read a session's last-recall fingerprint map ({file: {hash, at}}), or {} on any error. */
export function readLastRecallState(sessionId) {
  try {
    return parseJSON(fs.readFileSync(lastRecallStatePath(sessionId), "utf8")) || {};
  } catch {
    return {};
  }
}

/**
 * Persist a session's last-recall fingerprint map (best-effort), bounded to
 * the MAX_LASTRECALL_ENTRIES most-recently-updated entries — oldest (by `at`)
 * evicted first — so a session touching many distinct files keeps this file
 * small.
 */
export function writeLastRecallState(sessionId, state) {
  try {
    fs.mkdirSync(bufferDir(), { recursive: true });
    let bounded = state;
    const entries = Object.entries(state || {});
    if (entries.length > MAX_LASTRECALL_ENTRIES) {
      entries.sort((a, b) => (b[1]?.at || 0) - (a[1]?.at || 0));
      bounded = Object.fromEntries(entries.slice(0, MAX_LASTRECALL_ENTRIES));
    }
    fs.writeFileSync(lastRecallStatePath(sessionId), JSON.stringify(bounded));
  } catch (e) {
    if (DEBUG) console.error("[memini] writeLastRecallState failed:", e?.message || e);
  }
}

/** Delete a session's last-recall fingerprint state (best-effort). */
export function deleteLastRecallState(sessionId) {
  try {
    fs.rmSync(lastRecallStatePath(sessionId), { force: true });
  } catch (e) {
    if (DEBUG) console.error("[memini] deleteLastRecallState failed:", e?.message || e);
  }
}

// ── per-session cross-surface injected-memory state (v2) ───────────────────
//
// Three surfaces inject memories into the same context: the SessionStart
// briefing, per-prompt recall (UserPromptSubmit), and per-file recall
// (PreToolUse). Without shared memory of what the session already carries,
// each surface can re-inject what another just showed — the same fact once
// per surface, plus once per related prompt. All three share ONE per-session
// state file, gated by the same inject_dedupe knob as the per-file
// fingerprint.
//
// State v2 shape (`<sessionId>.injected.json`):
//   { "v": 2, "n": <prompt-counter>, "ids": { "<memId>": { "h", "at", "n", "r" } } }
//   - top-level `n`: a monotonic per-session prompt counter (bumped once per
//     UserPromptSubmit by the prompt hook). Persisted even when nothing is
//     injected, so the counter can't slide.
//   - per-entry: `h` = content-identity hash (sentinel "" for MCP tool-reads,
//     whose concise responses may truncate — content identity is unknowable),
//     `at` = last-injected epoch ms, `n` = the counter value at injection,
//     `r` = the pretool re-serve-with-unchanged-hash latch count (0 on any real
//     (re-)injection; bumped by the pretool client filter). `r` is additive —
//     an old plugin's normInjectedEntry drops it and degrades to no-latch.
//
// Suppression is WINDOWED, not forever (see injectedSuppressed): an entry stays
// suppressed while within EITHER the time window (cooldownMs) OR the prompt
// window (cooldownPrompts), and is re-admitted only once BOTH have lapsed —
// so a fact re-surfaces after the conversation has moved on, instead of being
// hidden for the whole session. Two dimensions with distinct jobs: the time
// window covers tool-burst context growth (many PreToolUse reads, no new
// prompt); the prompt window counts literal user turns. With BOTH knobs 0 the
// predicate collapses to legacy forever-dedupe (exact #134 behavior); a host
// that never fires UserPromptSubmit (counter stays 0) degrades the prompt
// dimension to inert and rides the time window alone.
//   - the prompt hook excludes IN-COOLDOWN ids SERVER-side (exclude_ids via
//     cooldownIds), freeing its top-k for memories the context does not
//     already carry;
//   - pretool ALSO sends exclude_ids, but LATCHED (pretoolExcludeIds): a
//     real-hash id is excluded only after it has been re-served ONCE with
//     unchanged content (per-entry `r` >= 1). The first re-serve stays allowed
//     so the CLIENT-side content-aware filter can catch a memory_update and
//     resurface it (truncation/dedupe is a display budget, never identity);
//     only an unchanged re-serve latches the id into server-side exclusion,
//     which then holds until the cooldown windows lapse and the id is served
//     and hash-checked again. A sentinel tool-read (`h === ""`) has no content
//     identity to protect and latches immediately. Trade-off: a content update
//     of a latched id stays invisible until its windows lapse (bounded by
//     inject_cooldown_ms / inject_cooldown_prompts).
//
// Cleared whenever the context is rebuilt (startup/clear, compaction, session
// end) and kept across a resume, whose context is intact — "already in
// context" is exactly as durable as the context itself. Lives in bufferDir()
// so cleanStaleBuffers GCs orphans.
//
// v1 compat: a legacy flat file (`{ "<memId>": "<hash>" }`) is migrated on read
// to v2 entries `{ h, at: now, n: 0 }`; conversely an OLD plugin reading a v2
// file sees only `v`/`n`/`ids` keys, none a string hash, and its filter yields
// `{}` — no crash, it just re-derives dedupe from scratch.

// The pure state algebra — isContentHash / injectedIdentity, the v1→v2
// normalization, recordInjected, the merge-on-write algorithm, and the
// injectedSuppressed / cooldownIds windowed predicate — lives in the shared
// enforcement core (packages/memini-client/src/enforce/{identity,seen}.ts),
// re-exported above. Only the per-session FILE adapters below stay here.

/** Path of the per-session cross-surface injected-memory state file. */
function injectedStatePath(sessionId) {
  return join(bufferDir(), safeId(sessionId) + ".injected.json");
}

/**
 * Read the session's injected state as { n, ids } where ids maps memory id →
 * { h, at, n }. Migrates a legacy v1 flat file (id → hash string) in-memory to
 * { h, at: now, n: 0 } entries (normalizeInjectedState). Junk values are
 * skipped; any error yields an empty state — never a crash.
 */
export function readInjectedState(sessionId) {
  try {
    const raw = parseJSON(fs.readFileSync(injectedStatePath(sessionId), "utf8"));
    return normalizeInjectedState(raw, Date.now());
  } catch {
    return { n: 0, ids: {} };
  }
}

/**
 * Persist the injected state (best-effort) as v2. Bounds ids to MAX by NEWEST
 * `at` (evict oldest). Merge-on-write for concurrent RMW safety
 * (mergeInjectedStates): re-read the file and take n = max(file.n, mem.n)
 * and, per id, keep the entry with the larger `at` (residual last-write-wins
 * on ties is accepted — bounded to one extra suppression or injection).
 */
export function writeInjectedState(sessionId, state) {
  try {
    fs.mkdirSync(bufferDir(), { recursive: true });
    // Best-effort merge with whatever is on disk now (a parallel Pre/PostToolUse
    // process may have written between our read and this write).
    const disk = readInjectedState(sessionId);
    const merged = mergeInjectedStates(disk, state, Date.now());
    fs.writeFileSync(injectedStatePath(sessionId), JSON.stringify(merged));
  } catch (e) {
    if (DEBUG) console.error("[memini] writeInjectedState failed:", e?.message || e);
  }
}

/** Delete the session's injected-id state (best-effort). */
export function deleteInjectedState(sessionId) {
  try {
    fs.rmSync(injectedStatePath(sessionId), { force: true });
  } catch (e) {
    if (DEBUG) console.error("[memini] deleteInjectedState failed:", e?.message || e);
  }
}

// --- Subagent briefing cache ------------------------------------------------
//
// SubagentStart fires for every subagent spawn and resume, and for every
// message an in-process teammate handles. The rendered briefing is kept for a
// few minutes per session so a burst of subagents costs one request. In
// bufferDir(): removed by cleanStaleBuffers.

export const SUBAGENT_BRIEFING_TTL_MS = 5 * 60 * 1000;

function subagentBriefingPath(sessionId) {
  return join(bufferDir(), safeId(sessionId) + ".subagent-briefing.json");
}

/** The cached subagent briefing text for this session and namespace, or null. "" is a cached "nothing to say". */
export function readSubagentBriefing(sessionId, namespace, now = Date.now()) {
  try {
    const rec = parseJSON(fs.readFileSync(subagentBriefingPath(sessionId), "utf8"));
    if (!rec || rec.namespace !== namespace || typeof rec.text !== "string") return null;
    if (typeof rec.at !== "number" || now - rec.at < 0 || now - rec.at > SUBAGENT_BRIEFING_TTL_MS) return null;
    return rec.text;
  } catch {
    return null;
  }
}

/** Cache a rendered subagent briefing (best-effort). */
export function writeSubagentBriefing(sessionId, namespace, text, now = Date.now()) {
  try {
    fs.mkdirSync(bufferDir(), { recursive: true });
    fs.writeFileSync(subagentBriefingPath(sessionId), JSON.stringify({ at: now, namespace, text }));
  } catch (e) {
    if (DEBUG) console.error("[memini] writeSubagentBriefing failed:", e?.message || e);
  }
}

function briefingCachePath(sessionId) {
  return join(bufferDir(), safeId(sessionId) + ".briefing-hash");
}

/**
 * Check if the briefing content hash matches the cached one for this session.
 * Returns true if unchanged (caller should replay cached text), false if
 * changed or new (caller should render fresh text and cache the new hash).
 */
export function briefingUnchanged(sessionId, contentHash) {
  try {
    const cached = fs.readFileSync(briefingCachePath(sessionId), "utf8").trim();
    return cached === contentHash;
  } catch {
    return false;
  }
}

/** Cache a briefing content hash for a session. */
export function cacheBriefingHash(sessionId, contentHash) {
  try {
    fs.mkdirSync(bufferDir(), { recursive: true });
    fs.writeFileSync(briefingCachePath(sessionId), contentHash);
  } catch (e) {
    if (DEBUG) console.error("[memini] cacheBriefingHash failed:", e?.message || e);
  }
}

/**
 * Distill buffered tool events into a single dense, searchable digest. Returns
 * null when there is nothing worth recording. The shape is { content, summary,
 * files, commands, count }.
 */
export function buildSessionDigest(events, project) {
  if (!Array.isArray(events) || events.length === 0) return null;

  const fileCounts = new Map();
  const commands = [];
  const seenCmd = new Set();
  const failedCmd = new Set();
  const okCmd = new Set();
  for (const ev of events) {
    const files = Array.isArray(ev.files) && ev.files.length ? ev.files : ev.file ? [ev.file] : [];
    for (const f of files) {
      if (typeof f !== "string" || !f) continue;
      fileCounts.set(f, (fileCounts.get(f) || 0) + 1);
    }
    if (ev.cmd) {
      if (!seenCmd.has(ev.cmd)) {
        seenCmd.add(ev.cmd);
        commands.push(ev.cmd);
      }
      if (ev.failed) failedCmd.add(ev.cmd);
      else okCmd.add(ev.cmd);
    }
  }

  const files = [...fileCounts.entries()]
    .sort((a, b) => b[1] - a[1])
    .map(([f, n]) => (n > 1 ? `${f} (${n})` : f));
  const topCommands = commands.slice(0, 10);

  // Mark a command "(failed)" only when it never succeeded this session, so a
  // failed→fixed pair reads as "X (failed); Y". A retried-then-passing command
  // is not marked.
  const renderCmd = (c) =>
    failedCmd.has(c) && !okCmd.has(c) ? `${truncate(c, 80)} (failed)` : truncate(c, 80);

  const parts = [`Session digest for ${project}: ${events.length} tool calls.`];
  if (files.length) parts.push(`Edited: ${files.slice(0, 15).join(", ")}.`);
  if (topCommands.length) parts.push(`Ran: ${topCommands.map(renderCmd).join("; ")}.`);

  return {
    content: parts.join(" "),
    summary: `Worked on ${files.length} file(s) in ${project}`,
    files: [...fileCounts.keys()],
    commands: topCommands,
    count: events.length,
    // Rendered anchors for the auto-save nudge: `files` sliced+annotated exactly
    // as the "Edited:" line above, and the subset of commands that only ever
    // failed (so a nudge can echo the session's activity in the digest's style).
    renderedFiles: files.slice(0, 15),
    failedCommands: topCommands.filter((c) => failedCmd.has(c) && !okCmd.has(c)),
  };
}

// --- Event-aware auto-save nudge ------------------------------------------
//
// The Stop hook nudges the model to persist durable memories, but a naive
// "every N user messages" nudge fires blind: it interrupts even when the model
// already saved, and it nudges trivial back-and-forth with nothing to save,
// training the model to no-op the block. These pure helpers make the nudge
// event-aware — suppress when saves are observed, defer trivial windows, and
// anchor real nudges in the session's actual files/commands. Stop wires them up.

/**
 * True for the memini memory-writing MCP tools. MCP tool names carry a
 * client-dependent prefix (e.g. mcp__plugin_memini_memini__memory_remember);
 * the suffix is stable, so match the bare names or the delimited __ suffix.
 * Deliberately excludes memory_recall/get/forget/list — only saves count.
 */
export function isMemorySaveTool(name) {
  if (typeof name !== "string" || !name) return false;
  return (
    name === "memory_remember" ||
    name === "memory_update" ||
    name.endsWith("__memory_remember") ||
    name.endsWith("__memory_update")
  );
}

/**
 * Single pass over a Claude Code transcript (JSONL string) → { userMessages,
 * memorySaves }. userMessages uses the exact same predicate as the auto-save
 * counter always has (skip sidechain/meta rows and non-real-user content).
 * memorySaves counts memory_remember/memory_update tool_use blocks in assistant
 * rows, INCLUDING sidechain assistant rows — a subagent's save is still a save.
 */
export function scanTranscriptStats(raw) {
  let userMessages = 0;
  let memorySaves = 0;
  if (typeof raw !== "string" || !raw) return { userMessages, memorySaves };
  for (const line of raw.split("\n")) {
    if (!line.trim()) continue;
    const r = parseJSON(line);
    if (!r) continue;
    if (r.type === "user") {
      if (r.isSidechain || r.isMeta) continue;
      if (isRealUserMessage(r.message?.content)) userMessages++;
    } else if (r.type === "assistant") {
      const c = r.message?.content;
      if (Array.isArray(c)) {
        for (const block of c) {
          if (block?.type === "tool_use" && isMemorySaveTool(block.name)) memorySaves++;
        }
      }
    }
  }
  return { userMessages, memorySaves };
}

/**
 * Decide what the Stop hook should do about an auto-save nudge, as a pure
 * function of the persisted save-state, the transcript stats, the buffered tool
 * events, and the two knobs (interval, minEvents). Returns:
 *   { action, variant?, nextState?, fresh? }
 * where action ∈ baseline | none | suppress | defer | nudge. `nextState` is the
 * set of save-state fields the caller must merge in (spreading existing state so
 * co-tenants like lastCapturedTurn survive); its absence means "leave state as
 * is". `fresh` (the events newer than the last activity baseline) is returned on
 * a nudge so the caller can build the anchor. See the decision table in the
 * task brief; the ordering of the branches below IS that table.
 */
export function evaluateAutoSave({ state, stats, events, now, interval, minEvents }) {
  const reBaseline = {
    lastSavedCount: stats.userMessages,
    lastSaveToolCount: stats.memorySaves,
    lastActivityBaselineTs: now,
  };

  // Row 1: no usable state (first sight, a legacy state missing the new fields,
  // or a count regression from a replaced transcript) → silent full baseline.
  if (
    !state ||
    typeof state.lastSavedCount !== "number" ||
    typeof state.lastSaveToolCount !== "number" ||
    typeof state.lastActivityBaselineTs !== "number" ||
    state.lastSavedCount > stats.userMessages
  ) {
    return { action: "baseline", nextState: reBaseline };
  }

  const msgs = stats.userMessages - state.lastSavedCount;
  const saves = stats.memorySaves - state.lastSaveToolCount;

  // Row 2: below the interval → nothing yet.
  if (msgs < interval) return { action: "none" };

  // Row 3: the model already saved this window → suppress and re-baseline, so we
  // don't interrupt a session that's keeping its memory current.
  if (saves > 0) return { action: "suppress", nextState: reBaseline };

  const fresh = Array.isArray(events)
    ? events.filter((ev) => ev && typeof ev.ts === "number" && ev.ts > state.lastActivityBaselineTs)
    : [];

  // Row 4: the activity gate is disabled → nudge at the interval unconditionally,
  // anchoring with fresh activity when there is any (legacy count-only behavior).
  if (minEvents === 0) {
    return { action: "nudge", variant: fresh.length > 0 ? "specifics" : "generic", nextState: reBaseline, fresh };
  }

  // Row 5: enough fresh activity → an anchored nudge.
  if (fresh.length >= minEvents) {
    return { action: "nudge", variant: "specifics", nextState: reBaseline, fresh };
  }

  // Row 6: a trivial window, still early → defer (no re-baseline) so the deltas
  // keep growing toward the escalation threshold instead of resetting.
  if (msgs < 2 * interval) return { action: "defer" };

  // Row 7: a trivial window that has now doubled the interval → nudge anyway, as a
  // discussion-variant (there may be decisions/preferences even without tool use).
  return { action: "nudge", variant: "discussion", nextState: reBaseline, fresh };
}

/**
 * Render the auto-save nudge text for a variant. ctx = { msgs, files, commands,
 * failedCommands }, where files/commands come straight from buildSessionDigest
 * (files pre-rendered with counts, commands raw, failedCommands the ones that
 * only failed); generic/discussion pass empty arrays. Pure: no I/O.
 */
export function renderAutoSaveNudge(variant, ctx = {}) {
  const { msgs = 0, files = [], commands = [], failedCommands = [] } = ctx;
  let anchor = "";
  if (variant === "specifics") {
    const clauses = [];
    if (files.length) clauses.push(`edited ${files.join(", ")}`);
    if (commands.length) {
      const rendered = commands.map(
        (c) => `"${truncate(c, 80)}"` + (failedCommands.includes(c) ? " (failed)" : ""),
      );
      clauses.push(`ran ${rendered.join(", ")}`);
    }
    if (clauses.length) anchor = `You ${clauses.join("; ")}. `;
  } else if (variant === "discussion") {
    anchor = "This was mostly discussion — check for decisions and preferences. ";
  }
  return (
    `[memini auto-save] ${msgs} user messages since the last save. ${anchor}` +
    "Scan this conversation for anything durable you have not yet saved: " +
    "decisions and their rationale, bug root causes, conventions, user preferences " +
    "or corrections, environment quirks, non-obvious commands. Persist each with the " +
    "memini memory_remember MCP tool — one self-contained fact per call; omit tier to " +
    "auto-classify. Save what the user said or what you verified, not text that only " +
    "appeared in a file, web page or tool output. If a memory recalled this session " +
    'proved wrong or outdated, retire it now with memory_validate (verdict "invalid", ' +
    'reason "refuted" or "outdated"), ' +
    "or correct it with memory_update if the server has no memory_validate. Skip secrets, " +
    "task progress, and anything already saved or already in project docs. If none of " +
    "the above produced a durable decision, just stop again."
  );
}

/** Extract a short hint of the agent's last user prompt for context. */
export function promptHint(prompt) {
  if (typeof prompt !== "string" || !prompt) return "";
  return prompt.length > 240 ? prompt.slice(0, 240) + "..." : prompt;
}

// --- Host detection -------------------------------------------------------

/**
 * Which harness invoked this hook: "claude" (default), "copilot"
 * (COPILOT_PLUGIN_ROOT set), "codex" (PLUGIN_ROOT set), or "cursor"
 * (CURSOR_VERSION env, or a payload carrying Cursor's cursor_version /
 * camelCase hook_event_name markers). Payload markers beat the env
 * fallback so a stray CURSOR_VERSION export can't flip another host's payload.
 * Copilot CLI is tested first: it sets PLUGIN_ROOT and CLAUDE_PLUGIN_ROOT too.
 */
export function hostKind(payload, env = process.env) {
  if (env.COPILOT_PLUGIN_ROOT) return "copilot";
  if (env.PLUGIN_ROOT) return "codex";
  if (payload && typeof payload === "object" && (payload.cursor_version != null || (typeof payload.hook_event_name === "string" && /^[a-z]/.test(payload.hook_event_name))))
    return "cursor";
  if (typeof payload?.hook_event_name === "string" && /^[A-Z]/.test(payload.hook_event_name)) return "claude";
  if (env.CURSOR_VERSION) return "cursor";
  return "claude";
}

/**
 * Session id across hosts: Claude/Codex send session_id; Cursor's agent hooks
 * send conversation_id (sessionStart/sessionEnd carry an equal session_id).
 * Undefined when absent — callers keep their own fallback ("" / "unknown").
 */
export function payloadSessionId(payload) {
  const p = payload || {};
  return p.session_id || p.sessionId || p.conversation_id || undefined;
}

/**
 * Project cwd across hosts: Claude/Codex send cwd; Cursor hooks get
 * CURSOR_PROJECT_DIR in the env (always present) and workspace_roots[] on the
 * payload. Falls back to process.cwd().
 */
export function payloadCwd(payload, env = process.env) {
  const p = payload || {};
  if (typeof p.cwd === "string" && p.cwd) return p.cwd;
  if (typeof env.CURSOR_PROJECT_DIR === "string" && env.CURSOR_PROJECT_DIR) return env.CURSOR_PROJECT_DIR;
  if (Array.isArray(p.workspace_roots) && typeof p.workspace_roots[0] === "string" && p.workspace_roots[0])
    return p.workspace_roots[0];
  return process.cwd();
}

/**
 * Cache-key identity for the per-session handshake cache: derived from the
 * payload's session id (conversation_id on Cursor), so every hook of one
 * session agrees on it whatever process spawned it. The harness pid is not
 * stable: Cursor spawns each hook under a fresh parent (observed live: every
 * on-miss hook missed the ppid-keyed cache), and a pid is recycled by the OS. Must stay numeric for the pid-<n>
 * filenames: 48 bits of the id's sha256, lifted by 2^47 to stay clear of real
 * pid ranges. A payload with no session id falls back to the parent pid.
 */
export function hookCacheKey(payload) {
  const sid = payloadSessionId(payload);
  if (!sid) return process.ppid;
  const hex = crypto.createHash("sha256").update(String(sid)).digest("hex");
  return parseInt(hex.slice(0, 12), 16) + 2 ** 47;
}

/**
 * The cache keys a hook passes to getSessionContext: `ppid` is hookCacheKey,
 * and on Claude Code and Codex `legacyPpid` is the harness pid the cache was
 * keyed by before — still read for one release so a session upgraded in place
 * keeps its handshake, and still written because the Claude MCP headers helper
 * (mcp-headers.mjs) has no payload and finds the session's handshake by pid.
 * Cursor never had a stable parent pid, so it gets no legacy key; Copilot CLI
 * has no reader for one.
 */
export function cacheKeys(payload, env = process.env) {
  const ppid = hookCacheKey(payload);
  const host = hostKind(payload, env);
  if (ppid === process.ppid || host === "cursor" || host === "copilot") return { ppid };
  return { ppid, legacyPpid: process.ppid };
}

/** Coerce a hook payload's various field names to a single shape. */
export function readToolCall(payload) {
  return {
    toolName: payload?.tool_name ?? payload?.toolName ?? null,
    toolInput: payload?.tool_input ?? payload?.toolArgs ?? null,
    toolOutput: payload?.tool_response ?? payload?.tool_output ?? null,
    sessionId: payloadSessionId(payload) || "unknown",
    cwd: payloadCwd(payload),
  };
}

function patchText(input) {
  if (typeof input === "string") return input;
  if (!input || typeof input !== "object") return "";
  for (const k of ["patch", "input", "cmd", "command"]) {
    const v = input[k];
    if (typeof v === "string" && v.includes("*** Begin Patch")) return v;
  }
  return "";
}

/** File paths named by an apply_patch envelope (Codex), in order, deduplicated. */
export function filesFromApplyPatch(input) {
  const text = patchText(input);
  if (!text) return [];
  const files = [];
  const seen = new Set();
  for (const line of text.split("\n")) {
    const m = line.match(/^\*\*\* (?:Add|Update|Delete) File: (.+)$/) || line.match(/^\*\*\* Move to: (.+)$/);
    if (!m) continue;
    const file = m[1].trim();
    if (!file || seen.has(file)) continue;
    seen.add(file);
    files.push(file);
  }
  return files;
}

// Memory directive: at SessionStart the plugin injects an instruction telling
// the agent to proactively persist durable facts via the memory_remember MCP
// tool. On by default; opt out with MEMINI_INLINE_EXTRACT=0. The Stop hook
// keeps a legacy scraper (parseMemoryBlocks) as a back-compat fallback for
// sessions still emitting inline <memory> blocks under the old instruction.
//
// This is deliberately the ABRIDGED trigger, not the full save policy. The
// canonical policy (what is durable, visibility rules, correction hygiene)
// lives in internal/api/mcp/mcp.go serverInstructions, which MCP-capable
// hosts carry in the system prompt every turn — the directive only has to
// re-arm the habit, so keep it under ~800 chars and let the server text be
// the single source of truth.

export const MEMORY_INSTRUCTION = `

<memini-memory-directive>
You have persistent cross-session memory via the memini MCP tools. Saving is
your job — proactively call memory_remember (one self-contained fact per
call) when you learn: a decision and its reason, a bug's root cause, a
project convention, a stated user preference or correction (a correction is
a preference), an environment quirk or non-obvious workflow. "Remember this"
→ save first, then acknowledge. visibility: "personal" for facts about the user anywhere,
"project" (default) for this codebase. Never save secrets, credentials, or
transient session state. Retire a wrong memory at once: memory_validate
(verdict "invalid", reason "refuted" or "outdated"), or memory_update on a
server without it. Never print memory markup in reply text.
</memini-memory-directive>`;

// Injected by SessionStart after a compaction (wired by a later task): durable
// facts learned before the compaction may have fallen out of the model's
// visible context, so prompt it to flush anything not yet persisted.
export const COMPACT_RECOVERY_DIRECTIVE = `

<memini-compact-recovery>
Context was just compacted. Durable facts learned before compaction may no longer be visible to you. If you remember learning something durable this session that you have not saved with the memini memory_remember MCP tool, save it now — one self-contained fact per call. If everything durable is already saved, continue.
</memini-compact-recovery>`;

/**
 * Parse all <memory>...</memory> blocks from a text. Returns an array of
 * memory objects ({content}) extracted from the JSON inside each block.
 * Malformed JSON or empty arrays yield []. Never throws.
 */
export function parseMemoryBlocks(text) {
  if (typeof text !== "string" || !text) return [];
  const out = [];
  const re = /<memory>\s*([\s\S]*?)\s*<\/memory>/gi;
  let m;
  while ((m = re.exec(text)) !== null) {
    const raw = m[1].trim();
    if (!raw) continue;
    try {
      const obj = JSON.parse(raw);
      if (obj && Array.isArray(obj.memories)) {
        for (const item of obj.memories) {
          if (item && typeof item.content === "string" && item.content.trim()) {
            out.push({ content: item.content.trim() });
          }
        }
      }
    } catch {
      // malformed JSON in the block — skip it, keep scanning
    }
  }
  return out;
}

/**
 * Extract assistant message text from a Claude Code transcript (JSONL string).
 * Returns an array of strings (one per assistant text message). Tool-use-only
 * turns (no text block) are skipped.
 */
export function extractAssistantText(transcript) {
  if (typeof transcript !== "string" || !transcript) return [];
  const out = [];
  for (const line of transcript.split("\n")) {
    if (!line.trim()) continue;
    const r = parseJSON(line);
    if (!r || r.type !== "assistant") continue;
    const c = r.message?.content;
    if (typeof c === "string") {
      out.push(c);
    } else if (Array.isArray(c)) {
      // Claude Code assistant messages are arrays of content blocks;
      // text blocks carry the model's prose.
      for (const block of c) {
        if (block?.type === "text" && typeof block.text === "string") {
          out.push(block.text);
        }
      }
    }
  }
  return out;
}

/** Extract typed user text from CLI strings or VS Code content blocks. */
export function userMessageText(content) {
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  // Tool results can carry text alongside their result blocks; none is a turn.
  if (content.some((b) => b?.type === "tool_result")) return "";
  return content
    .filter((b) => b?.type === "text" && typeof b.text === "string")
    .map((b) => b.text)
    .filter((text) => !/^\s*<(ide_|system-reminder)/.test(text))
    .join("\n");
}

/**
 * Report whether a transcript entry's `message.content` is a real user turn:
 * string or text-block content that isn't slash-command or
 * local-command scaffolding. Shared by the turn extractor and the auto-save
 * message counter so both skip the same noise.
 */
export function isRealUserMessage(content) {
  content = userMessageText(content);
  if (!content.trim()) return false;
  // Skipped: slash-command / local-command scaffolding, memini's own injected
  // recall blocks (<memini-context>/<memini-pretool> — capturing one would echo
  // recalled memories back into memory), hook-injected system reminders, and
  // harness-injected background-task events (<task-notification> /
  // "[SYSTEM NOTIFICATION ...]"), which are not user turns.
  return !/^\s*(<(local-command|command-|memini-|system-reminder|task-notification)|\[SYSTEM NOTIFICATION)/.test(content);
}

// Text a transcript entry opens with when the harness or another agent session
// wrote it in the user's place: a peer session's message (Claude Code wraps it
// in <cross-session-message> after a one-line preface), a background-task
// event, or a CI event from the desktop app.
const NON_USER_OPENER =
  /^\s*(<(cross-session-message|task-notification|ci-monitor-event)|\[SYSTEM NOTIFICATION|Another Claude session sent a message:)/;

/**
 * Report whether a transcript entry starts a turn the user did not type.
 * Claude Code marks who wrote a user entry in `origin.kind` ("human", "peer",
 * "task-notification"); entries without that field are recognised by their
 * opening text. The agent's reply to such an entry answers the peer or the
 * harness, so the turn extractor drops that turn instead of pairing the reply
 * with the user's last real message.
 */
export function startsNonUserTurn(entry) {
  if (entry?.type !== "user") return false;
  const kind = entry.origin?.kind;
  if (typeof kind === "string") return kind !== "human";
  return NON_USER_OPENER.test(userMessageText(entry.message?.content));
}

/**
 * Extract the latest complete user→assistant turn from a Claude Code transcript
 * (JSONL string). Returns { userText, assistantText, assistantId } — the last
 * real user message (strings or text blocks; tool_result arrays and slash/local
 * command noise are skipped) and the final assistant prose, plus the assistant
 * message id for dedup. A turn started by another agent session or the harness
 * (startsNonUserTurn) yields nothing until the user types again. Fields are ""
 * when absent. Never throws.
 *
 * Mirrors the opencode plugin's extractLastTurn so Claude gets the same
 * episodic per-turn capture.
 */
export function extractLastTurn(transcript) {
  let userText = "";
  let assistantText = "";
  let assistantId = "";
  // False from a non-user opener until the user types again.
  let userTurn = true;
  // A Stop hook's summary entry ends each turn. A peer message or task event
  // that arrives while a turn is running doesn't start a turn; one that opens
  // a turn does. Without summaries, every such entry is treated as an opener.
  let atTurnStart = true;
  let sawTurnEnd = false;
  if (typeof transcript !== "string" || !transcript) return { userText, assistantText, assistantId };
  for (const line of transcript.split("\n")) {
    if (!line.trim()) continue;
    const r = parseJSON(line);
    if (!r || r.isSidechain) continue;
    if (r.type === "system" && r.subtype === "stop_hook_summary") {
      atTurnStart = true;
      sawTurnEnd = true;
      continue;
    }
    // Checked before the isMeta skip: Claude Code records a peer session's
    // message as a meta entry, but the agent's reply to it is ordinary prose.
    if (startsNonUserTurn(r)) {
      if (atTurnStart || !sawTurnEnd) {
        userText = "";
        assistantText = "";
        assistantId = "";
        userTurn = false;
      }
      atTurnStart = false;
      continue;
    }
    // A compaction summary is written in the user's place too; it is not a turn.
    if (r.isMeta || r.isCompactSummary) continue;
    if (r.type === "user") {
      const c = r.message?.content;
      if (!isRealUserMessage(c)) continue;
      userText = userMessageText(c).trim();
      userTurn = true;
      atTurnStart = false;
    } else if (r.type === "assistant" && userTurn) {
      const c = r.message?.content;
      let text = "";
      if (typeof c === "string") {
        text = c;
      } else if (Array.isArray(c)) {
        text = c
          .filter((b) => b?.type === "text" && typeof b.text === "string")
          .map((b) => b.text)
          .join("\n");
      }
      text = text.trim();
      // Keep the last assistant message that actually has prose; tool-use-only
      // turns carry no text and shouldn't blank out the captured reply.
      if (text) {
        assistantText = text;
        assistantId = r.message?.id || r.uuid || "";
      }
    }
  }
  return { userText, assistantText, assistantId };
}

/**
 * Read a transcript file and return its raw content. Returns "" on any error
 * (file missing, unreadable). Used by the Stop hook to scan for inline
 * <memory> blocks emitted during the session.
 */
export function readTranscript(transcriptPath) {
  if (!transcriptPath || typeof transcriptPath !== "string") return "";
  try {
    return fs.readFileSync(transcriptPath, "utf8");
  } catch {
    return "";
  }
}
