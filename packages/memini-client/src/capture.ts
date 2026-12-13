/**
 * Turn-capture text bounds.
 *
 * The user and assistant sides of a captured turn are truncated before the
 * write, under the server-resolved `capture_user_max_chars` /
 * `capture_assistant_max_chars` settings. Every JS/TS integration shares this
 * one implementation: the cut has three ways to go wrong and each of them is
 * silent, so it is not worth reproducing per client.
 */

/** The marker appended to a cut, matching the Go importer's truncateRunes. */
export const TRUNCATION_MARKER = "\n[...truncated]";

// Remove only complete envelopes emitted by memini integrations. The exact
// known tag names keep ordinary text mentioning a bare memini tag untouched.
export function stripInjectedContext(text: string): string {
  const envelope = /<(memini-(?:recall|context|pretool|memory-directive|compact-recovery))\b[^>]*>[\s\S]*?<\/\1>/gi;
  const stripped = text.replace(envelope, "");
  return stripped === text ? text : stripped.trim();
}

/**
 * Removes every `<private>…</private>` span from `text`: the convention a user
 * (or the model) wraps around text that must not be stored or sent to the
 * server. Callers strip before any length gate, truncation or fingerprint.
 *
 * Fails closed:
 *  - an unclosed `<private>` removes everything after it;
 *  - nested spans are depth-counted, so text between an inner `</private>` and
 *    the outer one is removed too;
 *  - a `</private>` with no opener removes only the tag.
 *
 * Tag names match case-insensitively and may carry whitespace or attributes.
 * Text without a tag is returned as is; nothing is trimmed.
 */
export function stripPrivate(text: string): string {
  if (typeof text !== "string" || text.toLowerCase().indexOf("private") === -1) return text;
  const tag = /<\s*(\/?)\s*private(?:\s[^>]*)?>/gi;
  let out = "";
  let depth = 0;
  let last = 0;
  let m: RegExpExecArray | null;
  while ((m = tag.exec(text)) !== null) {
    if (depth === 0) out += text.slice(last, m.index);
    if (m[1]) depth = Math.max(0, depth - 1);
    else depth++;
    last = tag.lastIndex;
  }
  if (depth === 0) out += text.slice(last);
  return out;
}

/**
 * Truncates `s` to `max` characters, appending TRUNCATION_MARKER when it cuts.
 * Returns `s` unchanged when `max <= 0` (uncapped) or when it already fits.
 *
 * Three details this exists to get right, all of which fail quietly:
 *
 *  - **`max = 0` means uncapped, not empty.** `"abc".slice(0, 0)` is `""`, so
 *    passing an uncapped setting straight to slice() captures nothing at all
 *    and the turn lands as an empty memory.
 *  - **Counts characters, not UTF-16 code units.** `String.prototype.slice`
 *    indexes code units, so a cut landing between the halves of an astral
 *    character's surrogate pair (emoji, some CJK extensions) emits a lone
 *    surrogate, which is not valid UTF-8 on the wire. Spreading into an array
 *    iterates by code point, so a character is never split. This also makes the
 *    bound agree with the server, which counts runes.
 *  - **A cut is marked.** Captured turns are recalled into an LLM's context
 *    later; a silently half-cut sentence reads exactly like a complete one, so
 *    the model answers confidently from a fragment. The marker is the only
 *    signal that the text is partial.
 */
export function truncateForCapture(s: string, max: number): string {
  // Anything that is not a positive finite number means "no cap". That covers 0
  // (uncapped by contract) and negatives, but also NaN, null, undefined, and
  // strings — effectiveSetting hands a server's value through as a bare cast
  // (`server[knob.wireKey] as T`), so a wrong type reaches here unvalidated. A
  // `max <= 0` test lets those through, and then `slice(0, NaN)` returns nothing
  // and the whole turn is replaced by the marker. Failing open (store the text)
  // is the only safe direction: this is the last step before the write.
  if (typeof max !== "number" || !Number.isFinite(max) || max <= 0) return s;
  const cap = Math.floor(max);

  // Fast path, and the reason this never allocates for a turn that fits: UTF-16
  // length is always >= the code-point count, so `s.length <= cap` proves it
  // fits without counting anything. Same trick as internal/embed/batched.go.
  if (s.length <= cap) return s;

  // Walk to the cut instead of spreading: `[...s]` materializes one array entry
  // per code point across the whole string to find an O(cap) prefix, which on a
  // multi-megabyte assistant turn is tens of milliseconds and tens of MB, on
  // every capture. Stepping by code point keeps a surrogate pair intact.
  let i = 0;
  for (let n = 0; i < s.length && n < cap; n++) {
    i += (s.codePointAt(i) as number) > 0xffff ? 2 : 1;
  }
  if (i >= s.length) return s; // cap lands past the end: nothing to cut, nothing to mark
  return s.slice(0, i) + TRUNCATION_MARKER;
}

export type CaptureSkip = "capture-off" | "degraded" | "empty" | "too-short";

/**
 * Whether a finished turn is captured, and the two sides to store if it is.
 * Every integration decides this the same way; the inputs are what the caller
 * resolved (the `capture` setting, whether the server handshake failed, the
 * `min_capture_chars` setting) plus the raw turn text.
 *
 * <private> spans are removed before the length gate, and each side is trimmed.
 * A side that is empty afterwards skips the turn: a reply alone, or a prompt
 * alone, is not a turn worth recalling, and a side that was private in full
 * means the other side is about text the user asked not to keep.
 * `minCaptureChars` counts characters (code points) of the user side, like the
 * capture bounds; a value that is not a positive number means no minimum.
 * Fixtures: test/fixtures/capture-gate-vectors.json.
 */
export function gateTurnCapture(input: {
  capture: boolean;
  degraded: boolean;
  minCaptureChars: number;
  userText: string;
  assistantText: string;
}): { userText: string; assistantText: string } | { skip: CaptureSkip } {
  if (!input.capture) return { skip: "capture-off" };
  if (input.degraded) return { skip: "degraded" };
  const userText = stripPrivate(String(input.userText ?? "")).trim();
  const assistantText = stripPrivate(String(input.assistantText ?? "")).trim();
  if (!userText || !assistantText) return { skip: "empty" };
  const min = input.minCaptureChars;
  if (typeof min === "number" && Number.isFinite(min) && min > 0 && userText.length < 2 * min) {
    let n = 0;
    for (const _ of userText) if (++n >= min) break;
    if (n < min) return { skip: "too-short" };
  }
  return { userText, assistantText };
}

/**
 * Builds the stored body of a captured turn from its two sides, applying each
 * side's bound. Callers pass the resolved settings values; 0 on either side
 * captures that side whole.
 */
export function buildTurnCapture(
  userText: string,
  assistantText: string,
  userMax: number,
  assistantMax: number,
): string {
  return `${truncateForCapture(stripInjectedContext(userText), userMax)}\n\n${truncateForCapture(stripInjectedContext(assistantText), assistantMax)}`;
}
