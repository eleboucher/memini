/**
 * The client half of the config-handshake redesign: POST /v1/handshake
 * (api/openapi.yaml — HandshakeRequest/HandshakeResponse) plus a per-session
 * cache so a harness that calls in on every tool use doesn't round-trip the
 * network for every single call.
 *
 * performHandshake is fail-soft by design (returns undefined on ANY failure)
 * because the whole point of the redesign is that a client degrades to local
 * derivation when the server is unreachable — see resolve.ts's
 * resolveNamespace, which is exactly the caller of this fallback path. The one
 * exception is the plaintext-bearer guard: sending a real secret is not
 * something to silently swallow an error around, so its throw is left to
 * propagate.
 */

import fs from "node:fs";
import path from "node:path";

import { assertBearerTransportSafe, type Bootstrap } from "./bootstrap.js";
import { factsFingerprint, type ProjectFacts } from "./facts.js";
import { cacheDir } from "./session.js";

/** Mirrors HandshakeResponse (api/openapi.yaml) exactly. */
export interface HandshakeResult {
  namespace: string;
  namespace_source: string;
  /** Present only when namespace_source is "pin". */
  pin?: {
    key: string;
    note?: string;
    created_by?: string;
    updated_at: string;
  };
  identity: {
    authenticated: boolean;
    key_name?: string;
    home?: string;
    default_namespace?: string;
    /**
     * True when the credential is read-only: the server refuses every mutating
     * request with 403, so a client should skip writes rather than attempt and
     * log them. Optional because a server older than this field simply omits
     * it — absent must be read as "writable", never as "skip", or a client
     * would silently stop saving against an older server.
     */
    read_only?: boolean;
  };
  /** Fully resolved ClientSettings — every field present. */
  settings: Record<string, unknown>;
  /** Per-field provenance for `settings`, keyed by the same field names. */
  settings_sources: Record<string, string>;
  /** The read-set `namespace` resolves to (same shape as GET /v1/namespaces/readset). */
  read_set: unknown[];
  server: {
    version: string;
    default_namespace: string;
  };
}

/**
 * How long a cached handshake stays trustworthy. Deliberately much shorter
 * than session.ts's SESSION_CWD_TTL_MS (6h): unlike a project directory, the
 * resolved namespace and settings can change server-side at any time (an
 * operator adds a pin, edits global defaults, rotates a key's settings), so a
 * long TTL would mean a harness process could act on stale server-side state
 * for hours after an operator fixed it.
 */
export const HANDSHAKE_TTL_MS = 10 * 60 * 1000;

/**
 * The oldest cached handshake a hot-path hook may still act on (pass it as
 * lookupCachedHandshake's maxAgeMs). The hooks that run on every prompt and
 * tool call never handshake themselves, so once HANDSHAKE_TTL_MS lapsed
 * between two refreshes (a long turn, a pause before the next prompt) they
 * used to stop recalling until the next refresh. Serving the last answer for a
 * bounded time closes that gap; the hooks that do handshake (session start,
 * turn end) still treat anything older than HANDSHAKE_TTL_MS as a miss, so a
 * server-side change reaches a live session at its next turn end.
 */
export const HANDSHAKE_STALE_MAX_MS = 60 * 60 * 1000;

/**
 * POST the handshake. `boot` supplies the transport (base URL, bearer token,
 * X-Memini-Home) and `facts` the project the server should resolve a
 * namespace for. Returns undefined on ANY failure — network error, non-2xx,
 * malformed JSON, or a timeout (default 2500ms, overridable via
 * `opts.timeoutMs`) — so callers always have a well-defined fallback path
 * (resolve.ts's resolveNamespace) rather than a rejected promise to handle.
 *
 * The plaintext-bearer guard runs BEFORE the try/catch on purpose: a guard
 * throw is a real throw, not one of the fail-soft failure modes above.
 */
