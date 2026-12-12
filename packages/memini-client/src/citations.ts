/**
 * Mark-only citation check for recalled memories.
 *
 * A memory may cite a repository-relative file with a quote or symbol. For a
 * hit from the project's own namespace the hook looks for that text in the
 * file under the repository root it already resolved, and marks the item when
 * the text is gone. It never writes to the server: a hit inherited from another
 * namespace may describe another repository, so a miss only ever marks.
 *
 * Bounded per invocation: at most CITE_MAX_PER_INVOCATION files read, each
 * under CITE_MAX_FILE_BYTES, within CITE_READ_BUDGET_MS of read time. A file
 * that cannot be read within those limits is "not checked", never a miss.
 * Never reads outside the repository root.
 */

import { closeSync, constants, fstatSync, openSync, readSync, realpathSync } from "node:fs";
import { performance } from "node:perf_hooks";
import { resolve, sep } from "node:path";
import { escapeMeminiTags } from "./enforce/render.js";

export const CITE_MAX_PER_INVOCATION = 8;
export const CITE_MAX_FILE_BYTES = 256 * 1024;
export const CITE_READ_BUDGET_MS = 50;
export const CITE_MISSING_NOTICE =
  "<!-- an item marked [cited text not found …] cites text that is not in this repository's copy of that file; it may be stale or about another repository. If you confirm or disprove it, call memory_validate with the id from its [m:…] -->";

/** "[cited text not found in <path>; verify before relying on this]", path passed through escapeMeminiTags. */
export function citeMissingMarker(path: string): string {
  return `[cited text not found in ${escapeMeminiTags(path)}; verify before relying on this]`;
}

export interface CitationBudget {
  remaining: number;
  msLeft: number;
}

export function newCitationBudget(): CitationBudget {
  return { remaining: CITE_MAX_PER_INVOCATION, msLeft: CITE_READ_BUDGET_MS };
}

const collapse = (s: string) => s.replace(/\s+/g, " ").trim();
const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

/** Pure. Quote if present (whitespace-collapsed substring), else symbol with a word boundary. */
export function citationTextFound(text: string, c: { quote?: string; symbol?: string }): boolean {
  if (typeof c.quote === "string" && c.quote.trim() !== "") {
    return collapse(text).includes(collapse(c.quote));
  }
  if (typeof c.symbol === "string" && c.symbol !== "") {
    return new RegExp(`(?<![A-Za-z0-9_$])${escapeRegExp(c.symbol)}(?![A-Za-z0-9_$])`).test(text);
  }
  return false;
}

/**
 * A cited path the client is willing to read: non-blank, relative (no leading
 * "/" or "\", no drive prefix), no ".." segment on either separator, and no
 * control character. Mirrors the server's write-time validation so a row that
 * predates it, or a hostile server, cannot steer a read outside the root.
 */
function safeRelativePath(p: unknown): p is string {
  if (typeof p !== "string" || p.trim() === "") return false;
  if (p.startsWith("/") || p.startsWith("\\")) return false;
  if (/^[A-Za-z]:/.test(p)) return false;
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f]/.test(p)) return false;
  return !p.split(/[\\/]/).includes("..");
}

const hasText = (v: unknown) => typeof v === "string" && v.trim() !== "";

type ReadResult = { kind: "missing" } | { kind: "skip" } | { kind: "text"; text: string };

const isGone = (err: any) => err?.code === "ENOENT" || err?.code === "ENOTDIR";

/**
 * Reads one cited file. The real path (symlinks followed) must stay under
 * realBase, or the file is not checked: a found/missing answer would otherwise
 * reveal whether text exists in a file outside the repository. Opened
 * non-blocking and type-checked on the open descriptor, so a FIFO or device
 * cannot hang the hook and the file cannot be swapped between check and read;
 * at most CITE_MAX_FILE_BYTES are read, so a file that grew is not checked.
 */
function readCited(abs: string, realBase: string): ReadResult {
  let real: string;
  try {
    real = realpathSync(abs);
  } catch (err) {
    return isGone(err) ? { kind: "missing" } : { kind: "skip" };
  }
  if (!real.startsWith(realBase + sep)) return { kind: "skip" };
  let fd: number | undefined;
  try {
    fd = openSync(real, constants.O_RDONLY | (constants.O_NONBLOCK ?? 0));
    const st = fstatSync(fd);
    if (st.isDirectory()) return { kind: "missing" };
    if (!st.isFile() || st.size >= CITE_MAX_FILE_BYTES) return { kind: "skip" };
    const buf = Buffer.alloc(CITE_MAX_FILE_BYTES);
    let n = 0;
    for (;;) {
      const got = readSync(fd, buf, n, buf.length - n, null);
      if (got === 0) break;
      n += got;
      if (n >= buf.length) return { kind: "skip" }; // grew past the limit since the stat
    }
    return { kind: "text", text: buf.toString("utf8", 0, n) };
  } catch (err: any) {
    // A directory can fail to open on some platforms (EISDIR): still a miss.
    if (err?.code === "EISDIR" || isGone(err)) return { kind: "missing" };
    return { kind: "skip" };
  } finally {
    if (fd !== undefined) {
      try {
        closeSync(fd);
      } catch {
        // nothing to do
      }
    }
  }
}

/**
 * Checks one hit's citations against files under root. Returns the path of the
 * first citation whose text is missing, or null. Mutates budget. Never throws.
 */
export function checkHitCitations(h: any, root: string | undefined, budget: CitationBudget): string | null {
  try {
    if (!root || !h || typeof h !== "object") return null;
    if (typeof h.from === "string" && h.from !== "") return null;
    const citations = h.memory?.citations;
    if (!Array.isArray(citations)) return null;
    const base = resolve(root);
    let realBase: string | undefined;
    for (const c of citations) {
      if (!c || typeof c !== "object") continue;
      if (!safeRelativePath(c.path)) continue;
      if (!hasText(c.quote) && !hasText(c.symbol)) continue;
      const abs = resolve(base, c.path);
      if (!abs.startsWith(base + sep)) continue;

      if (budget.remaining <= 0 || budget.msLeft <= 0) return null;
      if (realBase === undefined) {
        try {
          realBase = realpathSync(base);
        } catch {
          return null; // the root itself cannot be resolved: check nothing
        }
      }
      budget.remaining--;
      const started = performance.now();
      let r: ReadResult;
      try {
        r = readCited(abs, realBase);
      } finally {
        budget.msLeft -= performance.now() - started;
      }
      if (r.kind === "missing") return c.path;
      if (r.kind === "skip") continue; // outside the root, not a regular file, too large, unreadable
      if (!citationTextFound(r.text, c)) return c.path;
    }
    return null;
  } catch {
    return null;
  }
}
