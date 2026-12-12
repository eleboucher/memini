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

import { readFileSync, statSync } from "node:fs";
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
    for (const c of citations) {
      if (!c || typeof c !== "object") continue;
      if (!safeRelativePath(c.path)) continue;
      if (!hasText(c.quote) && !hasText(c.symbol)) continue;
      const abs = resolve(base, c.path);
      if (!abs.startsWith(base + sep)) continue;

      if (budget.remaining <= 0 || budget.msLeft <= 0) return null;
      budget.remaining--;
      const started = performance.now();
      let text: string | undefined;
      let missing = false;
      try {
        const st = statSync(abs);
        if (st.isDirectory()) missing = true;
        else if (st.size < CITE_MAX_FILE_BYTES) text = readFileSync(abs, "utf8");
      } catch (err: any) {
        if (err?.code === "ENOENT" || err?.code === "ENOTDIR") missing = true;
      } finally {
        budget.msLeft -= performance.now() - started;
      }
      if (missing) return c.path;
      if (text === undefined) continue; // too large or unreadable: not checked
      if (!citationTextFound(text, c)) return c.path;
    }
    return null;
  } catch {
    return null;
  }
}