export async function performHandshake(
  boot: Bootstrap,
  facts: ProjectFacts,
  opts: { timeoutMs?: number; clientName?: string; clientVersion?: string } = {},
): Promise<HandshakeResult | undefined> {
  assertBearerTransportSafe(boot.baseUrl, boot.apiKey, {
    MEMINI_REQUIRE_HTTPS: boot.requireHttps ? "1" : "0",
  });

  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), opts.timeoutMs ?? 2500);

  try {
    const headers: Record<string, string> = { "Content-Type": "application/json" };
    if (boot.apiKey) headers["Authorization"] = `Bearer ${boot.apiKey}`;
    if (boot.homeEnv) headers["X-Memini-Home"] = boot.homeEnv;

    const body = JSON.stringify({
      project: facts,
      client: { name: opts.clientName, version: opts.clientVersion },
    });

    const res = await fetch(`${boot.baseUrl}/v1/handshake`, {
      method: "POST",
      headers,
      body,
      signal: controller.signal,
    });
    if (!res.ok) return undefined;

    return (await res.json()) as HandshakeResult;
  } catch {
    return undefined;
  } finally {
    clearTimeout(timer);
  }
}

interface HandshakeCacheRecord {
  result: HandshakeResult;
  cwd: string;
  factsHash: string;
  writtenAt: number;
  /** cacheScope() at write time. Absent in records written before it existed. */
  scope?: string;
}

/**
 * What a cached handshake is valid for: the inputs the server resolves the
 * namespace from. Inside a git repository those are the remote and the
 * toplevel (and agent/env overrides) — never the directory below the toplevel
 * — so every directory of one repository shares a scope. Outside a repository
 * the namespace derives from the cwd basename, so there the scope is the exact
 * directory.
 */
function cacheScope(cwd: string, facts: ProjectFacts): string {
  if (!facts.toplevel_path) return `dir:${path.resolve(cwd)}:${factsFingerprint(facts)}`;
  return `repo:${factsFingerprint({ ...facts, cwd_basename: "" })}`;
}

/** Why lookupCachedHandshake returned no result. */
export type HandshakeCacheMiss =
  /** No readable record for this key. */
  | "absent"
  /** A record exists but is older than maxAgeMs (or from the future). */
  | "expired"
  /** A record exists and is young enough, but was written for another project. */
  | "project";

/**
 * readCachedHandshake with two differences: the caller chooses the maximum
 * age (default HANDSHAKE_TTL_MS; hot-path hooks pass HANDSHAKE_STALE_MAX_MS),
 * and a record matches by project scope (see cacheScope) rather than by exact
 * cwd, so moving into a subdirectory of the same repository is still a hit.
 * On a miss it says why, so a caller can tell "this session never reached the
 * server" (absent: stay offline) from "the session moved to another project"
 * (project: worth one new handshake). Records without a scope (written by an
 * older client) fall back to readCachedHandshake's exact match. Never throws.
 */
export function lookupCachedHandshake(
  ppid: number,
  cwd: string,
  facts: ProjectFacts,
  opts: { env?: Record<string, string | undefined>; now?: number; maxAgeMs?: number } = {},
): { result?: HandshakeResult; miss?: HandshakeCacheMiss } {
  try {
    const raw = fs.readFileSync(handshakeCachePath(ppid, opts.env ?? process.env), "utf8");
    const rec = JSON.parse(raw) as HandshakeCacheRecord;
    if (!rec || typeof rec !== "object") return { miss: "absent" };
    if (typeof rec.writtenAt !== "number" || !Number.isFinite(rec.writtenAt)) return { miss: "absent" };
    if (!rec.result || typeof rec.result !== "object") return { miss: "absent" };

    const age = (opts.now ?? Date.now()) - rec.writtenAt;
    if (age < 0 || age > (opts.maxAgeMs ?? HANDSHAKE_TTL_MS)) return { miss: "expired" };

    const matches =
      typeof rec.scope === "string"
        ? rec.scope === cacheScope(cwd, facts)
        : typeof rec.cwd === "string" &&
          path.resolve(rec.cwd) === path.resolve(cwd) &&
          rec.factsHash === factsFingerprint(facts);
    return matches ? { result: rec.result } : { miss: "project" };
  } catch {
    return { miss: "absent" };
  }
}

/** Where a session's cached handshake lives, keyed by the same ppid session.ts uses for the cwd record. */
export function handshakeCachePath(
  ppid: number,
  env: Record<string, string | undefined> = process.env,
): string {
  return path.join(cacheDir(env), "sessions", `pid-${ppid}.handshake.json`);
}

