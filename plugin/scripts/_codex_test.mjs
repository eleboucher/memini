#!/usr/bin/env node
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import http from "node:http";
import { spawn, spawnSync } from "node:child_process";
import test from "node:test";

const root = path.resolve(path.dirname(new URL(import.meta.url).pathname), "..");
const fixtures = path.join(root, "test", "fixtures", "codex");

function fixture(name) {
  return fs.readFileSync(path.join(fixtures, name), "utf8");
}

function hook(script, payload, extra = {}) {
  const cache = fs.mkdtempSync(path.join(os.tmpdir(), "memini-codex-"));
  return spawnSync(process.execPath, [path.join(root, "scripts", script)], {
    input: payload,
    encoding: "utf8",
    cwd: root,
    env: {
      ...process.env,
      PLUGIN_ROOT: root,
      XDG_CACHE_HOME: cache,
      MEMINI_BASE_URL: "http://127.0.0.1:1",
      MEMINI_TIMEOUT_MS: "50",
      MEMINI_API_KEY: "super-secret-test-token",
      ...extra,
    },
  });
}

test("Codex startup and compact SessionStart use native context envelopes", () => {
  for (const name of ["session-start-startup.json", "session-start-compact.json"]) {
    const r = hook("session-start.mjs", fixture(name));
    assert.equal(r.status, 0);
    assert.ok(r.stdout, r.stderr);
    const out = JSON.parse(r.stdout);
    assert.equal(out.hookSpecificOutput.hookEventName, "SessionStart");
    assert.match(out.hookSpecificOutput.additionalContext, /memini-(?:memory-directive|compact-recovery)/);
    assert.doesNotMatch(r.stdout + r.stderr, /super-secret-test-token/);
  }
});

test("Codex apply_patch and Bash payloads buffer without leaking secrets", () => {
  const cache = fs.mkdtempSync(path.join(os.tmpdir(), "memini-codex-tools-"));
  const env = { XDG_CACHE_HOME: cache };
  for (const name of ["pre-tool-apply-patch.json", "post-tool-bash.json"]) {
    const script = name.startsWith("pre-") ? "pre-tool-use.mjs" : "post-tool-use.mjs";
    const r = hook(script, fixture(name), env);
    assert.equal(r.status, 0);
    assert.doesNotMatch(r.stdout + r.stderr, /super-secret-test-token/);
  }
});

test("Codex prompt recall and PreCompact fail soft with valid outputs", () => {
  const prompt = hook("user-prompt-submit.mjs", fixture("user-prompt.json"));
  assert.equal(prompt.status, 0);
  assert.equal(prompt.stdout, "");
  const compact = hook("pre-compact.mjs", fixture("pre-compact.json"));
  assert.equal(compact.status, 0);
  assert.deepEqual(JSON.parse(compact.stdout), {});
  assert.doesNotMatch(prompt.stderr + compact.stderr, /super-secret-test-token/);
});

test("Codex Stop ignores transcript paths and always returns valid JSON", () => {
  const r = hook("stop.mjs", fixture("stop.json"));
  assert.equal(r.status, 0);
  assert.ok(r.stdout, r.stderr);
  assert.deepEqual(JSON.parse(r.stdout), {});
  assert.doesNotMatch(r.stdout + r.stderr, /super-secret-test-token|must\/not\/be\/read/);
});

test("Codex wiring is documented-event-only", () => {
  const codex = JSON.parse(fs.readFileSync(path.join(root, "hooks", "hooks.codex.json")));
  assert.deepEqual(Object.keys(codex.hooks).sort(), [
    "PostToolUse", "PreCompact", "PreToolUse", "SessionEnd", "SessionStart", "Stop", "UserPromptSubmit",
  ].sort());
  assert.match(JSON.stringify(codex), /PLUGIN_ROOT/);
});

