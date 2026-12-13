#!/usr/bin/env node
import assert from "node:assert/strict";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { spawn } from "node:child_process";
import test from "node:test";

const root = path.resolve(path.dirname(new URL(import.meta.url).pathname), "..");
const fixtures = path.join(root, "test", "fixtures", "copilot");

// Same isolation doctrine as _test.mjs: a developer's real config dir must
// never leak into a spawned hook (session-start syncs the credentials file).
process.env.XDG_CONFIG_HOME = fs.mkdtempSync(path.join(os.tmpdir(), "memini-config-"));

function fixture(name) {
  return fs.readFileSync(path.join(fixtures, name), "utf8");
}

// Strip ambient host markers: they would flip host detection underneath a
// test. COPILOT_ENV below is what Copilot CLI sets for a plugin hook.
function baseEnv() {
  const env = { ...process.env };
  for (const k of Object.keys(env)) if (k.startsWith("MEMINI_") || k.startsWith("CURSOR_") || k.startsWith("COPILOT_") || k.endsWith("PLUGIN_ROOT")) delete env[k];
  env.MEMINI_API_KEY = "super-secret-test-token";
  // 2000 ms, not a knife-edge: on a loaded CI runner the mock-backed recall
  // round-trip can hiccup past a tiny budget, and the hook then fails open
  // (exit 0, EMPTY stdout — correct production behavior) which the recall
  // assertions misread as "no injection". Dead-URL tests below fail instantly
  // (ECONNREFUSED) either way, so nothing here depends on a tight timeout.
  env.MEMINI_TIMEOUT_MS = "2000";
  return env;
}

function freshCache() {
  return fs.mkdtempSync(path.join(os.tmpdir(), "memini-copilot-"));
}

// Async spawn, never spawnSync: the mock server lives in THIS process, so a
// synchronous spawn would deadlock it.
function hook(script, payload, { cache, ...extra } = {}) {
  return new Promise((resolveProm, reject) => {
    const child = spawn(process.execPath, [path.join(root, "scripts", script)], {
      cwd: root,
      env: { ...baseEnv(), XDG_CACHE_HOME: cache ?? freshCache(), ...extra },
      stdio: ["pipe", "pipe", "pipe"],
    });
    let stdout = "";
    let stderr = "";
    child.stdout.on("data", (c) => (stdout += c));
    child.stderr.on("data", (c) => (stderr += c));
    child.on("close", (status) => resolveProm({ status, stdout, stderr }));
    child.on("error", reject);
    child.stdin.end(payload);
  });
}

const HANDSHAKE = {
  namespace: "copilot/ns",
  namespace_source: "remote",
  identity: { authenticated: true, key_name: "test-key" },
  settings: {},
  settings_sources: {},
  read_set: [{ namespace: "copilot/ns", origin: "primary" }],
  server: { version: "test-server", default_namespace: "default" },
};