/**
 * A session's cached handshake result, or undefined. Validates ALL of:
 * the file exists and parses, `now - writtenAt` falls within [0, TTL] (a
 * negative age — a clock moved backward — is as untrustworthy as an expired
 * one, matching session.ts's readSessionCwd), the recorded cwd matches the
 * caller's cwd exactly, and the recorded factsHash matches
 * factsFingerprint(facts) now. Any mismatch is a cache miss, never a throw —
 * a stale or wrong cache entry should fall through to a fresh handshake (or
 * local derivation), not break the caller.
 */
export function readCachedHandshake(
  ppid: number,
  cwd: string,
  facts: ProjectFacts,
  env: Record<string, string | undefined> = process.env,
  now: number = Date.now(),
): HandshakeResult | undefined {
  try {
    const raw = fs.readFileSync(handshakeCachePath(ppid, env), "utf8");
    const rec = JSON.parse(raw) as HandshakeCacheRecord;
    if (!rec || typeof rec !== "object") return undefined;
    if (typeof rec.writtenAt !== "number" || !Number.isFinite(rec.writtenAt)) return undefined;

    const age = now - rec.writtenAt;
    if (age < 0 || age > HANDSHAKE_TTL_MS) return undefined;

    if (typeof rec.cwd !== "string" || path.resolve(rec.cwd) !== path.resolve(cwd)) return undefined;
    if (typeof rec.factsHash !== "string" || rec.factsHash !== factsFingerprint(facts)) return undefined;
    if (!rec.result || typeof rec.result !== "object") return undefined;

    return rec.result;
  } catch {
    return undefined;
  }
}

/**
 * Record a session's handshake result. Best-effort; never throws — a hook or
 * MCP call must never fail because the cache write did.
 */
export function writeCachedHandshake(
  ppid: number,
  cwd: string,
  facts: ProjectFacts,
  result: HandshakeResult,
  env: Record<string, string | undefined> = process.env,
  now: number = Date.now(),
): void {
  try {
    const p = handshakeCachePath(ppid, env);
    fs.mkdirSync(path.dirname(p), { recursive: true });
    const rec: HandshakeCacheRecord = {
      result,
      cwd: path.resolve(cwd),
      factsHash: factsFingerprint(facts),
      writtenAt: now,
      scope: cacheScope(cwd, facts),
    };
    // Atomic replace: write a per-writer temp file then rename it into place.
    // Session start can have two live writers at once (the SessionStart hook
    // and the MCP headers helper), and a plain writeFileSync can interleave
    // into a torn JSON file the reader then chokes on. rename(2) is atomic on
    // the same filesystem, so a reader always sees a whole record or the old
    // one — never a half-written one.
    const tmp = `${p}.${process.pid}.${Math.random().toString(36).slice(2)}.tmp`;
    try {
      fs.writeFileSync(tmp, JSON.stringify(rec));
      fs.renameSync(tmp, p);
    } catch (e) {
      try {
        fs.unlinkSync(tmp);
      } catch {
        // temp file may not exist; ignore
      }
      throw e;
    }
  } catch {
    // best-effort
  }
}

/** Drop a session's cached handshake. Idempotent — calling it twice is not an error. */
export function deleteCachedHandshake(
  ppid: number,
  env: Record<string, string | undefined> = process.env,
): void {
  try {
    fs.rmSync(handshakeCachePath(ppid, env), { force: true });
  } catch {
    // best-effort
  }
}

/**
 * Remove every cached handshake across ALL sessions — used when something
 * has changed that no single session's TTL/cwd/facts check would catch (e.g.
 * an operator just edited a pin or global settings and wants every running
 * harness to pick it up on its next call). Only *.handshake.json is touched;
 * session.ts's pid-*.cwd records live in the same directory and must survive.
 */
export function invalidateAllHandshakes(env: Record<string, string | undefined> = process.env): void {
  const dir = path.join(cacheDir(env), "sessions");
  let names: string[];
  try {
    names = fs.readdirSync(dir);
  } catch {
    return; // no sessions dir yet — nothing to invalidate
  }
  for (const name of names) {
    if (!name.endsWith(".handshake.json")) continue;
    try {
      fs.rmSync(path.join(dir, name), { force: true });
    } catch {
      // best-effort
    }
  }
}