test("Codex SessionEnd stays inside the host's limit and cannot be async", () => {
  // codex-rs/hooks/src/events/session_end.rs: SessionEnd runs during teardown
  // with a 1 second default and a 3 second ceiling, and discovery.rs ignores
  // `async` on it.
  const codex = JSON.parse(fs.readFileSync(path.join(root, "hooks", "hooks.codex.json")));
  const [handler] = codex.hooks.SessionEnd.flatMap((group) => group.hooks);
  assert.equal(handler.timeout, 3);
  assert.equal(handler.async, undefined);
  assert.match(handler.command, /session-end\.mjs"$/);
});

// A local server that records every request, and a hook runner pointed at it.
async function recordingServer(prefix, extraEnv = {}) {
  const cache = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  const requests = [];
  const server = http.createServer((req, res) => {
    let body = "";
    req.on("data", (chunk) => (body += chunk));
    req.on("end", () => {
      requests.push({ url: req.url, body: body ? JSON.parse(body) : null });
      res.setHeader("content-type", "application/json");
      res.end(JSON.stringify(req.url === "/v1/handshake" ? { namespace: "codex/ns", settings: {} } : { id: "m1" }));
    });
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const env = {
    XDG_CACHE_HOME: cache,
    MEMINI_BASE_URL: `http://127.0.0.1:${server.address().port}`,
    MEMINI_TIMEOUT_MS: "2000",
    ...extraEnv,
  };
  const run = (script, payload) =>
    new Promise((resolve) => {
      const child = spawn(process.execPath, [path.join(root, "scripts", script)], {
        cwd: root,
        env: { ...process.env, PLUGIN_ROOT: root, MEMINI_API_KEY: "super-secret-test-token", ...env },
      });
      let stdout = "";
      child.stdout.on("data", (chunk) => (stdout += chunk));
      child.on("close", (status) => resolve({ status, stdout }));
      child.stdin.end(payload);
    });
  return { cache, requests, server, run };
}

test("Codex SessionEnd writes the digest, clears the session buffer and prints nothing", async () => {
  const { cache, requests, server, run } = await recordingServer("memini-codex-end-");
  try {
    await run("post-tool-use.mjs", fixture("post-tool-bash.json"));
    const buffer = path.join(cache, "memini", "sessions", "codex-tools.jsonl");
    assert.ok(fs.existsSync(buffer), "the Bash call is buffered");
    const end = await run("session-end.mjs", fixture("session-end.json"));
    assert.equal(end.status, 0);
    assert.equal(end.stdout, "");
    assert.equal(fs.existsSync(buffer), false, "the buffer is deleted");
    const digest = requests.find((r) => r.url === "/v1/memories" && r.body?.id === "session-end:codex-tools");
    assert.ok(digest, "the session digest is written");
    assert.equal(digest.body.metadata.reason, "other");
  } finally {
    server.close();
  }
});

test("neither hooks file carries a comment key", () => {
  // codex-rs/config/src/hook_config.rs marks HooksFile #[serde(deny_unknown_fields)],
  // so a "//" comment key aborts the whole file with "unknown field //, expected
  // description or hooks"; Claude Code keeps loading the file but warns
  // `hooks.json: unknown key "//" ignored` on every session.
  const codex = JSON.parse(fs.readFileSync(path.join(root, "hooks", "hooks.codex.json")));
  for (const key of Object.keys(codex))
    assert.ok(key === "description" || key === "hooks", `unknown top-level key ${key}`);
  const claude = JSON.parse(fs.readFileSync(path.join(root, "hooks", "hooks.claude.json")));
  assert.deepEqual(Object.keys(claude), ["hooks"]);
});

test("every Codex handler has a Windows command that bypasses run.sh", () => {
  // Codex runs hook commands through `cmd.exe /C` on Windows, which cannot execute
  // the POSIX run.sh; commandWindows overrides `command` under cfg!(windows).
  const codex = JSON.parse(fs.readFileSync(path.join(root, "hooks", "hooks.codex.json")));
  const handlers = Object.values(codex.hooks).flat().flatMap((group) => group.hooks);
  assert.equal(handlers.length, 7);
  for (const handler of handlers) {
    const script = handler.command.match(/([a-z-]+\.mjs)"$/)?.[1];
    assert.ok(script, `no script in ${handler.command}`);
    assert.equal(handler.commandWindows, `node "\${PLUGIN_ROOT}/scripts/${script}"`);
    assert.doesNotMatch(handler.commandWindows, /run\.sh/);
  }
});

test("each host loads only its own hooks file", () => {
  // Claude Code always loads hooks/hooks.json on top of the manifest path, so a
  // file there would run twice under Claude — once with ${PLUGIN_ROOT} unset.
  assert.equal(fs.existsSync(path.join(root, "hooks", "hooks.json")), false);
  const claude = JSON.parse(fs.readFileSync(path.join(root, ".claude-plugin", "plugin.json")));
  const codex = JSON.parse(fs.readFileSync(path.join(root, ".codex-plugin", "plugin.json")));
  assert.equal(claude.hooks, "./hooks/hooks.claude.json");
  assert.equal(codex.hooks, "./hooks/hooks.codex.json");
});

test("all eleven skills are installed with required safety invariants", () => {
  const dirs = fs.readdirSync(path.join(root, "skills")).sort();
  assert.deepEqual(dirs, ["backfill", "capture", "doctor", "forget", "handoff", "namespace", "pin", "recall", "recap", "remember", "status"]);
  assert.match(fs.readFileSync(path.join(root, "skills", "forget", "SKILL.md"), "utf8"), /explicit user\s+confirmation/i);
  assert.match(fs.readFileSync(path.join(root, "skills", "pin", "SKILL.md"), "utf8"), /existing tags plus/);
  for (const name of ["doctor", "backfill"])
    assert.match(fs.readFileSync(path.join(root, "skills", name, "SKILL.md"), "utf8"), /local memini binary/i);
});

test("Codex apply_patch PreToolUse recalls by the files the patch names", async () => {
  const cache = fs.mkdtempSync(path.join(os.tmpdir(), "memini-codex-patch-"));
  const client = await import("./_client.gen.mjs");
  const env = { ...process.env, PLUGIN_ROOT: root, XDG_CACHE_HOME: cache };
  // The hook is spawned from this process, so its ppid-keyed cache entry is ours.
  client.writeCachedHandshake(
    process.pid,
    root,
    client.gatherFacts(root, env),
    {
      namespace: "memini",
      namespace_source: "remote",
      identity: { authenticated: true },
      settings: {},
      settings_sources: {},
      read_set: [],
      server: { version: "test", default_namespace: "default" },
    },
    env,
  );
  const queries = [];
  const server = http.createServer((req, res) => {
    let body = "";
    req.on("data", (c) => (body += c));
    req.on("end", () => {
      res.setHeader("Content-Type", "application/json");
      if (req.url !== "/v1/search") return res.end("{}");
      queries.push(JSON.parse(body).query);
      res.end(JSON.stringify({ results: [{ memory: { id: "m1", content: "auth.go uses PASETO tokens" }, score: 0.9 }] }));
    });
  });
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  try {
    const stdout = await new Promise((done, reject) => {
      const child = spawn(process.execPath, [path.join(root, "scripts", "pre-tool-use.mjs")], {
        cwd: root,
        env: { ...env, MEMINI_BASE_URL: `http://127.0.0.1:${server.address().port}`, MEMINI_INJECT_TELEMETRY: "0" },
        stdio: ["pipe", "pipe", "inherit"],
      });
      let out = "";
      child.stdout.on("data", (c) => (out += c));
      child.on("close", () => done(out));
      child.on("error", reject);
      child.stdin.end(JSON.stringify({ ...JSON.parse(fixture("pre-tool-apply-patch.json")), cwd: root }));
    });
    assert.deepEqual(queries, ["apply_patch on auth.go"]);
    const out = JSON.parse(stdout);
    assert.equal(out.hookSpecificOutput.hookEventName, "PreToolUse");
    assert.match(out.hookSpecificOutput.additionalContext, /PASETO/);
    assert.equal(out.hookSpecificOutput.permissionDecision, undefined);
  } finally {
    server.closeAllConnections();
    await new Promise((r) => server.close(r));
  }
});

test("Codex hook entries set explicit timeouts and PreToolUse does not spawn on Bash", () => {
  const codex = JSON.parse(fs.readFileSync(path.join(root, "hooks", "hooks.codex.json")));
  for (const handler of Object.values(codex.hooks).flat().flatMap((group) => group.hooks))
    assert.ok(Number.isInteger(handler.timeout) && handler.timeout > 0, `no timeout on ${handler.command}`);
  assert.equal(codex.hooks.PreToolUse[0].matcher, "apply_patch|Edit|Write");
});

test("the slash commands are skills: no commands directory, and each name resolves to a skill", () => {
  // Claude Code exposes plugin skills as /memini:<name>, so a commands/ copy of
  // the same nine names only duplicated them.
  const claude = JSON.parse(fs.readFileSync(path.join(root, ".claude-plugin", "plugin.json")));
  assert.equal(claude.commands, undefined);
  assert.equal(claude.skills, "./skills/");
  assert.equal(fs.existsSync(path.join(root, "commands")), false);
  for (const name of ["backfill", "doctor", "forget", "handoff", "namespace", "pin", "recall", "remember", "status"]) {
    const skill = fs.readFileSync(path.join(root, "skills", name, "SKILL.md"), "utf8");
    assert.match(skill, new RegExp(`^name: ${name}$`, "m"), `skills/${name} must keep the command's name`);
    assert.doesNotMatch(skill, /CLAUDE_PLUGIN_ROOT|\$ARGUMENTS/, `skills/${name} must stay host-neutral`);
  }
});

const codexPrompt = (turnId, prompt) =>
  JSON.stringify({ session_id: "codex-turns", cwd: ".", turn_id: turnId, hook_event_name: "UserPromptSubmit", prompt });
const codexStop = (turnId, reply) =>
  JSON.stringify({
    session_id: "codex-turns",
    cwd: ".",
    turn_id: turnId,
    hook_event_name: "Stop",
    stop_hook_active: false,
    last_assistant_message: reply,
    transcript_path: "/must/not/be/read/codex.jsonl",
  });
const turnCaptures = (requests) =>
  requests.filter((r) => r.url === "/v1/memories" && r.body?.metadata?.source === "turn_capture");

test("Codex turn capture is off unless MEMINI_CODEX_CAPTURE_TURNS is set", async () => {
  const { cache, requests, server, run } = await recordingServer("memini-codex-turn-off-");
  try {
    await run("user-prompt-submit.mjs", codexPrompt("t1", "how do we deploy the service to staging?"));
    const stop = await run("stop.mjs", codexStop("t1", "Run make deploy."));
    assert.deepEqual(JSON.parse(stop.stdout), {});
    assert.equal(turnCaptures(requests).length, 0);
    assert.equal(fs.existsSync(path.join(cache, "memini", "sessions", "codex-turns.capturestate")), false, "no prompt is set aside");
  } finally {
    server.close();
  }
});

test("Codex turn capture pairs the prompt with last_assistant_message by turn_id", async () => {
  const { requests, server, run } = await recordingServer("memini-codex-turn-on-", { MEMINI_CODEX_CAPTURE_TURNS: "1" });
  try {
    await run("user-prompt-submit.mjs", codexPrompt("t1", "how do we deploy with <private>token abc123</private> to staging?"));
    const stop = await run("stop.mjs", codexStop("t1", "Run make deploy <private>abc123</private> first."));
    assert.deepEqual(JSON.parse(stop.stdout), {});
    assert.equal(turnCaptures(requests).length, 1);
    assert.equal(turnCaptures(requests)[0].body.content, "how do we deploy with  to staging?\n\nRun make deploy  first.");
    assert.equal(turnCaptures(requests)[0].body.metadata.session_id, "codex-turns");

    // The same turn again (Stop fires more than once per turn) is not stored twice.
    await run("stop.mjs", codexStop("t1", "Run make deploy <private>abc123</private> first."));
    assert.equal(turnCaptures(requests).length, 1);
    // A Stop for a turn whose prompt was never seen is not paired with the old prompt.
    await run("stop.mjs", codexStop("t2", "An answer to something else."));
    assert.equal(turnCaptures(requests).length, 1);
    // A prompt that is private in full skips the turn.
    await run("user-prompt-submit.mjs", codexPrompt("t3", "<private>all of this is secret</private>"));
    await run("stop.mjs", codexStop("t3", "A reply about the secret."));
    assert.equal(turnCaptures(requests).length, 1);
    assert.doesNotMatch(JSON.stringify(requests), /abc123|all of this is secret|must\/not\/be\/read/);
  } finally {
    server.close();
  }
});