const SEARCH_HIT = {
  results: [{ score: 0.9, memory: { id: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", content: "rotate tokens weekly", tier: "semantic" } }],
};

// Minimal memini mock: handshake + briefing served automatically, everything
// else recorded into `calls` ({method, url, ns, body}) for assertions.
function startMock() {
  const calls = [];
  return new Promise((resolveProm) => {
    const server = http.createServer((req, res) => {
      let body = "";
      req.on("data", (c) => (body += c));
      req.on("end", () => {
        if (req.method === "POST" && req.url === "/v1/activity/injected") {
          res.statusCode = 204;
          res.end();
          return;
        }
        if (req.method === "POST" && req.url === "/v1/handshake") {
          res.setHeader("Content-Type", "application/json");
          res.end(JSON.stringify(HANDSHAKE));
          return;
        }
        calls.push({ method: req.method, url: req.url, ns: req.headers["x-memini-namespace"], body });
        if (req.method === "GET" && req.url.startsWith("/v1/namespaces/briefing")) {
          res.setHeader("Content-Type", "application/json");
          res.end(JSON.stringify({ namespace: "copilot/ns", pinned: [], facts: [], procedures: [], recent: [] }));
          return;
        }
        if (req.method === "POST" && req.url === "/v1/search") {
          res.setHeader("Content-Type", "application/json");
          res.end(JSON.stringify(SEARCH_HIT));
          return;
        }
        if (req.method === "POST" && req.url === "/v1/memories") {
          res.setHeader("Content-Type", "application/json");
          res.end(JSON.stringify({ id: "bbbbbbbb-1111-4222-8333-444444444444" }));
          return;
        }
        res.statusCode = 404;
        res.end();
      });
    });
    server.listen(0, "127.0.0.1", () =>
      resolveProm({
        url: `http://127.0.0.1:${server.address().port}`,
        calls,
        close: () => new Promise((r) => server.close(r)),
      }),
    );
  });
}

const NO_LEAK = /super-secret-test-token/;

// Copilot CLI gives plugin hooks all three variables (copilot-cli changelog, 1.0.26).
const COPILOT_ENV = { COPILOT_PLUGIN_ROOT: root, PLUGIN_ROOT: root, CLAUDE_PLUGIN_ROOT: root };

test("hostKind: COPILOT_PLUGIN_ROOT wins over PLUGIN_ROOT; Codex and Claude are unchanged", async () => {
  const { hostKind, cacheKeys, hookCacheKey } = await import("./_shared.mjs");
  assert.equal(hostKind({ hook_event_name: "SessionStart" }, COPILOT_ENV), "copilot");
  assert.equal(hostKind({ hook_event_name: "SessionStart" }, { PLUGIN_ROOT: "/x" }), "codex");
  assert.equal(hostKind({ hook_event_name: "SessionStart" }, { CLAUDE_PLUGIN_ROOT: "/x" }), "claude");
  assert.equal(hostKind({ hook_event_name: "sessionStart" }, {}), "cursor");
  assert.deepEqual(cacheKeys({ session_id: "s-1" }, COPILOT_ENV), { ppid: hookCacheKey({ session_id: "s-1" }) });
});

test("Copilot SessionStart emits top-level additionalContext", async () => {
  const r = await hook("session-start.mjs", fixture("session-start.json"), {
    ...COPILOT_ENV,
    MEMINI_BASE_URL: "http://127.0.0.1:1",
  });
  assert.equal(r.status, 0, r.stderr);
  const out = JSON.parse(r.stdout);
  assert.deepEqual(Object.keys(out), ["additionalContext"]);
  assert.match(out.additionalContext, /memini-memory-directive/);
  assert.doesNotMatch(r.stdout + r.stderr, NO_LEAK);
});

test("Copilot file recall is delivered through PostToolUse additionalContext; the prompt hook does not search", async () => {
  const mock = await startMock();
  const cache = freshCache();
  const env = { ...COPILOT_ENV, MEMINI_BASE_URL: mock.url, cache };
  try {
    const start = await hook("session-start.mjs", fixture("session-start.json"), env);
    assert.equal(start.status, 0, start.stderr);

    // A command hook's userPromptSubmitted output is dropped by the host, so
    // the hook must not search or record anything as injected.
    const prompt = await hook("user-prompt-submit.mjs", fixture("user-prompt.json"), env);
    assert.equal(prompt.status, 0, prompt.stderr);
    assert.equal(prompt.stdout, "");
    assert.equal(mock.calls.filter((c) => c.url === "/v1/search").length, 0, "no undeliverable prompt search");
    const state = JSON.parse(fs.readFileSync(path.join(cache, "memini", "sessions", "copilot-session.injected.json"), "utf8"));
    assert.equal(state.n, 1, "the prompt counter still advances");
    assert.deepEqual(state.ids, {}, "nothing is recorded as injected");

    // The runtime tool name `view` counts as the allowlist's Read.
    const post = await hook("pre-tool-use.mjs", fixture("post-tool-view.json"), env);
    assert.equal(post.status, 0, post.stderr);
    const postOut = JSON.parse(post.stdout);
    assert.deepEqual(Object.keys(postOut), ["additionalContext"]);
    assert.match(postOut.additionalContext, /<memini-pretool tool="view" read-only>/);
    assert.match(postOut.additionalContext, /rotate tokens weekly/);

    const searches = mock.calls.filter((c) => c.url === "/v1/search");
    assert.equal(searches.length, 1);
    assert.equal(searches[0].ns, "copilot/ns");

    // The Claude tool name works too, and a tool outside the allowlist is silent.
    const read = await hook(
      "pre-tool-use.mjs",
      JSON.stringify({ ...JSON.parse(fixture("post-tool-view.json")), session_id: "copilot-other", tool_name: "Read", tool_input: { path: "internal/other.go" } }),
      env,
    );
    assert.equal(read.status, 0, read.stderr);
    const grep = await hook(
      "pre-tool-use.mjs",
      JSON.stringify({ ...JSON.parse(fixture("post-tool-view.json")), tool_name: "grep", tool_input: { pattern: "x" } }),
      env,
    );
    assert.equal(grep.status, 0, grep.stderr);
    assert.equal(grep.stdout, "");
    assert.doesNotMatch(prompt.stdout + prompt.stderr + post.stdout + post.stderr, NO_LEAK);
  } finally {
    await mock.close();
  }
});

test("Copilot PostToolUse buffers bash and create events, and marks a failed command", async () => {
  const cache = freshCache();
  const env = { ...COPILOT_ENV, cache, MEMINI_BASE_URL: "http://127.0.0.1:1" };
  const ok = await hook("post-tool-use.mjs", fixture("post-tool-bash.json"), env);
  assert.equal(ok.status, 0, ok.stderr);
  assert.equal(ok.stdout, "");
  const create = await hook(
    "post-tool-use.mjs",
    JSON.stringify({ ...JSON.parse(fixture("post-tool-bash.json")), tool_name: "create", tool_input: { path: "docs/new.md", file_text: "x" } }),
    env,
  );
  assert.equal(create.status, 0, create.stderr);
  const failed = await hook("post-tool-use.mjs", fixture("post-tool-failure.json"), env);
  assert.equal(failed.status, 0, failed.stderr);
  assert.equal(failed.stdout, "");
  const view = await hook("post-tool-use.mjs", JSON.stringify({ ...JSON.parse(fixture("post-tool-view.json")), session_id: "copilot-tools" }), env);
  assert.equal(view.status, 0, view.stderr);

  const events = fs
    .readFileSync(path.join(cache, "memini", "sessions", "copilot-tools.jsonl"), "utf8")
    .trim()
    .split("\n")
    .map((l) => JSON.parse(l));
  assert.deepEqual(
    events.map((e) => [e.tool, e.cmd, e.file, e.failed === true]),
    [
      ["bash", "go test ./...", "", false],
      ["create", "", "docs/new.md", false],
      ["bash", "go vet ./...", "", true],
    ],
    "reads are not session activity",
  );
});

test("Copilot Stop writes the checkpoint, never reads the transcript and never blocks", async () => {
  const mock = await startMock();
  const cache = freshCache();
  const env = { ...COPILOT_ENV, cache, MEMINI_BASE_URL: mock.url };
  const transcript = path.join(cache, "transcript.jsonl");
  fs.writeFileSync(
    transcript,
    [
      JSON.stringify({ type: "user", message: { content: "ship the auth change" } }),
      JSON.stringify({ type: "assistant", message: { id: "a1", content: [{ type: "text", text: "done, shipped <memory>secret fact</memory>" }] } }),
    ].join("\n"),
  );
  try {
    await hook("post-tool-use.mjs", fixture("post-tool-bash.json"), env);
    const r = await hook("stop.mjs", JSON.stringify({ ...JSON.parse(fixture("stop.json")), transcript_path: transcript }), env);
    assert.equal(r.status, 0, r.stderr);
    assert.deepEqual(JSON.parse(r.stdout), {}, "no decision: the agent is never forced into another turn");
    const writes = mock.calls.filter((c) => c.url === "/v1/memories").map((c) => JSON.parse(c.body));
    assert.equal(writes.length, 1, "the rolling checkpoint only: no turn capture, no inline extraction");
    assert.equal(writes[0].id, "stop:copilot-tools");
    assert.match(writes[0].content, /go test/);
    assert.doesNotMatch(r.stdout + r.stderr, NO_LEAK);
  } finally {
    await mock.close();
  }
});

test("Copilot PreCompact and SessionEnd stay side-effect-only with valid output", async () => {
  const mock = await startMock();
  const cache = freshCache();
  const env = { ...COPILOT_ENV, cache, MEMINI_BASE_URL: mock.url };
  try {
    const compact = await hook("pre-compact.mjs", fixture("pre-compact.json"), env);
    assert.equal(compact.status, 0, compact.stderr);
    assert.deepEqual(JSON.parse(compact.stdout), {});
    const end = await hook("session-end.mjs", fixture("session-end.json"), env);
    assert.equal(end.status, 0, end.stderr);
    assert.equal(end.stdout, "");
    assert.equal(mock.calls.filter((c) => c.url === "/v1/memories").length, 0);
  } finally {
    await mock.close();
  }
});

test("a hook given garbage on stdin exits 0 with nothing the host would act on", async () => {
  for (const script of ["session-start.mjs", "user-prompt-submit.mjs", "post-tool-use.mjs", "pre-tool-use.mjs", "stop.mjs", "pre-compact.mjs", "session-end.mjs"]) {
    const r = await hook(script, "not json", { ...COPILOT_ENV, MEMINI_BASE_URL: "http://127.0.0.1:1" });
    assert.equal(r.status, 0, `${script}: ${r.stderr}`);
    if (r.stdout) assert.equal(JSON.parse(r.stdout).decision, undefined, script);
  }
});

test("Copilot hooks file: version 1, no preToolUse, commands via COPILOT_PLUGIN_ROOT", () => {
  const copilot = JSON.parse(fs.readFileSync(path.join(root, "hooks", "hooks.copilot.json")));
  assert.equal(copilot.version, 1);
  // No PreToolUse: a command hook that crashes there denies the tool call.
  assert.deepEqual(
    Object.keys(copilot.hooks).sort(),
    ["PostToolUse", "PostToolUseFailure", "PreCompact", "SessionEnd", "SessionStart", "Stop", "UserPromptSubmit"].sort(),
  );
  for (const handlers of Object.values(copilot.hooks)) {
    for (const handler of handlers) {
      assert.equal(handler.type, "command");
      assert.match(handler.bash, /^"\$COPILOT_PLUGIN_ROOT\/scripts\/run\.sh" "\$COPILOT_PLUGIN_ROOT\/scripts\/[a-z-]+\.mjs"$/);
      assert.match(handler.powershell, /^node "\$env:COPILOT_PLUGIN_ROOT\/scripts\/[a-z-]+\.mjs"$/);
      assert.ok(fs.existsSync(path.join(root, "scripts", handler.bash.match(/([a-z-]+\.mjs)"$/)[1])));
      assert.ok(handler.timeoutSec > 0);
      // A matcher must be a valid regex or the host skips the entry.
      if (handler.matcher) new RegExp(`^(?:${handler.matcher})$`);
    }
  }
  const recall = copilot.hooks.PostToolUse.filter((h) => h.bash.includes("pre-tool-use.mjs"));
  assert.equal(recall.length, 1);
  for (const name of ["view", "Read", "edit", "create"]) assert.match(name, new RegExp(`^(?:${recall[0].matcher})$`));
});

test("Copilot manifest sits where Copilot CLI looks before the Claude one, and names its own files", () => {
  const manifest = JSON.parse(fs.readFileSync(path.join(root, ".github", "plugin", "plugin.json")));
  assert.equal(manifest.name, "memini");
  assert.equal(manifest.hooks, "./hooks/hooks.copilot.json");
  assert.equal(manifest.skills, "./skills/");
  assert.equal(manifest.mcpServers, "./.mcp.copilot.json");
  // Earlier lookup paths must stay empty, or they would shadow this manifest.
  assert.equal(fs.existsSync(path.join(root, ".plugin", "plugin.json")), false);
  assert.equal(fs.existsSync(path.join(root, "plugin.json")), false);
  // Default hook paths Copilot CLI (and Claude Code) would load on top.
  assert.equal(fs.existsSync(path.join(root, "hooks.json")), false);
  assert.equal(fs.existsSync(path.join(root, "hooks", "hooks.json")), false);
});

test("Copilot MCP config bundles no server", () => {
  // Plugin MCP config for remote servers is passed through without variable
  // expansion and replaces a same-named server in the user's own config, so a
  // bundled entry would shadow the user's remote server with a fixed URL.
  const config = JSON.parse(fs.readFileSync(path.join(root, ".mcp.copilot.json")));
  assert.deepEqual(config, { mcpServers: {} });
});
