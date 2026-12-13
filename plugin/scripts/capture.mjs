#!/usr/bin/env node
// `/memini:capture [pause|resume|status] [--session <id>]`: pause or resume
// automatic capture.
//
// Sets or clears a local flag file the capture hooks read (see "Capture pause"
// in _shared.mjs). No network and no server state: the pause is per machine.
// The default scope is the project; `--session <id>` narrows it to one session
// on hosts that can tell a skill its session id.

import { gatherFacts } from "./_client.gen.mjs";
import { capturePaused, setCapturePaused, pauseFlagPath } from "./_shared.mjs";

const args = process.argv.slice(2).filter((a) => a !== "--");
const action = args.find((a) => !a.startsWith("--")) || "status";
const si = args.indexOf("--session");
const wantsSession = si !== -1;
const sessionId = wantsSession ? args[si + 1] || "" : "";
const cwd = process.cwd();
const facts = gatherFacts(cwd, process.env);

function fail(msg) {
  console.error(msg);
  process.exit(1);
}

// A host that does not substitute the session placeholder passes it through
// literally; a flag keyed by that text would match no session.
if (wantsSession && (!sessionId || /[${}]/.test(sessionId) || sessionId.startsWith("--")))
  fail("capture: this host did not provide a session id, so session scope is unavailable. Run without --session to pause the project.");

const scope = wantsSession ? "session" : "project";
const key = { sessionId, facts, cwd };
const what = wantsSession ? `session ${sessionId}` : `this project (${facts.remote_url || facts.toplevel_path || cwd})`;

if (action === "pause") {
  if (!setCapturePaused(scope, key, true)) fail("capture: could not write the pause flag.");
  console.log(`Capture paused for ${what}.`);
  console.log("Turn capture, checkpoints, session digests and the auto-save nudge are off; recall still works.");
  console.log(`Explicit memory_remember calls are still stored. Resume with: capture resume${wantsSession ? " --session <id>" : ""}`);
} else if (action === "resume") {
  if (!setCapturePaused(scope, key, false)) fail("capture: could not remove the pause flag.");
  const left = capturePaused(key);
  console.log(`Capture resumed for ${what}.`);
  if (left) console.log(`Still paused at ${left} scope (${pauseFlagPath(left, key)}).`);
} else if (action === "status") {
  const state = capturePaused(key);
  console.log(state ? `Capture is paused (${state} scope): ${pauseFlagPath(state, key)}` : "Capture is running.");
} else {
  fail(`capture: unknown action "${action}". Use pause, resume or status.`);
}
