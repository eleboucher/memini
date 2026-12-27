import { test } from "node:test";
import assert from "node:assert/strict";
import plugin, {
  agentPolicy,
  applyRecallToggleChange,
  applyTemplate,
  approxTokens,
  baseNamespaceFor,
  buildWarnings,
  configDefaultRecall,
  createSessionContext,
  detectSystemKind,
  effectiveConfig,
  effectiveNamespace,
  fetchServer,
  fitByTokens,
  gatewayFacts,
  hasChannelContext,
  hostVersionSeamForTests,
  hostVersionSupportsWorkspacePromptBuilder,
  memoizeAsync,
  meminiListPath,
  modelRecallDecision,
  normalizeModelRecallPolicy,
  normalizeSenderAccess,
  openRecallToggleStore,
  parseRecallToggleArgs,
  perSenderGate,
  pinKeyFacts,
  recallToggleKey,
  registerMeminiCommands,
  registerMeminiTools,
  recallHardOff,
  readHostOpenClawVersion,
  renderRecallToggleStatus,
  resolveBaseNamespace,
  resolveConfig,
  resolveModelRecallGate,
  resolveModelRecallGateFromToolCtx,
  resolvePerSenderScope,
  resolveRecallGate,
  resolveSenderAccess,
  senderAccessDecision,
  sessionIdentity,
  sessionLive,
  shouldSkipSystemTurn,
  startsWithNoisePrefix,
  matchesSkipPattern,
  normalizeChannelAccountId,
  normalizeOpenClawIdentities,
  resolveOpenClawIdentity,
  senderIdentityFromCtx,
  senderNamespaceSegment,
  settleWorkspacePromptBuilderCarrier,
  stripRuntimePreambles,
  buildMeminiFlushPlan,
  createMeminiProviderRuntime,
  decodeMemoryProviderReference,
  encodeMemoryProviderReference,
  flushClaimKey,
  flushIdentity,
  mapSearchHitsToProviderHits,
  mapStoreOrigin,
  meminiFlushPlanGate,
  meminiLearnGuidance,
  meminiProviderCapabilities,
  meminiStoreRequestBody,
  openFlushDedupeStore,
  providerHealthFromReport,
  staticPluginGuidance,
  MEMORY_PROVIDER_ID,
  MEMINI_FLUSH_PERSISTENCE_TOOLS,
  MEMINI_FLUSH_LOOKUP_TOOLS,
  MEMINI_WORKSPACE_GUIDANCE_MIN_HOST_VERSION,
  type FlushDedupeStore,
  type ModelRecallDecision,
  type ModelRecallTable,
  type OpenClawIdentityRegistry,
  type SenderAccessDecision,
  type SenderAccessTable,
  type RecallToggleRecord,
  type RecallToggleStore,
  type ResolvedConfig,
  type SenderIdentity,
} from "../src/index.ts";
import { execSync } from "node:child_process";
import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

// A developer shell may export the real memini config; clear it so
// resolveConfig tests see the documented defaults (an exported MEMINI_NAMESPACE
// — the fish-universal-variable case this feature exists for — would
// otherwise fail every default-namespace assertion below).
for (const k of ["MEMINI_BASE_URL", "MEMINI_URL", "MEMINI_API_KEY", "MEMINI_TOKEN", "MEMINI_HOME", "MEMINI_NAMESPACE"]) {
  delete process.env[k];
}

type MeminiClient = Parameters<typeof registerMeminiTools>[1];

type RecordedCall = { method: string; path: string; body?: unknown; ns?: string };

function fakeClient(): MeminiClient & { calls: RecordedCall[] } {
  const calls: RecordedCall[] = [];
  return {
    calls,
    baseUrl: "http://localhost:8080",
    async postJson(path: string, body: unknown, ns?: string) {
      calls.push({ method: "POST", path, body, ns });
      return path.includes("search")
        ? { results: [{ memory: { content: "hit", summary: "", tier: "semantic" }, score: 0.9 }] }
        : { id: "m1" };
    },
    async postJsonResult(path: string, body: unknown, ns?: string) {
      calls.push({ method: "POST", path, body, ns });
      return { ok: true, data: { id: "m1" } };
    },
    async getJsonResult(path: string, ns?: string) {
      calls.push({ method: "GET", path, ns });
      return { ok: true, status: 200, data: {} };
    },
    async getJson(path: string, ns?: string) {
      calls.push({ method: "GET", path, ns });
      if (path.includes("briefing")) {
        return {
          namespace: "ns",
          scope_header: "Scope: ns ← acme(4)",
          pinned: [{ memory: { id: "p1", content: "pinned", tier: "semantic" } }],
          facts: [{ memory: { id: "f1", content: "org", tier: "semantic", namespace: "acme" }, from: "acme" }],
        };
      }
      return { memories: [{ id: "m1", content: "c", tier: "procedural", tags: ["auth"], metadata: { category: "bug_fixes" } }] };
    },
    async deleteJson(path: string, ns?: string) {
      calls.push({ method: "DELETE", path, ns });
      return {};
    },
  };
}

const baseCfg = (overrides: Partial<ResolvedConfig> = {}): ResolvedConfig => ({
  ...resolveConfig({ namespace_per_agent: false }),
  ...overrides,
});

function fakeHandshake(overrides: Record<string, any> = {}) {
  return {
    namespace: "acme/widget",
    namespace_source: "declared",
    identity: { authenticated: false },
    settings: {},
    settings_sources: {},
    read_set: [],
    server: { version: "test", default_namespace: "default" },
    ...overrides,
  };
}

// Build a SessionContext whose memo resolves instantly to `hs` without any
// network call — for tests that only care about how a given handshake result
// (or its absence) is merged, not about the handshake transport itself.
function fixedSessionContext(pluginConfig: any, hs: any, env: Record<string, string | undefined> = process.env): ReturnType<typeof createSessionContext> {
  const ctx = createSessionContext(pluginConfig, env, tmpdir());
  return {
    ...ctx,
    memo: { get: async () => hs, invalidate() {} },
  };
}

// --- resolveConfig: synchronous baseline (no handshake) -----------------------

test("resolveConfig: defaults match the documented contract", () => {
  const cfg: ResolvedConfig = resolveConfig(undefined);
  assert.equal(cfg.enabled, true);
  assert.equal(cfg.base_url, "http://localhost:8080");
  assert.equal(cfg.namespace, "openclaw");
  assert.equal(cfg.namespace_source, "default");
  assert.equal(cfg.namespace_per_agent, true);
  assert.equal(cfg.namespace_template, "{namespace}-{agent}");
  assert.equal(cfg.skip_without_agent, false);
  assert.equal(cfg.skip_system_turns, true);
  assert.deepEqual(cfg.system_kinds, ["heartbeat", "cron"]);
  assert.equal(cfg.fallback_on_error, true);
  // 30000, the shared client default — NOT the 5000 this used to be. The ceiling
  // must stay above the server's MEMINI_RERANK_TIMEOUT (10s): the server degrades
  // a slow rerank to composite order, but a client that hangs up first receives
  // nothing at all, so a cross-encoder presented as "memory is broken".
  assert.equal(cfg.timeout_ms, 30000);
  assert.equal(cfg.expose_tools, true);
  assert.equal(cfg.recall_limit, 5);
});

test("resolveConfig: base_url falls back to MEMINI_BASE_URL, config wins, retired aliases are IGNORED", () => {
  try {
    // The MEMINI_URL alias is retired everywhere: readBootstrap (the
    // handshake/pins/status transport) never honored it, and a data plane
    // that did would split the two across different servers.
    process.env.MEMINI_URL = "http://alias:8080";
    assert.equal(resolveConfig(undefined).base_url, "http://localhost:8080");
    process.env.MEMINI_BASE_URL = "http://canonical:8080";
    assert.equal(resolveConfig(undefined).base_url, "http://canonical:8080");
    assert.equal(resolveConfig({ base_url: "http://cfg:9000" }).base_url, "http://cfg:9000");
  } finally {
    delete process.env.MEMINI_BASE_URL;
    delete process.env.MEMINI_URL;
  }
});

test("resolveConfig: explicit recall_limit survives, zero/negative/non-finite fall back", () => {
  assert.equal(resolveConfig({ recall_limit: 12 }).recall_limit, 12);
  assert.equal(resolveConfig({ recall_limit: 0 }).recall_limit, 5);
  assert.equal(resolveConfig({ recall_limit: Number.NaN }).recall_limit, 5);
});

test("effectiveNamespace: return type is `string | null`", () => {
  const a: string | null = effectiveNamespace(baseCfg({ namespace_per_agent: true, namespace_template: "{agent}" }), { agentId: "alice" });
  assert.equal(a, "alice");

  const b: string | null = effectiveNamespace(
    baseCfg({ namespace_per_agent: true, skip_without_agent: true, namespace_template: "{agent}" }),
    {},
  );
  assert.equal(b, null);

  const c: string | null = effectiveNamespace(baseCfg({ namespace_per_agent: false }), { agentId: "alice" });
  assert.equal(c, "openclaw");
});

test("effectiveNamespace: resolves ctx.agentId, else the sessionKey agent segment", () => {
  const cfg = baseCfg({ namespace_per_agent: true, namespace_template: "{agent}" });
  assert.equal(effectiveNamespace(cfg, { agentId: "alice" }), "alice");
  assert.equal(effectiveNamespace(cfg, { sessionKey: "agent:carol:main" }), "carol");
});

test("effectiveNamespace: per-agent mode falls back to base when no id", () => {
  const cfg = baseCfg({ namespace_per_agent: true, namespace_template: "{agent}" });
  assert.equal(effectiveNamespace(cfg, {}), "openclaw");
});

test("applyTemplate: substitutes namespace/agent and collapses dropped-segment slashes", () => {
  assert.equal(applyTemplate("{namespace}-{agent}", { namespace: "openclaw", agent: "alice" }), "openclaw-alice");
  assert.equal(applyTemplate("{agent}", { agent: "alice" }), "alice");
  assert.equal(applyTemplate("{tenant}/{project}/{agent}", { agent: "alice" }), "alice");
  assert.equal(applyTemplate("{namespace}/{agent}", { namespace: "work/openclaw", agent: "miso" }), "work/openclaw/miso");
});

test("detectSystemKind: reads ctx.trigger, case-insensitive, exact match", () => {
  assert.equal(detectSystemKind({ trigger: "heartbeat" }), "heartbeat");
  assert.equal(detectSystemKind({ trigger: "CRON" }), "cron");
  // "user" turns and unknown triggers are not system turns
  assert.equal(detectSystemKind({ trigger: "user" }), "");
  assert.equal(detectSystemKind({ trigger: "budget" }), "");
  assert.equal(detectSystemKind({}), "");
});

test("shouldSkipSystemTurn: gates only when both flags are on", () => {
  assert.equal(shouldSkipSystemTurn(baseCfg({ skip_system_turns: false }), { trigger: "heartbeat" }), false);
  assert.equal(shouldSkipSystemTurn(baseCfg({ skip_system_turns: true }), { trigger: "user" }), false);
  assert.equal(shouldSkipSystemTurn(baseCfg({ skip_system_turns: true }), { trigger: "heartbeat" }), true);
});

// --- per-agent capture/recall overrides (config `agents`) ---------------------

test("resolveConfig: agents defaults to empty; rows normalize to capture/recall booleans", () => {
  assert.deepEqual(resolveConfig({}).agents, {});
  assert.deepEqual(resolveConfig({ agents: undefined }).agents, {});
  // A non-object (even an array) is not a map — treated as unset.
  assert.deepEqual(resolveConfig({ agents: "oops" }).agents, {});
  assert.deepEqual(resolveConfig({ agents: [{ id: "x" }] }).agents, {});

  const cfg = resolveConfig({
    agents: {
      utils: { capture: false, recall: false },
      // Unset flags stay unset — agentPolicy applies the defaults.
      "recall-only": { capture: false },
      tuned: { recall: true },
      // Numeric keys arrive as strings, and keys are trimmed.
      "  trimmed ": { recall: false },
    },
  });
  assert.deepEqual(cfg.agents["utils"], { capture: false, recall: false });
  assert.deepEqual(cfg.agents["recall-only"], { capture: false });
  assert.deepEqual(cfg.agents["tuned"], { recall: true });
  assert.deepEqual(cfg.agents["trimmed"], { recall: false });
});

test("resolveConfig: agents drops malformed rows instead of coercing them", () => {
  const cfg = resolveConfig({
    agents: {
      notAnObject: "off",
      // A non-boolean flag is not a policy value — dropped, default stays on.
      stringFalse: { capture: "false" },
    },
  });
  assert.deepEqual(Object.keys(cfg.agents).sort(), ["stringFalse"]);
  assert.deepEqual(agentPolicy(cfg, { agentId: "stringFalse" }), { capture: true, recall: true });
});

test("resolveConfig: agents rejects reserved keys silently; the compiled table is null-prototype (audit F3)", () => {
  // A JS object literal would SET the prototype for "__proto__"; JSON.parse
  // creates the OWN enumerable property — the shape JSON-parsed config
  // actually carries. Reserved ids cannot name a real agent, so they are
  // dropped (SILENTLY — this normalizer has no warnings channel, same doctrine
  // as its malformed-row drops) and the table is built with a null prototype,
  // so no assignment can ever hit a prototype setter.
  const cfg = resolveConfig({
    agents: JSON.parse(
      '{"__proto__": {"capture": false}, "constructor": {"recall": false}, "prototype": {"recall": false}, "utils": {"capture": false}}',
    ),
  });
  assert.equal(Object.getPrototypeOf(cfg.agents), null, "null-prototype: lookups never resolve inherited members");
  assert.deepEqual(Object.keys(cfg.agents), ["utils"], "the reserved rows drop; the real row survives");
  // The real agent's row is unaffected; reserved-shaped agent ids resolve
  // nothing and keep the default (full automatic memory).
  assert.deepEqual(agentPolicy(cfg, { agentId: "utils" }), { capture: false, recall: true });
  assert.deepEqual(agentPolicy(cfg, { agentId: "__proto__" }), { capture: true, recall: true });
  assert.deepEqual(agentPolicy(cfg, { agentId: "constructor" }), { capture: true, recall: true });
  assert.deepEqual(agentPolicy(cfg, { agentId: "prototype" }), { capture: true, recall: true });
});

test("agentPolicy: unlisted agents and agentless turns keep the full automatic memory", () => {
  const cfg = baseCfg({ agents: { utils: { capture: false, recall: false } } });
  assert.deepEqual(agentPolicy(cfg, { agentId: "someone-else" }), { capture: true, recall: true });
  assert.deepEqual(agentPolicy(cfg, {}), { capture: true, recall: true });
  // Config shapes without an `agents` key at all.
  assert.deepEqual(agentPolicy(baseCfg(), { agentId: "utils" }), { capture: true, recall: true });
});

test("agentPolicy: resolves the turn's agent id the same way namespaces do", () => {
  const cfg = baseCfg({
    agents: { utils: { capture: false, recall: false }, ghost: { capture: false } },
  });
  // ctx.agentId wins; the sessionKey agent segment is the fallback.
  assert.deepEqual(agentPolicy(cfg, { agentId: "utils" }), { capture: false, recall: false });
  assert.deepEqual(agentPolicy(cfg, { sessionKey: "agent:utils:main" }), { capture: false, recall: false });
  // Partial rows are recall-only: capture off, recall on.
  assert.deepEqual(agentPolicy(cfg, { agentId: "ghost" }), { capture: false, recall: true });
  // Keys match verbatim (case-sensitive, unsanitized).
  assert.deepEqual(agentPolicy(cfg, { agentId: "GHOST" }), { capture: true, recall: true });
});

test("sessionIdentity: prefers sessionId over sessionKey/runId", () => {
  assert.equal(
    sessionIdentity({ sessionId: "sess-1", runId: "r-2", sessionKey: "agent:alice:cron:x" }),
    "sess-1",
  );
});

test("sessionIdentity: empty when no identifier resolves", () => {
  assert.equal(sessionIdentity({}), "");
  assert.equal(sessionIdentity({ runId: "" }), "");
});

test("sessionIdentity: never falls back to the agent id (that would be too coarse)", () => {
  assert.equal(sessionIdentity({ agentId: "alice" }), "");
});

test("stripRuntimePreambles: drops a single untrusted-metadata block, keeps the message", () => {
  const text = "Conversation info (untrusted metadata):\n```json\n{\"chat_id\":1}\n```\nhello there";
  assert.equal(stripRuntimePreambles(text), "hello there");
});

test("stripRuntimePreambles: drops multiple stacked blocks", () => {
  const text =
    "Chat info (untrusted metadata):\n```\n{}\n```\n" +
    "Sender info (untrusted metadata):\n```json\n{}\n```\n" +
    "actual message";
  assert.equal(stripRuntimePreambles(text), "actual message");
});

test("stripRuntimePreambles: leaves a normal message untouched", () => {
  assert.equal(stripRuntimePreambles("plain message"), "plain message");
  assert.equal(stripRuntimePreambles(""), "");
});

// Ground truth: the exact shape of a cron turn found captured in production —
// "User: [cron:<uuid> <name>] <task>". The role label defeats a bare
// startsWith("[cron:"), which is how this leaked into the corpus.
test("startsWithNoisePrefix: real production cron turn behind a User: label is noise", () => {
  const text =
    "User: [cron:b571428f-243c-4604-919e-effb800d44c0 homelab-peers-commits] " +
    "You are a homelab commit watcher. Check these repos and post to Discord.";
  assert.equal(startsWithNoisePrefix(text), true);
});

test("matchesSkipPattern: matches a marker mid-content, case-insensitively, on either side of the turn", () => {
  const patterns = ["type: image generation task"];
  const turn = "Make me a picture of a cat\nSure — TYPE: Image Generation Task\nnode: ksampler ...";
  assert.equal(matchesSkipPattern(turn, patterns), true);
});

test("matchesSkipPattern: empty or undefined patterns is a no-op", () => {
  assert.equal(matchesSkipPattern("type: image generation task", []), false);
  assert.equal(matchesSkipPattern("type: image generation task", undefined), false);
});

test("matchesSkipPattern: a loose topical mention is not skipped without the exact marker", () => {
  assert.equal(
    matchesSkipPattern("we talked about image generation yesterday", ["type: image generation task"]),
    false,
  );
});

test("startsWithNoisePrefix: bare and role-labelled markers both match", () => {
  assert.equal(startsWithNoisePrefix("[cron:abc job] do a thing"), true);
  assert.equal(startsWithNoisePrefix("User: [Subagent Context] delegated task"), true);
  assert.equal(startsWithNoisePrefix("Assistant: [cron:x] ..."), true);
});

test("startsWithNoisePrefix: a real message that merely mentions a marker is kept", () => {
  assert.equal(startsWithNoisePrefix("User: how do I write a [cron: job]?"), false);
  assert.equal(startsWithNoisePrefix("please set up a cron for backups"), false);
});

test("resolveConfig: min_capture_chars off by default; config and env override", () => {
  assert.equal(resolveConfig({}).min_capture_chars, 0);
  assert.equal(resolveConfig({ min_capture_chars: 30 }).min_capture_chars, 30);
  process.env.MEMINI_MIN_CAPTURE_CHARS = "25";
  assert.equal(resolveConfig({}).min_capture_chars, 25);
  delete process.env.MEMINI_MIN_CAPTURE_CHARS;
});

test("resolveConfig: home is unset by default; config wins over MEMINI_HOME env", () => {
  assert.equal(resolveConfig({}).home, undefined);
  process.env.MEMINI_HOME = "personal/acme";
  assert.equal(resolveConfig({}).home, "personal/acme");
  assert.equal(resolveConfig({ home: "personal/other" }).home, "personal/other");
  delete process.env.MEMINI_HOME;
});

test("stripRuntimePreambles: returns empty when the turn is only metadata", () => {
  const text = "Conversation info (untrusted metadata):\n```\n{}\n```";
  assert.equal(stripRuntimePreambles(text), "");
});

// --- Flat-format tests (regression: original regex only matched fenced blocks) ---

test("stripRuntimePreambles: flat-format single block strips metadata, keeps message", () => {
  const text =
    "Conversation info (untrusted metadata):\n" +
    "chat_id=abc\n" +
    "message_id=def\n" +
    "sender_id=ghi\n" +
    "group_space=channel\n" +
    "is_group_chat=false\n" +
    "User: Hello world";
  assert.equal(stripRuntimePreambles(text), "User: Hello world");
});

test("stripRuntimePreambles: flat-format multiple consecutive blocks stripped", () => {
  const text =
    "Conversation info (untrusted metadata):\n" +
    "chat_id=abc\n" +
    "message_id=def\n" +
    "Sender (untrusted metadata):\n" +
    "sender_id=ghi\n" +
    "User: Hello world";
  assert.equal(stripRuntimePreambles(text), "User: Hello world");
});

test("stripRuntimePreambles: mixed format — one fenced block, one flat block", () => {
  const text =
    "Conversation info (untrusted metadata):\n" +
    "```json\n" +
    '{"chat_id": "abc"}\n' +
    "```\n" +
    "Sender (untrusted metadata):\n" +
    "sender_id=ghi\n" +
    "User: Hello world";
  assert.equal(stripRuntimePreambles(text), "User: Hello world");
});

test("stripRuntimePreambles: flat format, metadata only (no actual message) → empty", () => {
  const text =
    "Conversation info (untrusted metadata):\n" +
    "chat_id=abc\n" +
    "message_id=def";
  assert.equal(stripRuntimePreambles(text), "");
});

test("stripRuntimePreambles: user message containing `=` without metadata label is untouched", () => {
  assert.equal(stripRuntimePreambles("User: Set foo=bar please"), "User: Set foo=bar please");
});

test("stripRuntimePreambles: flat block, no blank line, following message contains `=` — kept (no over-strip)", () => {
  // Regression: a greedy flat matcher (`[^\n]*=[^\n]*`) would swallow the
  // "User: set FOO=bar" line too, because it also contains `=`. The key anchor
  // stops the run at the first line that isn't a bare key=value.
  const text =
    "Conversation info (untrusted metadata):\n" +
    "chat_id=abc\n" +
    "message_id=def\n" +
    "User: set FOO=bar please";
  assert.equal(stripRuntimePreambles(text), "User: set FOO=bar please");
});

test("stripRuntimePreambles: fenced format still works (regression)", () => {
  const text = "Conversation info (untrusted metadata):\n```json\n{\"chat_id\":1}\n```\nhello there";
  assert.equal(stripRuntimePreambles(text), "hello there");
});

// Production format: User: prefix, pretty-printed JSON, nested objects.

test("stripRuntimePreambles: production format — User: prefix + pretty-printed JSON", () => {
  const text = [
    "User: Conversation info (untrusted metadata):",
    "```json",
    "{",
    '  "chat_id": "C12345678",',
    '  "message_id": "M98765432",',
    '  "sender": {',
    '    "id": "U123456",',
    '    "name": "Alice",',
    '    "username": "alice"',
    "  },",
    '  "group_space": "general",',
    '  "is_group_chat": false',
    "}",
    "```",
    "",
    "User: Hello does memini work fine?",
  ].join("\n");
  assert.equal(stripRuntimePreambles(text), "User: Hello does memini work fine?");
});

test("stripRuntimePreambles: production format — multiple blocks", () => {
  const text = [
    "User: Conversation info (untrusted metadata):",
    "```json",
    "{",
    '  "chat_id": "C123",',
    '  "message_id": "M456",',
    "}",
    "```",
    "",
    "Location (untrusted metadata):",
    "```json",
    "{",
    '  "latitude": 37.7749,',
    '  "longitude": -122.4194',
    "}",
    "```",
    "",
    "User: What's the weather?",
  ].join("\n");
  assert.equal(stripRuntimePreambles(text), "User: What's the weather?");
});

test("stripRuntimePreambles: production format — metadata only → empty", () => {
  const text = [
    "User: Conversation info (untrusted metadata):",
    "```json",
    "{",
    '  "chat_id": "C123",',
    '  "is_group_chat": true',
    "}",
    "```",
  ].join("\n");
  assert.equal(stripRuntimePreambles(text), "");
});

test("meminiListPath: tiers, tags, metadata, limit", () => {
  assert.equal(
    meminiListPath({ tiers: ["procedural"], tags: ["auth"], metadata: { category: "bug_fixes" }, limit: 20 }),
    "/v1/memories?tier=procedural&tag=auth&meta=category%3Dbug_fixes&limit=20",
  );
  assert.equal(meminiListPath({}), "/v1/memories");
  assert.equal(meminiListPath({ limit: 0 }), "/v1/memories");
  assert.equal(meminiListPath({ limit: 1.5 }), "/v1/memories");
});

type ToolDef = {
  name: string;
  description: string;
  parameters: unknown;
  execute: (id: string, params: Record<string, unknown>) => Promise<{ content: { type: string; text: string }[] }>;
};

type ToolFactory = (ctx: Record<string, unknown>) => ToolDef | ToolDef[];
type RegisterOpts = { optional?: boolean; names?: string[] };

// collectTools materializes the registered factory with `ctx` — the per-agent
// OpenClawPluginToolContext OpenClaw hands the factory (identity lives here, not
// on the execute call). `hs` is the (possibly undefined) handshake this test's
// SessionContext's memo resolves to instantly.
function collectTools(
  hs: any = fakeHandshake(),
  pluginConfig: any = { namespace_per_agent: false },
  ctx: Record<string, unknown> = {},
) {
  let factory: ToolFactory | undefined;
  let opts: RegisterOpts | undefined;
  const api = {
    logger: { warn() {} },
    registerTool: (f: ToolFactory, o: RegisterOpts) => {
      factory = f;
      opts = o;
    },
  };
  const client = fakeClient();
  const sessionCtx = fixedSessionContext(pluginConfig, hs);
  registerMeminiTools(api, client, sessionCtx);
  const tools = factory ? ([] as ToolDef[]).concat(factory(ctx)) : [];
  return { byName: Object.fromEntries(tools.map((d) => [d.name, d])), opts, client, sessionCtx };
}

test("registerMeminiTools: registers one optional factory naming all tools", () => {
  const { opts } = collectTools();
  assert.equal(opts?.optional, true);
  assert.deepEqual(
    [...(opts?.names ?? [])].sort(),
    ["memory_briefing", "memory_forget", "memory_list", "memory_recall", "memory_remember"],
  );
});

test("registerMeminiTools: memory_recall shapes the request body from typed params", async () => {
  const { byName, client } = collectTools();
  await byName.memory_recall.execute("id", { query: "auth race", tags: ["auth"], metadata: { category: "bug_fixes" } });
  const call = client.calls.at(-1);
  assert.ok(call);
  assert.equal(call.method, "POST");
  assert.equal(call.path, "/v1/search");
  assert.deepEqual(call.body, {
    query: "auth race",
    limit: 5,
    tags: ["auth"],
    metadata: { category: "bug_fixes" },
  });
});

test("registerMeminiTools: memory_recall exposes scope and forwards only the known vocabulary", async () => {
  const { byName, client } = collectTools();
  const schema: any = byName.memory_recall.parameters;
  assert.deepEqual(schema.properties.scope.enum, ["project", "full", "everywhere"]);

  await byName.memory_recall.execute("id", { query: "q", scope: "everywhere" });
  assert.equal((client.calls.at(-1)?.body as any).scope, "everywhere");

  // Omitted: nothing on the wire, so the server's "full" default applies.
  await byName.memory_recall.execute("id", { query: "q" });
  assert.equal("scope" in (client.calls.at(-1)?.body as any), false);

  // The deprecated REST alias is not model-facing; forwarding it would 400.
  await byName.memory_recall.execute("id", { query: "q", scope: "subtree" });
  assert.equal("scope" in (client.calls.at(-1)?.body as any), false);
});

test("registerMeminiTools: memory_remember forwards visibility verbatim — the server owns the chain", async () => {
  const { byName, client } = collectTools();
  await byName.memory_remember.execute("id", { content: "fact", visibility: "personal" });
  assert.equal((client.calls.at(-1)?.body as any).visibility, "personal");

  // An ancestor name is in no client-side enum: only the server knows this
  // namespace's chain, so the name goes through untouched.
  await byName.memory_remember.execute("id", { content: "fact", visibility: "acme" });
  assert.equal((client.calls.at(-1)?.body as any).visibility, "acme");

  await byName.memory_remember.execute("id", { content: "fact" });
  assert.equal("visibility" in (client.calls.at(-1)?.body as any), false);
});

test("registerMeminiTools: memory_briefing GETs the header-scoped briefing and keeps the Scope line", async () => {
  const { byName, client } = collectTools();
  const out = await byName.memory_briefing.execute("id", { scope: "full" });
  const call = client.calls.at(-1);
  // Header-scoped endpoint: the namespace is never in the path.
  assert.equal(call?.path, "/v1/namespaces/briefing?scope=full");
  const res = JSON.parse(out.content[0].text);
  assert.equal(res.scope_header, "Scope: ns ← acme(4)");
  assert.equal(res.pinned[0].id, "p1");
  // Provenance survives: an inherited fact says which ancestor it came from, and
  // a primary-namespace one carries no "from" at all.
  assert.equal(res.facts[0].from, "acme");
  assert.equal("from" in res.pinned[0], false);
});

test("registerMeminiTools: memory_remember drops invalid/omitted tier so the server classifies", async () => {
  const { byName, client } = collectTools();
  await byName.memory_remember.execute("id", { content: "fact", tier: "bogus" });
  let call = client.calls.at(-1);
  assert.ok(call);
  assert.deepEqual(call.body, { content: "fact" });
  await byName.memory_remember.execute("id", { content: "fact" });
  call = client.calls.at(-1);
  assert.ok(call);
  assert.deepEqual(call.body, { content: "fact" });
  await byName.memory_remember.execute("id", { content: "fact", tier: "episodic" });
  call = client.calls.at(-1);
  assert.ok(call);
  assert.deepEqual(call.body, { content: "fact", tier: "episodic" });
});

test("registerMeminiTools: tool namespace resolves per-agent from the factory ctx", async () => {
  const { byName, client } = collectTools(
    fakeHandshake({ namespace: "team" }),
    { namespace_per_agent: true, namespace_template: "{namespace}-{agent}" },
    { agentId: "miso" },
  );
  await byName.memory_list.execute("id", {});
  assert.equal(client.calls.at(-1)?.ns, "team-miso");
});

test("resolveConfig: recall_max_tokens — config wins, else MEMINI_INJECT_RECALL_MAX_TOK, else the shared 250 default", () => {
  const prev = process.env.MEMINI_INJECT_RECALL_MAX_TOK;
  try {
    delete process.env.MEMINI_INJECT_RECALL_MAX_TOK;
    // The built-in default flipped from 0 (uncapped) to 250 with the
    // server-enforced budget work — the knob is shared via @memini/client's
    // BEHAVIOR_KNOBS, so every integration moves in lockstep.
    assert.equal(resolveConfig({}).recall_max_tokens, 250);
    assert.equal(resolveConfig({ recall_max_tokens: 120 }).recall_max_tokens, 120);
    process.env.MEMINI_INJECT_RECALL_MAX_TOK = "80";
    assert.equal(resolveConfig({}).recall_max_tokens, 80);
    // config still wins over the env fallback
    assert.equal(resolveConfig({ recall_max_tokens: 200 }).recall_max_tokens, 200);
    // malformed env falls back to the default
    process.env.MEMINI_INJECT_RECALL_MAX_TOK = "nope";
    assert.equal(resolveConfig({}).recall_max_tokens, 250);
  } finally {
    if (prev === undefined) delete process.env.MEMINI_INJECT_RECALL_MAX_TOK;
    else process.env.MEMINI_INJECT_RECALL_MAX_TOK = prev;
  }
});

// --- namespace resolution: env > handshake > config > "openclaw" -------------

function tmpProject(withGit = true): string {
  const dir = mkdtempSync(join(tmpdir(), "openclaw-memini-proj-"));
  if (withGit) {
    execSync("git init -q", { cwd: dir });
    execSync("git remote add origin https://example.com/acme/widget.git", { cwd: dir });
  }
  return dir;
}

test("resolveBaseNamespace: the default is still the literal openclaw, with no cwd derivation", () => {
  // Load-bearing: this is a gateway harness where the cwd is usually meaningless.
  // Deriving from it would silently relocate every existing install's memory.
  assert.deepEqual(resolveBaseNamespace(undefined, {}), { namespace: "openclaw", source: "default" });
  assert.deepEqual(resolveBaseNamespace({}, {}), { namespace: "openclaw", source: "default" });
});

test("resolveBaseNamespace: MEMINI_NAMESPACE is honored, and an explicit config value beats the default", () => {
  assert.deepEqual(resolveBaseNamespace({}, { MEMINI_NAMESPACE: "team/eu" }), { namespace: "team/eu", source: "env" });
  // Config loses to the env pin, wins over the default.
  assert.equal(resolveBaseNamespace({ namespace: "cfg" }, { MEMINI_NAMESPACE: "pinned" }).namespace, "pinned");
  assert.deepEqual(resolveBaseNamespace({ namespace: "cfg" }, {}), { namespace: "cfg", source: "config" });
});

test("gatewayFacts: cwd_basename + daemon-cwd toplevel_path + declared_namespace, no git derivation", () => {
  const facts = gatewayFacts({ namespace: "team" }, "/some/gateway/dir");
  assert.deepEqual(facts, {
    cwd_basename: "dir",
    toplevel_path: "/some/gateway/dir",
    declared_namespace: "team",
  });
  // declared_namespace comes from CONFIG, never from MEMINI_NAMESPACE.
  const noConfig = gatewayFacts({}, "/x/y");
  assert.deepEqual(noConfig, { cwd_basename: "y", toplevel_path: "/x/y", declared_namespace: "openclaw" });
});

test("gatewayFacts: toplevel_path is the RESOLVED raw cwd, never a git toplevel", () => {
  // A gateway running in a subdirectory of some repo must report ITS cwd, not
  // the repo root: the pin identity is this install, not whatever checkout it
  // happens to sit inside.
  const repo = tmpProject(true);
  const sub = join(repo, "some", "sub");
  const facts = gatewayFacts({}, sub);
  assert.equal(facts.toplevel_path, sub);
  assert.equal("remote_url" in facts, false, "never send a git remote");
});

test("pinKeyFacts: keys on the SAME toplevel_path the handshake facts carry", () => {
  // Write and lookup must agree on the identity: the pin key comes straight
  // off the session's own facts object.
  assert.deepEqual(pinKeyFacts({ cwd_basename: "d", toplevel_path: "/gw/dir", declared_namespace: "x" }), {
    toplevel_path: "/gw/dir",
  });
  assert.deepEqual(pinKeyFacts({ cwd_basename: "d" }), {});
});

test("effectiveConfig: MEMINI_NAMESPACE wins outright over a successful handshake", () => {
  const cfg = resolveConfig({}, { MEMINI_NAMESPACE: "pinned" });
  assert.equal(cfg.namespace_source, "env");
  const hs = fakeHandshake({ namespace: "acme/widget", namespace_source: "pin" });
  const live = effectiveConfig(cfg, hs, {});
  assert.equal(live.namespace, "pinned");
  assert.equal(live.namespace_source, "env");
  assert.equal(live.degraded, false, "the handshake DID succeed, even though env wins the namespace");
});

test("effectiveConfig: with no env pin, a successful handshake wins over config/default", () => {
  const cfg = resolveConfig({ namespace: "cfg" }, {});
  const hs = fakeHandshake({ namespace: "acme/widget", namespace_source: "declared" });
  const live = effectiveConfig(cfg, hs, {});
  assert.equal(live.namespace, "acme/widget");
  assert.equal(live.namespace_source, "server:declared");
  assert.equal(live.degraded, false);
});

test("effectiveConfig: fail-soft — no handshake falls back to the config/default value", () => {
  const cfg = resolveConfig({ namespace: "cfg" }, {});
  const live = effectiveConfig(cfg, undefined, {});
  assert.equal(live.namespace, "cfg");
  assert.equal(live.namespace_source, "config");
  assert.equal(live.degraded, true);

  const noConfig = resolveConfig({}, {});
  const liveDefault = effectiveConfig(noConfig, undefined, {});
  assert.equal(liveDefault.namespace, "openclaw");
  assert.equal(liveDefault.namespace_source, "default");
});

test("effectiveConfig: behavior knobs — config explicit wins, else env-override beats server beats default", () => {
  const cfg = resolveConfig({}, {});
  const hs = fakeHandshake({ settings: { recall_limit: 8, inject_recall_max_tok: 500, min_capture_chars: 40 } });
  const server = effectiveConfig(cfg, hs, {});
  assert.equal(server.recall_limit, 8);
  assert.equal(server.recall_max_tokens, 500);
  assert.equal(server.min_capture_chars, 40);

  // A config-explicit value is never overridden by the server.
  const cfgExplicit = resolveConfig({ recall_limit: 2 }, {});
  const liveExplicit = effectiveConfig(cfgExplicit, hs, {});
  assert.equal(liveExplicit.recall_limit, 2);

  // A local env override still wins over the server.
  const liveEnvOverride = effectiveConfig(cfg, hs, { MEMINI_RECALL_LIMIT: "1" });
  assert.equal(liveEnvOverride.recall_limit, 1);
});

test("resolveConfig: inject_cooldown_prompts defaults to 3; explicit 0 survives; env overrides", () => {
  assert.equal(resolveConfig({}, {}).inject_cooldown_prompts, 3);
  // 0 is meaningful (disables the prompt dimension), so explicit-0 must NOT
  // fall through to env/default — same rule as inject_cooldown_ms.
  assert.equal(resolveConfig({ inject_cooldown_prompts: 0 }, {}).inject_cooldown_prompts, 0);
  assert.equal(resolveConfig({}, { MEMINI_INJECT_COOLDOWN_PROMPTS: "7" }).inject_cooldown_prompts, 7);
  assert.equal(resolveConfig({ inject_cooldown_prompts: Number.NaN }, {}).inject_cooldown_prompts, 3);
});

test("effectiveConfig: inject_cooldown_prompts — config explicit wins, else env beats server beats default", () => {
  const cfg = resolveConfig({}, {});
  const hs = fakeHandshake({ settings: { inject_cooldown_prompts: 9 } });
  assert.equal(effectiveConfig(cfg, hs, {}).inject_cooldown_prompts, 9);

  const cfgExplicit = resolveConfig({ inject_cooldown_prompts: 1 }, {});
  assert.equal(effectiveConfig(cfgExplicit, hs, {}).inject_cooldown_prompts, 1);

  assert.equal(
    effectiveConfig(cfg, hs, { MEMINI_INJECT_COOLDOWN_PROMPTS: "2" }).inject_cooldown_prompts,
    2,
  );
  assert.equal(effectiveConfig(cfg, undefined, {}).inject_cooldown_prompts, 3);
});

test("prefix / per-agent template still apply on top of a resolved namespace", () => {
  const env = { MEMINI_NAMESPACE: "team" };
  const cfg = resolveConfig({ namespace_prefix: "work", namespace_template: "{namespace}-{agent}" }, env);
  assert.equal(cfg.namespace, "team");
  assert.equal(effectiveNamespace(cfg, { agentId: "miso" }), "work/team-miso");
});

// --- memoizeAsync: TTL + invalidate --------------------------------------------

test("memoizeAsync: calls fn once within the TTL window, refreshes after expiry", async () => {
  let calls = 0;
  let t = 1000;
  const memo = memoizeAsync(async () => { calls++; return calls; }, 1000, () => t);
  assert.equal(await memo.get(), 1);
  t += 500;
  assert.equal(await memo.get(), 1);
  t += 1000;
  assert.equal(await memo.get(), 2);
});

test("memoizeAsync: invalidate() forces the very next get() to refresh", async () => {
  let calls = 0;
  const memo = memoizeAsync(async () => { calls++; return calls; }, 60_000);
  assert.equal(await memo.get(), 1);
  assert.equal(await memo.get(), 1);
  memo.invalidate();
  assert.equal(await memo.get(), 2);
});

// --- fail-soft: a guard throw honors fallback_on_error ------------------------

test("sessionLive: MEMINI_REQUIRE_HTTPS guard throw degrades when fallback is on (default)", async () => {
  const cwd = tmpProject();
  const env = {
    MEMINI_BASE_URL: "http://example.com",
    MEMINI_API_KEY: "sk-test-token",
    MEMINI_REQUIRE_HTTPS: "1",
  };
  const ctx = createSessionContext({}, env, cwd);
  const live = await sessionLive(ctx, env);
  assert.equal(live.degraded, true);
});

test("sessionLive: fallback_on_error:false lets the guard throw propagate", async () => {
  const cwd = tmpProject();
  const env = {
    MEMINI_BASE_URL: "http://example.com",
    MEMINI_API_KEY: "sk-test-token",
    MEMINI_REQUIRE_HTTPS: "1",
  };
  const ctx = createSessionContext({ fallback_on_error: false }, env, cwd);
  await assert.rejects(() => sessionLive(ctx, env), /plaintext HTTP/);
});

test("sessionLive: a network failure always degrades regardless of fallback_on_error", async () => {
  const cwd = tmpProject();
  const realFetch = globalThis.fetch;
  globalThis.fetch = (async () => { throw new Error("ECONNREFUSED"); }) as any;
  try {
    const env = { MEMINI_BASE_URL: "http://localhost:19999" };
    const ctx = createSessionContext({ fallback_on_error: false }, env, cwd);
    const live = await sessionLive(ctx, env);
    assert.equal(live.degraded, true);
  } finally {
    globalThis.fetch = realFetch;
  }
});

// --- registerMeminiCommands: memini-status / memini-namespace -----------------

function fakeApi() {
  const commands: Record<string, (ctx: any) => Promise<{ text: string }>> = {};
  const api = {
    logger: { warn() {} },
    registerCommand(def: any) {
      commands[def.name] = def.handler;
    },
  };
  return { api, commands };
}

test("registerMeminiCommands: registers memini-status and memini-namespace", () => {
  const { api, commands } = fakeApi();
  registerMeminiCommands(api, fixedSessionContext({}, undefined));
  assert.deepEqual(Object.keys(commands).sort(), ["memini-namespace", "memini-status"]);
});

test("memini-namespace (no args): shows the live namespace + pin details", async () => {
  const { api, commands } = fakeApi();
  const hs = fakeHandshake({ namespace: "acme/widget", namespace_source: "pin", pin: { key: "remote:x", created_by: "kit" } });
  registerMeminiCommands(api, fixedSessionContext({}, hs));
  const { text } = await commands["memini-namespace"]({});
  assert.match(text, /namespace: acme\/widget\s+\(source: server:pin\)/);
  assert.match(text, /pin:\s+key remote:x, set by kit/);
});

test("memini-namespace <ns>: PUTs a pin keyed by the daemon-cwd toplevel_path and invalidates the memo", async () => {
  // A plain non-git directory on purpose: the pin identity is the daemon's
  // cwd path, so no git repo is needed to pin a gateway install.
  const cwd = tmpProject(false);
  const realFetch = globalThis.fetch;
  const calls: any[] = [];
  globalThis.fetch = (async (url: any, init: any) => {
    const u = String(url);
    calls.push({ url: u, method: init?.method, body: init?.body ? JSON.parse(init.body) : undefined });
    if (u.endsWith("/v1/pins")) {
      return { ok: true, status: 200, async json() { return { namespace: "acme/api", key: `path:${JSON.parse(init.body).toplevel_path}` }; } };
    }
    return { ok: false, status: 404, async json() { return {}; } };
  }) as any;
  try {
    let invalidated = 0;
    const ctx = createSessionContext({}, process.env, cwd);
    const originalInvalidate = ctx.memo.invalidate.bind(ctx.memo);
    ctx.memo.invalidate = () => { invalidated++; originalInvalidate(); };

    const { api, commands } = fakeApi();
    registerMeminiCommands(api, ctx);
    const { text } = await commands["memini-namespace"]({ args: "acme/api" });
    assert.match(text, /namespace pinned: acme\/api/);
    const put = calls.find((c) => c.method === "PUT");
    assert.ok(put, "expected a PUT /v1/pins call");
    assert.equal(put.body.namespace, "acme/api");
    // The pin key IS the handshake identity: the same toplevel_path
    // gatewayFacts sends on every handshake.
    assert.equal(put.body.toplevel_path, ctx.facts.toplevel_path);
    assert.equal("remote_url" in put.body, false, "pins never key on a git remote here");
    assert.equal(invalidated, 1, "pin write must invalidate the in-memory memo");
  } finally {
    globalThis.fetch = realFetch;
  }
});

test("a pin written via memini-namespace is resolved by this gateway's own next handshake", async () => {
  // The end-to-end loop the pin exists for: PUT the pin, memo invalidated,
  // and the very next handshake (same facts, matched by path:<daemon-cwd>)
  // resolves it as server:pin, beating the declared/config namespace.
  const cwd = tmpProject(false);
  const realFetch = globalThis.fetch;
  let pinned = false;
  const handshakeBodies: any[] = [];
  globalThis.fetch = (async (url: any, init: any) => {
    const u = String(url);
    if (u.endsWith("/v1/pins") && init?.method === "PUT") {
      pinned = true;
      return { ok: true, status: 200, async json() { return { namespace: "acme/api", key: "path:x" }; } };
    }
    if (u.endsWith("/v1/handshake")) {
      const body = JSON.parse(init.body);
      handshakeBodies.push(body);
      // The server's view: a pin (once written) matches the facts' toplevel_path
      // and beats the declared_namespace.
      const hs = pinned
        ? fakeHandshake({ namespace: "acme/api", namespace_source: "pin", pin: { key: `path:${body.project.toplevel_path}` } })
        : fakeHandshake({ namespace: body.project.declared_namespace, namespace_source: "declared" });
      return { ok: true, status: 200, async json() { return hs; } };
    }
    return { ok: false, status: 404, async json() { return {}; } };
  }) as any;
  try {
    const ctx = createSessionContext({ namespace: "team" }, {}, cwd);
    // Before the pin: the declared/config namespace stands.
    const before = await sessionLive(ctx, {});
    assert.equal(before.namespace, "team");
    assert.equal(before.namespace_source, "server:declared");

    const { api, commands } = fakeApi();
    registerMeminiCommands(api, ctx);
    await commands["memini-namespace"]({ args: "acme/api" });

    // After the pin: no TTL wait needed (the write invalidated the memo), and
    // the fresh handshake resolves the pin.
    const after = await sessionLive(ctx, {});
    assert.equal(after.namespace, "acme/api");
    assert.equal(after.namespace_source, "server:pin");
    assert.equal(after.degraded, false);
    // Every handshake carried the pin identity the write keyed on.
    assert.ok(handshakeBodies.every((b) => b.project.toplevel_path === ctx.facts.toplevel_path));
  } finally {
    globalThis.fetch = realFetch;
  }
});

test("memini-namespace <ns>: refuses a header-injecting namespace instead of normalizing it", async () => {
  const cwd = tmpProject();
  const realFetch = globalThis.fetch;
  let putCalled = false;
  globalThis.fetch = (async (url: any, init: any) => {
    if (String(url).endsWith("/v1/pins") && init?.method === "PUT") putCalled = true;
    return { ok: false, status: 404, async json() { return {}; } };
  }) as any;
  try {
    const ctx = createSessionContext({}, process.env, cwd);
    const { api, commands } = fakeApi();
    registerMeminiCommands(api, ctx);
    const { text } = await commands["memini-namespace"]({ args: "evil\r\nX-Evil: 1" });
    assert.match(text, /invalid namespace/);
    assert.equal(putCalled, false);
  } finally {
    globalThis.fetch = realFetch;
  }
});

test("memini-namespace --clear: 404 reports nothing to clear; success invalidates the memo", async () => {
  const cwd = tmpProject();
  const realFetch = globalThis.fetch;
  globalThis.fetch = (async () => ({ ok: false, status: 404, async json() { return {}; } })) as any;
  try {
    const ctx = createSessionContext({}, process.env, cwd);
    const { api, commands } = fakeApi();
    registerMeminiCommands(api, ctx);
    const { text } = await commands["memini-namespace"]({ args: "--clear" });
    assert.match(text, /nothing to clear/);
  } finally {
    globalThis.fetch = realFetch;
  }
});

test("memini-namespace: an unreachable server on a pin write points at the config namespace value", async () => {
  const cwd = tmpProject();
  const realFetch = globalThis.fetch;
  globalThis.fetch = (async () => { throw new Error("ECONNREFUSED"); }) as any;
  try {
    const ctx = createSessionContext({}, process.env, cwd);
    const { api, commands } = fakeApi();
    registerMeminiCommands(api, ctx);
    const { text } = await commands["memini-namespace"]({ args: "acme/api" });
    assert.match(text, /Could not reach the memini server/);
    assert.match(text, /config `namespace`/);
  } finally {
    globalThis.fetch = realFetch;
  }
});

test("memini-status reports an unreachable server rather than throwing into the host", async () => {
  const realFetch = globalThis.fetch;
  globalThis.fetch = (async () => { throw new Error("ECONNREFUSED"); }) as any;
  try {
    const { api, commands } = fakeApi();
    registerMeminiCommands(api, fixedSessionContext({}, undefined));
    const { text } = await commands["memini-status"]({});
    assert.match(text, /reachable\s+NO/);
  } finally {
    globalThis.fetch = realFetch;
  }
});

test("memini-status reports the read set, redacts the bearer, and reads a 404 /healthz as not-exposed", async () => {
  const realFetch = globalThis.fetch;
  const prevKey = process.env.MEMINI_API_KEY;
  const requests: { url: string; headers: any }[] = [];
  globalThis.fetch = (async (url: any, init: any) => {
    requests.push({ url: String(url), headers: init?.headers });
    if (String(url).includes("/v1/namespaces/readset")) {
      return {
        ok: true,
        status: 200,
        async json() {
          return { entries: [{ namespace: "openclaw-miso", origin: "self", tiers: [] }] };
        },
      };
    }
    // A remote memini behind an ingress routes only /v1 and /mcp: /healthz 404s
    // while the server is perfectly healthy. That is "not exposed", not "down".
    return { ok: false, status: 404, async json() { return {}; } };
  }) as any;
  try {
    process.env.MEMINI_API_KEY = "sk-abcdefghijklmnop4f2a";
    const { api, commands } = fakeApi();
    registerMeminiCommands(api, fixedSessionContext({}, fakeHandshake()));
    const { text } = await commands["memini-status"]({ agentId: "miso" });

    assert.match(text, /reachable\s+yes/);
    assert.match(text, /\/healthz not routed/);
    assert.match(text, /READ SET/);
    // A settings dump is the likeliest place a token gets pasted into an issue.
    assert.doesNotMatch(text, /sk-abcdefghijklmnop4f2a/);
    assert.match(text, /sk-…4f2a/);
    const readSet = requests.find((r) => r.url.includes("readset"))!;
    assert.equal(readSet.headers.Authorization, "Bearer sk-abcdefghijklmnop4f2a");
  } finally {
    globalThis.fetch = realFetch;
    if (prevKey === undefined) delete process.env.MEMINI_API_KEY;
    else process.env.MEMINI_API_KEY = prevKey;
  }
});

test("memini-status queries the per-sender namespace recall uses", async () => {
  const realFetch = globalThis.fetch;
  const sent: string[] = [];
  globalThis.fetch = (async (_url: any, init: any) => {
    sent.push(init?.headers?.["X-Memini-Namespace"]);
    return { ok: false, status: 404, async json() { return {}; } };
  }) as any;
  try {
    const { api, commands } = fakeApi();
    const config = { namespace: "acme", namespace_per_user_or_sender: true };
    registerMeminiCommands(api, fixedSessionContext(config, undefined));
    const { text } = await commands["memini-status"]({ agentId: "main", channel: "discord", senderId: "42" });
    assert.deepEqual([...new Set(sent)], ["acme/main/discord-42"]);
    assert.match(text, /this surface sends\s+acme\/main\/discord-42/);
  } finally {
    globalThis.fetch = realFetch;
  }
});

test("fitByTokens: maxTokens<=0 keeps everything; a tight cap drops the tail", () => {
  const items = ["- alpha beta", "- gamma delta", "- epsilon zeta"];
  // Unbounded: nothing dropped.
  assert.deepEqual(fitByTokens(items, 0), { items, dropped: 0 });
  // Each two-word bullet ≈ approxTokens; a cap that fits only the first.
  const oneCap = approxTokens(items[0]);
  const fit = fitByTokens(items, oneCap);
  assert.deepEqual(fit.items, [items[0]]);
  assert.equal(fit.dropped, 2);
  // Empty input is safe.
  assert.deepEqual(fitByTokens([], 50), { items: [], dropped: 0 });
});

// --- per-session recall toggle helpers ---------------------------------------

// An in-memory RecallToggleStore fake: the {available,lookup,set,remove} surface
// the plugin wraps. `fail` toggles throw-on-every-op to exercise the degrade.
function fakeStore(opts: { fail?: boolean } = {}): RecallToggleStore & { rows: Map<string, RecallToggleRecord> } {
  const rows = new Map<string, RecallToggleRecord>();
  const maybeThrow = () => {
    if (opts.fail) throw new Error("store down");
  };
  return {
    rows,
    available: true,
    async lookup(key: string) {
      maybeThrow();
      return rows.get(key);
    },
    async set(key: string, record: RecallToggleRecord) {
      maybeThrow();
      rows.set(key, record);
    },
    async remove(key: string) {
      maybeThrow();
      rows.delete(key);
    },
  };
}

test("recallToggleKey prefers sessionKey, falls back to sessionId, trims, and returns empty when neither", () => {
  assert.equal(recallToggleKey({ sessionKey: "agent:a:s1", sessionId: "raw-uuid" }), "agent:a:s1");
  // Key wins even when both are present (canonical, incarnation-stable identity).
  assert.equal(recallToggleKey({ sessionKey: " k1 ", sessionId: "s1" }), "k1");
  // sessionId is the fallback when there is no key.
  assert.equal(recallToggleKey({ sessionId: " s1 " }), "s1");
  // A blank key is skipped, not returned.
  assert.equal(recallToggleKey({ sessionKey: "   ", sessionId: "s1" }), "s1");
  // Neither => "" (no persistence, config default rules).
  assert.equal(recallToggleKey({}), "");
  assert.equal(recallToggleKey(undefined), "");
  // Non-string identity never coerces into a key.
  assert.equal(recallToggleKey({ sessionKey: 42, sessionId: {} }), "");
});

test("recallToggleKey does NOT prefer sessionId (the sessionIdentity asymmetry is deliberate)", () => {
  // sessionIdentity() prefers sessionId for capture dedupe; the toggle key
  // prefers sessionKey so command/UI/hook writes and reads align on the
  // host's canonical identifier. Guard the distinction so a future refactor
  // cannot silently swap the two.
  assert.equal(sessionIdentity({ sessionKey: "agent:a:s1", sessionId: "raw-uuid" }), "raw-uuid");
  assert.equal(recallToggleKey({ sessionKey: "agent:a:s1", sessionId: "raw-uuid" }), "agent:a:s1");
});

test("parseRecallToggleArgs accepts on/off/default and the clear aliases, case/space tolerant", () => {
  assert.deepEqual(parseRecallToggleArgs("on"), { change: "on" });
  assert.deepEqual(parseRecallToggleArgs("off"), { change: "off" });
  assert.deepEqual(parseRecallToggleArgs("default"), { change: "default" });
  for (const alias of ["--default", "clear", "--clear"]) {
    assert.deepEqual(parseRecallToggleArgs(alias), { change: "default" });
  }
  // Case and surrounding space are tolerated.
  assert.deepEqual(parseRecallToggleArgs("  ON "), { change: "on" });
  assert.deepEqual(parseRecallToggleArgs("Off"), { change: "off" });
  assert.deepEqual(parseRecallToggleArgs(" Default "), { change: "default" });
});

test("parseRecallToggleArgs reports unknown/empty/non-string input as an error, never a throw", () => {
  for (const bad of ["maybe", "", "   ", "onoff", "defaultx", null, undefined, 42, {}]) {
    const res = parseRecallToggleArgs(bad);
    assert.ok("error" in res, `expected an error for ${JSON.stringify(bad)}`);
    assert.match((res as { error: string }).error, /unknown recall toggle argument/);
  }
  // The echo is JSON.stringify'd (the memini-namespace convention): quotes and
  // backslashes in caller input are escaped, never spliced raw.
  const quoted = parseRecallToggleArgs('say "on"');
  assert.ok("error" in quoted);
  assert.match((quoted as { error: string }).error, /unknown recall toggle argument "say \\"on\\""\. Use on, off, or default\./);
});

test("resolveRecallGate: an explicit override wins both directions; undefined defers to agent policy", () => {
  // No override => the per-agent config policy decides.
  assert.equal(resolveRecallGate(undefined, true), true);
  assert.equal(resolveRecallGate(undefined, false), false);
  // Explicit off is absolute (even over an enabled agent policy).
  assert.equal(resolveRecallGate(false, true), false);
  // Explicit on overrides a recall:false agent (the objective's precedence).
  assert.equal(resolveRecallGate(true, false), true);
});

test("configDefaultRecall: enabled:false and agents.<id>.recall:false each force off; unset is on", () => {
  // Global kill switch.
  assert.equal(configDefaultRecall({ enabled: false }, "alice"), false);
  // Per-agent recall opt-out.
  assert.equal(configDefaultRecall({ agents: { alice: { recall: false } } }, "alice"), false);
  // Unlisted agent, no agent id, and empty config all default on.
  assert.equal(configDefaultRecall({ agents: { alice: { recall: false } } }, "bob"), true);
  assert.equal(configDefaultRecall({ agents: { alice: { recall: false } } }, undefined), true);
  assert.equal(configDefaultRecall({}, undefined), true);
  assert.equal(configDefaultRecall(undefined, undefined), true);
  // A capture-only row does not touch recall.
  assert.equal(configDefaultRecall({ agents: { alice: { capture: false } } }, "alice"), true);
  // Works on a raw pluginConfig OR a resolveConfig() result (both shapes).
  const resolved = resolveConfig({ agents: { alice: { recall: false } } });
  assert.equal(configDefaultRecall(resolved, "alice"), false);
});

test("recallHardOff: the kill switch, and skip_without_agent only when no agent id", () => {
  assert.equal(recallHardOff({ enabled: false }, "alice"), true);
  assert.equal(recallHardOff({ skip_without_agent: true }, undefined), true);
  assert.equal(recallHardOff({ skip_without_agent: true }, "  "), true);
  assert.equal(recallHardOff({ skip_without_agent: true }, "alice"), false);
  assert.equal(recallHardOff({}, undefined), false);
  assert.equal(configDefaultRecall({ skip_without_agent: true }, undefined), false);
  assert.equal(configDefaultRecall(resolveConfig({ skip_without_agent: true }), undefined), false);
});

test("applyRecallToggleChange: on/off register, default deletes, and it never throws", async () => {
  const store = fakeStore();
  const on = await applyRecallToggleChange(store, "k1", "on");
  assert.equal(on.ok, true);
  assert.equal(store.rows.get("k1")?.enabled, true);
  assert.ok(Number.isFinite((on as { record?: RecallToggleRecord }).record?.updatedAt));
  const off = await applyRecallToggleChange(store, "k1", "off");
  assert.equal(off.ok, true);
  assert.equal(store.rows.get("k1")?.enabled, false);
  const cleared = await applyRecallToggleChange(store, "k1", "default");
  assert.equal(cleared.ok, true);
  assert.equal(store.rows.has("k1"), false);
  // An empty key is rejected without throwing.
  const noKey = await applyRecallToggleChange(store, "", "on");
  assert.equal(noKey.ok, false);
});

test("applyRecallToggleChange: a throwing store degrades to {ok:false,error}", async () => {
  const store = fakeStore({ fail: true });
  const on = await applyRecallToggleChange(store, "k1", "on");
  assert.equal(on.ok, false);
  assert.match((on as { error: string }).error, /could not persist the recall toggle/);
  const cleared = await applyRecallToggleChange(store, "k1", "default");
  assert.equal(cleared.ok, false);
});

test("openRecallToggleStore: wraps the host keyed store; degrades to a no-op without it", async () => {
  // The host's openKeyedStoreV2 surface (lookup/register/delete).
  const rows = new Map<string, RecallToggleRecord>();
  let openArgs: any;
  const api = {
    runtime: {
      state: {
        openKeyedStoreV2(options: any) {
          openArgs = options;
          return {
            async lookup(key: string) { return rows.get(key); },
            async register(key: string, value: any) { rows.set(key, value); },
            async delete(key: string) { return rows.delete(key); },
          };
        },
      },
    },
    logger: { warn() {} },
  };
  const store = openRecallToggleStore(api);
  assert.equal(store.available, true);
  // Bounded so abandoned sessions cannot grow the store forever.
  assert.equal(openArgs.namespace, "recall-toggle");
  assert.equal(openArgs.retention, undefined);
  assert.equal(openArgs.maxEntries, 10_000);
  assert.equal(openArgs.overflowPolicy, "evict-oldest");
  await store.set("k", { enabled: false, updatedAt: 1 });
  assert.equal((await store.lookup("k"))?.enabled, false);
  await store.remove("k");
  assert.equal(await store.lookup("k"), undefined);

  // No runtime.state => the no-op fallback loads, warns once, available:false.
  const warnings: string[] = [];
  const fallback = openRecallToggleStore({ logger: { warn(m: string) { warnings.push(m); } } });
  assert.equal(fallback.available, false);
  assert.equal(await fallback.lookup("k"), undefined);
  await fallback.set("k", { enabled: true, updatedAt: 1 }); // no throw
  assert.equal(warnings.length, 1);

  // A store missing a method degrades the same way.
  const partial = openRecallToggleStore({
    runtime: { state: { openKeyedStoreV2: () => ({ async lookup() { return undefined; } }) } },
    logger: { warn() {} },
  });
  assert.equal(partial.available, false);
});

test("renderRecallToggleStatus: shows the three legs, the override timestamp, and usage", () => {
  const base = renderRecallToggleStatus({ sessionKey: "k1", override: undefined, configDefault: true });
  assert.match(base, /memini recall — session "k1"/);
  assert.match(base, /effective:  on/);
  assert.match(base, /override:   \(none — config default applies\)/);
  assert.match(base, /config:     on/);
  assert.match(base, /Usage: \/memini-recall on\|off\|default/);
  assert.match(base, /Capture and the memory_\* tools are not affected by this toggle\./);
  // An override flips effective and reports the ISO timestamp.
  const withOverride = renderRecallToggleStatus({
    sessionKey: "k1",
    override: { enabled: false, updatedAt: Date.parse("2026-01-02T03:04:05.000Z") },
    configDefault: true,
  });
  assert.match(withOverride, /effective:  off/);
  assert.match(withOverride, /override:   off \(set 2026-01-02T03:04:05.000Z\)/);
  assert.match(withOverride, /config:     on/);
  // An unavailable store is called out.
  const unavailable = renderRecallToggleStatus({
    sessionKey: "k1",
    override: undefined,
    configDefault: true,
    storeAvailable: false,
  });
  assert.match(unavailable, /plugin state store is unavailable/);
  // Hard-off config beats an ON override, and the report says why.
  const hardOff = renderRecallToggleStatus({
    sessionKey: "k1",
    override: { enabled: true, updatedAt: 1 },
    configDefault: false,
    hardOff: true,
  });
  assert.match(hardOff, /effective:  off/);
  assert.match(hardOff, /override has no effect/);
});
// --- sender identity detection (per-sender namespaces; detection/resolution
// primitives — the wiring they feed is covered in the section below) --------

test("senderIdentityFromCtx: hook ctx channel fields yield a channel identity", () => {
  // The documented hook shape: channel + accountId + senderId.
  assert.deepEqual(
    senderIdentityFromCtx({ channel: "discord", accountId: "team-bot", senderId: "100000000000000001" }),
    { kind: "channel", id: "100000000000000001", channel: "discord", accountId: "team-bot" },
  );
  // channelContext.sender.id when senderId is absent.
  assert.deepEqual(
    senderIdentityFromCtx({ channel: "discord", channelContext: { sender: { id: "42" } } }),
    { kind: "channel", id: "42", channel: "discord", accountId: "default" },
  );
  // senderExternalId is the deprecated last resort (core no longer populates it).
  assert.deepEqual(
    senderIdentityFromCtx({ channel: "telegram", senderExternalId: "legacy-77" }),
    { kind: "channel", id: "legacy-77", channel: "telegram", accountId: "default" },
  );
  // messageProvider is the hook-shape fallback for the channel leg.
  assert.deepEqual(
    senderIdentityFromCtx({ messageProvider: "signal", senderId: "sig-1" }),
    { kind: "channel", id: "sig-1", channel: "signal", accountId: "default" },
  );
});

test("senderIdentityFromCtx: requesterProfile is the host-verified person and wins", () => {
  // Tool-factory ctx: the Control UI profile is the trusted identity.
  assert.deepEqual(
    senderIdentityFromCtx({ requesterProfile: { id: "alice" } }),
    { kind: "openclaw", id: "alice" },
  );
  // It wins even when untrusted channel fields are also present.
  assert.deepEqual(
    senderIdentityFromCtx({
      requesterProfile: { id: "alice" },
      channel: "discord",
      senderId: "100000000000000001",
    }),
    { kind: "openclaw", id: "alice" },
  );
  // A blank profile id is not an identity — the detector falls through to the
  // channel fields instead of fabricating an empty openclaw identity.
  assert.deepEqual(
    senderIdentityFromCtx({ requesterProfile: { id: "  " }, channel: "discord", senderId: "123" }),
    { kind: "channel", id: "123", channel: "discord", accountId: "default" },
  );
});

test("senderIdentityFromCtx: tool-factory ctx channel fields yield a channel identity", () => {
  // messageChannel/requesterSenderId with no agentAccountId -> the default account.
  assert.deepEqual(
    senderIdentityFromCtx({ messageChannel: "discord", requesterSenderId: "123" }),
    { kind: "channel", id: "123", channel: "discord", accountId: "default" },
  );
  // agentAccountId is the tool-shape name for the account leg.
  assert.deepEqual(
    senderIdentityFromCtx({ messageChannel: "discord", agentAccountId: "team-bot", requesterSenderId: "123" }),
    { kind: "channel", id: "123", channel: "discord", accountId: "team-bot" },
  );
});

test("senderIdentityFromCtx: missing legs yield null, never a half-built identity", () => {
  // A channel without a sender (or a sender without a channel) cannot be
  // matched against the registry's triples — null, not a partial identity.
  assert.equal(senderIdentityFromCtx({ channel: "discord", accountId: "team-bot" }), null);
  assert.equal(senderIdentityFromCtx({ senderId: "100000000000000001" }), null);
  // No signal at all.
  assert.equal(senderIdentityFromCtx({}), null);
  assert.equal(senderIdentityFromCtx(undefined), null);
});

test("normalizeChannelAccountId: blank/absent is the default account; values are trimmed", () => {
  assert.equal(normalizeChannelAccountId(undefined), "default");
  assert.equal(normalizeChannelAccountId(null), "default");
  assert.equal(normalizeChannelAccountId(""), "default");
  assert.equal(normalizeChannelAccountId("  "), "default");
  assert.equal(normalizeChannelAccountId(" team-bot "), "team-bot");
});

test("normalizeOpenClawIdentities: a valid map compiles triples and profile ids", () => {
  const reg = normalizeOpenClawIdentities({
    alice: {
      profile_id: "prof-alice",
      channel_accounts: [
        { channel: "discord", account_id: "team-bot", sender_id: "100000000000000001" },
        // account_id omitted -> the default account in the triple key.
        { channel: "discord", sender_id: "100000000000000001" },
      ],
    },
    bob: { channel_accounts: [{ channel: "telegram", sender_id: "777" }] },
  });
  assert.deepEqual(reg.identityNames, ["alice", "bob"]);
  assert.equal(reg.byTriple.get(JSON.stringify(["discord", "team-bot", "100000000000000001"])), "alice");
  assert.equal(reg.byTriple.get(JSON.stringify(["discord", "default", "100000000000000001"])), "alice");
  assert.equal(reg.byTriple.get(JSON.stringify(["telegram", "default", "777"])), "bob");
  assert.equal(reg.byProfileId.get("prof-alice"), "alice");
  assert.deepEqual(reg.collisions, []);
});

test("normalizeOpenClawIdentities: malformed rows and reserved names are dropped", () => {
  const reg = normalizeOpenClawIdentities({
    // Reserved wildcard: it would silently claim every unlisted sender.
    "*": { channel_accounts: [{ channel: "discord", sender_id: "1" }] },
    // Empty name: cannot be resolved back to a config row.
    "": { profile_id: "prof-x" },
    // Non-object row.
    carol: "alice",
    // Non-array channel_accounts is treated as empty (no links); the row stays.
    dave: { profile_id: "prof-dave", channel_accounts: "oops" },
    // Malformed account rows inside an otherwise valid row are dropped.
    erin: { channel_accounts: [{ channel: "discord" }, { sender_id: "9" }, "nope", { channel: "telegram", sender_id: "5" }] },
  });
  assert.deepEqual(reg.identityNames, ["dave", "erin"]);
  assert.equal(reg.byTriple.size, 1, "only the well-formed telegram link survives");
  assert.equal(reg.byTriple.get(JSON.stringify(["telegram", "default", "5"])), "erin");
  assert.equal(reg.byProfileId.get("prof-dave"), "dave");
  assert.equal(reg.byProfileId.has("prof-x"), false, "the empty-name row was dropped whole");
  assert.deepEqual(reg.collisions, []);
});

test("normalizeOpenClawIdentities: duplicate claims are first-wins and recorded as collisions", () => {
  const reg = normalizeOpenClawIdentities({
    alice: { channel_accounts: [{ channel: "discord", sender_id: "dup" }] },
    bob: { channel_accounts: [{ channel: "discord", sender_id: "dup" }] },
    // A profile_id claimed by two identities: first wins, collision recorded.
    carol: { profile_id: "shared-prof" },
    dave: { profile_id: "shared-prof" },
  });
  assert.equal(reg.byTriple.get(JSON.stringify(["discord", "default", "dup"])), "alice", "first identity wins");
  assert.equal(reg.byProfileId.get("shared-prof"), "carol", "first identity wins");
  assert.equal(reg.collisions.length, 2);
  assert.match(reg.collisions[0], /triple/);
  assert.match(reg.collisions[0], /alice/);
  assert.match(reg.collisions[0], /bob/);
  assert.match(reg.collisions[1], /shared-prof/);
  assert.match(reg.collisions[1], /carol/);
  assert.match(reg.collisions[1], /dave/);
});

test("resolveOpenClawIdentity: channel triple hits rewrite to the identity name with resolvedFrom", () => {
  const reg = normalizeOpenClawIdentities({
    alice: { channel_accounts: [{ channel: "discord", account_id: "team-bot", sender_id: "100000000000000001" }] },
  });
  const sender: SenderIdentity = { kind: "channel", id: "100000000000000001", channel: "discord", accountId: "team-bot" };
  const resolved = resolveOpenClawIdentity(reg, sender);
  assert.deepEqual(resolved, {
    kind: "openclaw",
    id: "alice",
    resolvedFrom: { channel: "discord", accountId: "team-bot", id: "100000000000000001" },
  });
  // The input is never mutated.
  assert.deepEqual(sender, { kind: "channel", id: "100000000000000001", channel: "discord", accountId: "team-bot" });
  // A miss returns the sender unchanged (the same object).
  const miss: SenderIdentity = { kind: "channel", id: "someone-else", channel: "discord", accountId: "team-bot" };
  assert.equal(resolveOpenClawIdentity(reg, miss), miss);
  // An omitted accountId matches the "default" account triple.
  const regDefault = normalizeOpenClawIdentities({
    bob: { channel_accounts: [{ channel: "telegram", sender_id: "777" }] },
  });
  const senderNoAccount: SenderIdentity = { kind: "channel", id: "777", channel: "telegram" };
  assert.deepEqual(resolveOpenClawIdentity(regDefault, senderNoAccount), {
    kind: "openclaw",
    id: "bob",
    resolvedFrom: { channel: "telegram", accountId: "default", id: "777" },
  });
});

test("resolveOpenClawIdentity: openclaw senders converge on their registry label only when registered", () => {
  const reg = normalizeOpenClawIdentities({ alice: { profile_id: "prof-alice" } });
  // Registered profile id -> the operator's label replaces the raw id.
  assert.deepEqual(
    resolveOpenClawIdentity(reg, { kind: "openclaw", id: "prof-alice" }),
    { kind: "openclaw", id: "alice" },
  );
  // Unregistered profile id -> unchanged (the same object).
  const stranger: SenderIdentity = { kind: "openclaw", id: "prof-unknown" };
  assert.equal(resolveOpenClawIdentity(reg, stranger), stranger);
  // An empty registry never rewrites anything.
  const empty = normalizeOpenClawIdentities(undefined);
  const alice: SenderIdentity = { kind: "openclaw", id: "alice" };
  assert.equal(resolveOpenClawIdentity(empty, alice), alice);
});

test("senderNamespaceSegment: the third leg sanitizes, and fails closed on empty/dot-only", () => {
  assert.equal(senderNamespaceSegment({ kind: "openclaw", id: "alice" }), "alice");
  assert.equal(
    senderNamespaceSegment({ kind: "channel", channel: "discord", id: "100000000000000001" }),
    "discord-100000000000000001",
  );
  // Unsafe characters collapse to dashes, exactly like the other namespace legs.
  assert.equal(senderNamespaceSegment({ kind: "openclaw", id: "a b/c!" }), "a-b-c");
  // sanitizeNsSegment allows dots, so ".." must be rejected explicitly —
  // fail-closed rather than shipping a path-traversal-shaped segment.
  assert.equal(senderNamespaceSegment({ kind: "openclaw", id: ".." }), "");
  assert.equal(senderNamespaceSegment({ kind: "openclaw", id: "." }), "");
  assert.equal(senderNamespaceSegment({ kind: "openclaw", id: "" }), "");
});

test("senderNamespaceSegment: channel ids that sanitize alike keep separate segments", () => {
  const seg = (id: string) => senderNamespaceSegment({ kind: "channel", channel: "irc", id });
  const ids = ["bob-x", "bob|x", "bob^x", "-bob-x", "李雷", "王芳"];
  assert.equal(new Set(ids.map(seg)).size, ids.length);
  assert.equal(seg("bob-x"), "irc-bob-x", "an id sanitizing leaves alone keeps its plain segment");
  // Nobody can claim another sender's hashed segment by picking it as an id.
  for (const id of ["bob|x", "李雷"]) {
    const hashed = seg(id);
    assert.notEqual(seg(hashed.slice("irc-".length)), hashed);
  }
});

test("a webchat turn without a sender is an operator surface, not external traffic", () => {
  // The context OpenClaw builds for Control UI and TUI turns.
  const ui = { agentId: "main", channel: "webchat", messageProvider: "webchat", channelContext: { chat: { id: "c1" } } };
  const cfg = resolveConfig({ namespace_per_user_or_sender: true, sender_access: { default: "deny" } });
  assert.deepEqual(resolvePerSenderScope(cfg, ui), { ok: false, reason: "no_sender" });
  assert.equal(resolveSenderAccess(cfg, ui), null);

  // A webchat client that names its sender, or any other channel, is external.
  assert.deepEqual(resolveSenderAccess(cfg, { ...ui, senderId: "x" }), { capture: false, recall: false });
  assert.deepEqual(resolveSenderAccess(cfg, { ...ui, messageProvider: "discord" }), { capture: false, recall: false });
  assert.deepEqual(resolvePerSenderScope(cfg, { ...ui, channel: "discord" }), { ok: false, reason: "no_channel_sender_id" });
});

test("senderNamespaceSegment + resolvePerSenderScope: CR/LF, slash, and unicode ids sanitize to dashes; raw values stay matchable", () => {
  // PLACEMENT sanitizes: a run of header-unsafe bytes (CR/LF, "/") collapses
  // to ONE dash, so the composed leg never carries a byte that could split
  // the X-Memini-Namespace header.
  assert.equal(senderNamespaceSegment({ kind: "channel", channel: "discord", id: "abc\r\ndef" }), "discord-abc-def-d944691f910b45ca");
  assert.equal(senderNamespaceSegment({ kind: "channel", channel: "discord", id: "a/b" }), "discord-a-b-c14cddc033f64b9d");
  // ASCII passes through verbatim ...
  assert.equal(senderNamespaceSegment({ kind: "openclaw", id: "nicode-user" }), "nicode-user");
  // ... while non-ASCII characters are NOT segment-safe: they collapse to
  // dashes, which means "ünicode-user" and "nicode-user" COALESCE into one
  // leg (the documented sanitization-collision gap — matching/ACLs stay raw,
  // only storage coalesces). Behavior pinned as-is; see README isolation gaps.
  assert.equal(senderNamespaceSegment({ kind: "openclaw", id: "ünicode-user" }), "nicode-user");

  // Ok-path vectors: the sanitized (dashed) leg lands in the composed ns.
  const cfgOn = resolveConfig({ namespace_per_user_or_sender: true });
  const crLf = resolvePerSenderScope(cfgOn, { channel: "discord", senderId: "abc\r\ndef", agentId: "main" });
  const slash = resolvePerSenderScope(cfgOn, { channel: "discord", senderId: "a/b", agentId: "main" });
  const unicode = resolvePerSenderScope(cfgOn, { requesterProfile: { id: "ünicode-user" }, agentId: "main" });
  assert.deepEqual(crLf, { ok: true, ns: "openclaw/main/discord-abc-def-d944691f910b45ca" });
  assert.deepEqual(slash, { ok: true, ns: "openclaw/main/discord-a-b-c14cddc033f64b9d" });
  assert.deepEqual(unicode, { ok: true, ns: "openclaw/main/nicode-user" });

  // Raw values stay MATCHABLE: registry triples key on the RAW sender id
  // (JSON-array key — delimiter-injection-proof), so a raw CR/LF id attested
  // in config still resolves; sanitization happens only at placement.
  const cfgRaw = resolveConfig({
    namespace_per_user_or_sender: true,
    openclaw_identities: {
      alice: { channel_accounts: [{ channel: "discord", sender_id: "abc\r\ndef" }] },
    },
  });
  const rawMatch = resolvePerSenderScope(cfgRaw, { channel: "discord", senderId: "abc\r\ndef", agentId: "main" });
  assert.deepEqual(rawMatch, { ok: true, ns: "openclaw/main/alice" });

  // Pin: NO composed namespace ever contains CR/LF. There is no UNSANITIZED
  // sender path — both the agent leg and the sender leg sanitize before
  // composition — so a raw CR/LF id cannot reach validateNamespace as a
  // header-splitting byte; the only leg that CAN carry a raw CR into the
  // composition is the base namespace itself (already pinned as
  // invalid_namespace in the fail-closed vector test above).
  for (const v of [crLf, slash, unicode, rawMatch]) {
    if (!v.ok) assert.fail("expected an ok scope: " + JSON.stringify(v));
    assert.equal(/[\r\n]/.test(v.ns), false, "no composed namespace ever contains CR/LF");
  }
});

test("resolveConfig: the per-sender keys normalize once, defaulting off/empty", () => {
  assert.equal(resolveConfig({}).namespace_per_user_or_sender, false);
  assert.equal(resolveConfig({ namespace_per_user_or_sender: true }).namespace_per_user_or_sender, true);
  // A truthy non-boolean is not the flag (strict === true, like skip_without_agent).
  assert.equal(resolveConfig({ namespace_per_user_or_sender: "yes" }).namespace_per_user_or_sender, false);

  const empty = resolveConfig({}).openclaw_identities;
  assert.deepEqual(empty, { byTriple: new Map(), byProfileId: new Map(), identityNames: [], collisions: [] });
  const raw = { alice: { channel_accounts: [{ channel: "discord", sender_id: "1" }] } };
  const cfg = resolveConfig({ openclaw_identities: raw });
  assert.equal(cfg.openclaw_identities.byTriple.get(JSON.stringify(["discord", "default", "1"])), "alice");
  // Normalized once here: the same function the registry tests exercise.
  assert.deepEqual(cfg.openclaw_identities, normalizeOpenClawIdentities(raw));
});

// --- per-sender namespace resolution (namespace_per_user_or_sender wiring) ----

test("baseNamespaceFor: the parent namespace is the prefix+namespace composition effectiveNamespace already used", () => {
  // Prefix set: trailing slashes collapse — the exact expression effectiveNamespace
  // ran inline before the extraction.
  assert.equal(baseNamespaceFor(resolveConfig({ namespace_per_agent: false, namespace: "acme", namespace_prefix: "team///" })), "team/acme");
  // Prefix unset: the namespace verbatim.
  assert.equal(baseNamespaceFor(resolveConfig({ namespace_per_agent: false, namespace: "acme" })), "acme");
  // Equivalence with effectiveNamespace's base across configs: with
  // namespace_per_agent off, effectiveNamespace returns exactly baseNamespaceFor.
  for (const pluginConfig of [
    { namespace_per_agent: false }, // default namespace ("openclaw")
    { namespace_per_agent: false, namespace: "team/eu" }, // config namespace
    { namespace_per_agent: false, namespace_prefix: "team" }, // prefix + default
    { namespace_per_agent: false, namespace: "team/eu", namespace_prefix: "org/" }, // prefix + config
  ]) {
    const cfg = resolveConfig(pluginConfig);
    assert.equal(baseNamespaceFor(cfg), effectiveNamespace(cfg, {}));
  }
  // The env-sourced namespace flows through resolveConfig into the base.
  const envCfg = resolveConfig({ namespace_per_agent: false }, { MEMINI_NAMESPACE: "env/ns" });
  assert.equal(baseNamespaceFor(envCfg), "env/ns");
});

test("resolvePerSenderScope: fail-closed vectors for every reachable reason code", () => {
  const cfgOn = resolveConfig({ namespace_per_user_or_sender: true });

  // no_sender: no sender signal AND no channel context at all (operator
  // surface). CALLERS may fall back to effectiveNamespace for this reason only.
  assert.deepEqual(resolvePerSenderScope(cfgOn, {}), { ok: false, reason: "no_sender" });

  // no_channel_sender_id: channel context present, host labeled no sender.
  // NEVER falls back — unattributable external traffic.
  assert.deepEqual(resolvePerSenderScope(cfgOn, { channel: "discord" }), { ok: false, reason: "no_channel_sender_id" });
  // ...and via the other channel-field shapes.
  assert.deepEqual(resolvePerSenderScope(cfgOn, { messageProvider: "signal" }), { ok: false, reason: "no_channel_sender_id" });
  assert.deepEqual(resolvePerSenderScope(cfgOn, { channelContext: { sender: {} } }), { ok: false, reason: "no_channel_sender_id" });

  // sender_without_channel: defense in depth — the detector requires both the
  // channel and sender legs, so no public-API ctx can produce a channel-kind
  // identity without a channel; the branch is unreachable from outside and is
  // not vector-tested here (resolveOpenClawIdentity passes such input through).

  // no_agent_id: sender resolved, no agent identity — the mandated
  // <parent>/<agent>/<sender> is unbuildable.
  assert.deepEqual(
    resolvePerSenderScope(cfgOn, { channel: "discord", senderId: "1" }),
    { ok: false, reason: "no_agent_id" },
  );

  // invalid_segment: the openclaw-kind sender id ".." sanitizes to a dot-only
  // segment, which senderNamespaceSegment rejects. (A CHANNEL sender with
  // senderId ".." does NOT reach this branch: the segment concatenates the
  // channel leg — "discord-.." — which stays non-empty.)
  assert.deepEqual(
    resolvePerSenderScope(cfgOn, { requesterProfile: { id: ".." }, agentId: "main" }),
    { ok: false, reason: "invalid_segment" },
  );

  // invalid_namespace: a base namespace with a CR survives resolveBaseNamespace's
  // trim (mid-string) and fails header validation.
  const crCfg = resolveConfig({ namespace_per_user_or_sender: true, namespace: "acme\rwidget" });
  assert.deepEqual(
    resolvePerSenderScope(crCfg, { requesterProfile: { id: "alice" }, agentId: "main" }),
    { ok: false, reason: "invalid_namespace" },
  );

  // namespace_too_long: long base + long sender id > 256 bytes.
  const longCfg = resolveConfig({ namespace_per_user_or_sender: true, namespace: "x".repeat(200) });
  assert.deepEqual(
    resolvePerSenderScope(longCfg, { requesterProfile: { id: "y".repeat(100) }, agentId: "main" }),
    { ok: false, reason: "namespace_too_long" },
  );

  // ok paths.
  // Control UI / profile sender: requesterProfile + agentId -> <parent>/<agent>/<sender>.
  assert.deepEqual(
    resolvePerSenderScope(
      resolveConfig({ namespace_per_user_or_sender: true, namespace_prefix: "team", namespace: "acme" }),
      { requesterProfile: { id: "alice" }, agentId: "main" },
    ),
    { ok: true, ns: "team/acme/main/alice" },
  );
  // Channel sender: the raw <channel>-<senderId> leg.
  assert.deepEqual(
    resolvePerSenderScope(cfgOn, { channel: "discord", senderId: "1000", agentId: "main" }),
    { ok: true, ns: "openclaw/main/discord-1000" },
  );
});

test("resolvePerSenderScope: dot-only agent ids fail closed like the sender leg (audit F4)", () => {
  // sanitizeNsSegment allows dots, so ".." survives it; composing it would
  // yield openclaw/.. — path-traversal-shaped, and ancestorsOf would then
  // include the shared base, defeating isolation if an agent id were ever
  // attacker-influenced. The agent leg rejects empty/dot-only segments exactly
  // like senderNamespaceSegment does, reusing the no_agent_id reason.
  const cfgOn = resolveConfig({ namespace_per_user_or_sender: true });
  for (const agentId of ["..", ".", "..."]) {
    assert.deepEqual(
      resolvePerSenderScope(cfgOn, { agentId, requesterProfile: { id: "alice" } }),
      { ok: false, reason: "no_agent_id" },
    );
  }
  // Same via the sessionKey fallback (parseAgentFromSessionKey can carry "..").
  assert.deepEqual(
    resolvePerSenderScope(cfgOn, { sessionKey: "agent:..:main", requesterProfile: { id: "alice" } }),
    { ok: false, reason: "no_agent_id" },
  );
  // Normal agent ids are unaffected — including ids that CONTAIN dots.
  assert.deepEqual(
    resolvePerSenderScope(cfgOn, { agentId: "main", requesterProfile: { id: "alice" } }),
    { ok: true, ns: "openclaw/main/alice" },
  );
  assert.deepEqual(
    resolvePerSenderScope(cfgOn, { agentId: "a.b", requesterProfile: { id: "alice" } }),
    { ok: true, ns: "openclaw/a.b/alice" },
  );
});

test("resolvePerSenderScope: a registry-matched channel sender lands on the identity name", () => {
  const cfg = resolveConfig({
    namespace_per_user_or_sender: true,
    namespace_prefix: "team",
    namespace: "acme",
    openclaw_identities: {
      alice: { channel_accounts: [{ channel: "discord", sender_id: "100000000000000001" }] },
    },
  });
  assert.deepEqual(
    resolvePerSenderScope(cfg, { channel: "discord", senderId: "100000000000000001", agentId: "main" }),
    { ok: true, ns: "team/acme/main/alice" },
  );
  // An UNregistered channel sender keeps the raw <channel>-<senderId> leg.
  assert.deepEqual(
    resolvePerSenderScope(cfg, { channel: "discord", senderId: "999", agentId: "main" }),
    { ok: true, ns: "team/acme/main/discord-999" },
  );
});

test("perSenderGate: off when the key is absent or false; delegates when true", () => {
  // Off path: { mode:"off" } without consulting ctx — even with a channel ctx.
  assert.deepEqual(perSenderGate(resolveConfig({}), {}), { mode: "off" });
  assert.deepEqual(
    perSenderGate(resolveConfig({ namespace_per_user_or_sender: false }), { channel: "discord", senderId: "1" }),
    { mode: "off" },
  );
  // On path: resolvePerSenderScope's result verbatim.
  const on = resolveConfig({ namespace_per_user_or_sender: true });
  assert.deepEqual(perSenderGate(on, {}), { ok: false, reason: "no_sender" });
  assert.deepEqual(perSenderGate(on, { requesterProfile: { id: "alice" }, agentId: "main" }), {
    ok: true,
    ns: "openclaw/main/alice",
  });
});

test("registerMeminiTools: feature on resolves the per-sender child ns from the factory ctx", async () => {
  // The handshake namespace stands in for the resolved base; the per-sender
  // path composes <base>/<agent>/<sender> — namespace_template is NOT applied.
  const { byName, client } = collectTools(
    fakeHandshake({ namespace: "openclaw" }),
    { namespace_per_user_or_sender: true },
    { agentId: "main", requesterProfile: { id: "alice" } },
  );
  await byName.memory_list.execute("id", {});
  assert.equal(client.calls.at(-1)?.ns, "openclaw/main/alice");
});

test("registerMeminiTools: feature on fail-closed returns the existing error shape with the reason and ZERO client calls", async () => {
  const closedCtx = { channel: "discord" }; // channel context, no sender id
  const list = collectTools(fakeHandshake({ namespace: "openclaw" }), { namespace_per_user_or_sender: true }, closedCtx);
  const listOut = await list.byName.memory_list.execute("id", {});
  assert.equal(list.client.calls.length, 0, "a fail-closed turn must make NO server call");
  const listRes = JSON.parse(listOut.content[0].text);
  assert.deepEqual(listRes.memories, []);
  assert.match(listRes.note, /no_channel_sender_id/);

  const remember = collectTools(fakeHandshake({ namespace: "openclaw" }), { namespace_per_user_or_sender: true }, closedCtx);
  const rememberOut = await remember.byName.memory_remember.execute("id", { content: "fact" });
  assert.equal(remember.client.calls.length, 0);
  const rememberRes = JSON.parse(rememberOut.content[0].text);
  assert.equal(rememberRes.success, false);
  assert.match(rememberRes.error, /no_channel_sender_id/);
});

test("registerMeminiTools: feature on strips non-project visibility and notes it; off forwards verbatim", async () => {
  // Feature OFF: visibility forwarded verbatim (the existing test above pins
  // this; re-asserted so the strip branch cannot regress it silently).
  const off = collectTools();
  await off.byName.memory_remember.execute("id", { content: "fact", visibility: "acme" });
  assert.equal((off.client.calls.at(-1)?.body as any).visibility, "acme");
  const offOut = JSON.parse(
    (await off.byName.memory_remember.execute("id", { content: "f", visibility: "acme" })).content[0].text,
  );
  assert.equal(offOut.visibility_note, undefined);

  // Feature ON: non-"project" visibility is NOT forwarded; the result carries
  // visibility_note.
  const on = collectTools(
    fakeHandshake({ namespace: "openclaw" }),
    { namespace_per_user_or_sender: true },
    { agentId: "main", requesterProfile: { id: "alice" } },
  );
  const out = await on.byName.memory_remember.execute("id", { content: "fact", visibility: "acme" });
  assert.equal("visibility" in ((on.client.calls.at(-1)?.body ?? {}) as any), false);
  const res = JSON.parse(out.content[0].text);
  assert.equal(res.success, true);
  assert.match(res.visibility_note, /per-sender isolation/);

  // "project" is the default and stays forwardable even when on.
  await on.byName.memory_remember.execute("id", { content: "fact", visibility: "project" });
  assert.equal((on.client.calls.at(-1)?.body as any).visibility, "project");
});

// --- sender access matrix (sender_access) --------------------------------------
//
// Pure-function coverage of the matrix: normalize (drop-don't-coerce), the
// decision function (precedence + raw matching + the documented bypass), and
// the resolveConfig/resolveSenderAccess seams the handlers and tools use.
// Hook/tool wiring through plugin.register lives in regression.test.mjs.

test("hasChannelContext: any channel leg or a channelContext object counts; blanks do not", () => {
  assert.equal(hasChannelContext({}), false);
  assert.equal(hasChannelContext({ sessionId: "s1", agentId: "main" }), false);
  assert.equal(hasChannelContext({ channel: "discord" }), true);
  assert.equal(hasChannelContext({ messageProvider: "discord" }), true);
  assert.equal(hasChannelContext({ messageChannel: "discord" }), true);
  assert.equal(hasChannelContext({ channelContext: {} }), true);
  // Whitespace-only legs are not context — the matrix must not read them as
  // external traffic.
  assert.equal(hasChannelContext({ channel: "   " }), false);
});

test("normalizeSenderAccess: absent input is the documented disabled table", () => {
  for (const raw of [undefined, null]) {
    const t = normalizeSenderAccess(raw);
    assert.equal(t.enabled, false);
    assert.equal(t.defaultPolicy, "allow");
    // The agents table is NULL-PROTOTYPE (audit F1): spread compares the own
    // properties (strict deepEqual also compares prototypes).
    assert.deepEqual({ ...t.agents }, {});
    assert.deepEqual(t.warnings, []);
  }
  // A non-object is dropped with a warning, never coerced.
  const t = normalizeSenderAccess("deny");
  assert.equal(t.enabled, false);
  assert.equal(t.defaultPolicy, "allow");
  assert.equal(t.warnings.length, 1);
});

test("normalizeSenderAccess: {default: deny} alone enables deny-by-default", () => {
  const t = normalizeSenderAccess({ default: "deny" });
  assert.equal(t.enabled, true, "a non-allow default enables the matrix with no rows");
  assert.equal(t.defaultPolicy, "deny");
  assert.deepEqual({ ...t.agents }, {}); // null-prototype table (audit F1)
  // An invalid default is dropped back to "allow" with a warning — never
  // coerced into a policy the operator did not write.
  const bad = normalizeSenderAccess({ default: "DENY" });
  assert.equal(bad.defaultPolicy, "allow");
  assert.equal(bad.enabled, false);
  assert.equal(bad.warnings.length, 1);
  assert.match(bad.warnings[0], /DENY/);
});

test("normalizeSenderAccess: {default: allow} with no rows is the documented no-op", () => {
  // Explicit allow + no rows: nothing for the matrix to enforce -> disabled,
  // so every consumer short-circuits to the byte-identical off path.
  const t = normalizeSenderAccess({ default: "allow" });
  assert.equal(t.enabled, false);
  assert.equal(t.defaultPolicy, "allow");
  // The empty object is the same no-op.
  assert.equal(normalizeSenderAccess({}).enabled, false);
  // A non-object `agents` map is dropped with a warning.
  const bad = normalizeSenderAccess({ agents: [] });
  assert.equal(bad.enabled, false);
  assert.equal(bad.warnings.length, 1);
});

test("normalizeSenderAccess: every grammar form compiles to its spec", () => {
  const t = normalizeSenderAccess({
    agents: {
      main: {
        alice: {},
        "discord/100000000000000001": {},
        "discord/team-bot/100000000000000001": {},
        "*": { capture: false },
      },
    },
  });
  assert.equal(t.enabled, true);
  const rows = t.agents.main;
  assert.deepEqual(rows.alice.spec, { kind: "label", label: "alice" });
  assert.deepEqual(rows["discord/100000000000000001"].spec, {
    kind: "channel",
    channel: "discord",
    senderId: "100000000000000001",
  });
  assert.deepEqual(rows["discord/team-bot/100000000000000001"].spec, {
    kind: "triple",
    channel: "discord",
    accountId: "team-bot",
    senderId: "100000000000000001",
  });
  assert.deepEqual(rows["*"].spec, { kind: "any" });
  // The raw original key is kept for warnings; flags keep the operator's shape.
  assert.equal(rows.alice.key, "alice");
  assert.equal(rows["*"].capture, false);
  assert.equal(rows["*"].recall, undefined, "unset flags stay unset on the compiled row");
  assert.deepEqual(t.warnings, []);
});

test("normalizeSenderAccess: malformed keys are dropped with warnings, never coerced", () => {
  const t = normalizeSenderAccess({
    agents: {
      main: {
        "a/b/c/d": {}, // 4 parts
        "discord//123": {}, // empty component
        "discord/*": {}, // reserved wildcard inside a multi-part key
        "   ": {}, // whitespace-only key: skipped silently (nothing to act on)
      },
    },
  });
  assert.equal(t.enabled, false, "no meaningful rows and the allow default -> disabled");
  assert.deepEqual({ ...t.agents.main }, {}); // null-prototype rows map (audit F1)
  // 4-part, empty-component, and reserved-in-multpart each warn.
  assert.equal(t.warnings.length, 3);
  assert.ok(t.warnings.every((w) => /malformed/.test(w)));
  // A non-object row is dropped with its own warning.
  const bad = normalizeSenderAccess({ agents: { main: { alice: true } } });
  assert.equal(bad.enabled, false);
  assert.equal(bad.warnings.length, 1);
  assert.match(bad.warnings[0], /not an object/);
});

test("normalizeSenderAccess: non-boolean flags drop; the row is kept with defaults", () => {
  const t = normalizeSenderAccess({ agents: { main: { alice: { capture: "no", recall: 1 } } } });
  assert.equal(t.enabled, true, "the row itself is meaningful even with dropped flags");
  const row = t.agents.main.alice;
  assert.equal(row.capture, undefined, "a truthy non-boolean must not read as an opt-in/opt-out");
  assert.equal(row.recall, undefined);
  // Unset flags read as ON at decision time (agents doctrine).
  assert.deepEqual(senderAccessDecision(t, "main", { kind: "openclaw", id: "alice" }, true), {
    capture: true,
    recall: true,
  });
});

test("normalizeSenderAccess: duplicate keys colliding after trim are first-wins with a warning", () => {
  // "alice" and " alice " compile to ONE key after trim: the registry's
  // first-wins doctrine applies — the first row is kept, the duplicate is
  // dropped WITH a warning (a silent last-wins overwrite would let config
  // order alone decide which flags apply).
  const t = normalizeSenderAccess({
    agents: {
      main: {
        alice: { recall: false },
        " alice ": { capture: false },
      },
    },
  });
  assert.equal(t.enabled, true);
  assert.equal(Object.keys(t.agents.main).length, 1, "the duplicate collapses to one row");
  // The FIRST row wins: recall:false kept; the duplicate's capture:false never applies.
  assert.equal(t.agents.main.alice.recall, false);
  assert.equal(t.agents.main.alice.capture, undefined);
  assert.equal(t.warnings.length, 1);
  assert.match(t.warnings[0], /sender key "alice" duplicated for agent "main"; first wins/);
  // The decision reflects the FIRST row — last-wins would give capture:false/recall:true.
  assert.deepEqual(senderAccessDecision(t, "main", { kind: "openclaw", id: "alice" }, true), {
    capture: true,
    recall: false,
  });
  // Distinct keys never warn.
  const distinct = normalizeSenderAccess({ agents: { main: { alice: {}, bob: {} } } });
  assert.deepEqual(distinct.warnings, []);
});

test("normalizeSenderAccess: the nested agents/rows structure compiles per agent, once in resolveConfig", () => {
  const raw = {
    default: "deny",
    agents: {
      main: { alice: {} },
      utils: { "telegram/777": { recall: false } },
    },
  };
  const t = normalizeSenderAccess(raw);
  assert.equal(t.enabled, true);
  assert.equal(t.defaultPolicy, "deny");
  assert.deepEqual(Object.keys(t.agents).sort(), ["main", "utils"]);
  assert.deepEqual(t.agents.utils["telegram/777"].recall, false);
  // resolveConfig normalizes the same table exactly once (drop-don't-coerce
  // diagnostics ride on the table, not a second return value).
  const cfg = resolveConfig({ sender_access: raw });
  assert.deepEqual(cfg.sender_access, t);
  // effectiveConfig spreads cfg through untouched: the matrix has no
  // handshake/server layer.
  assert.equal(effectiveConfig(cfg, fakeHandshake()).sender_access, cfg.sender_access);
});

test("normalizeSenderAccess: reserved AGENT keys are rejected with warnings; real rows unaffected (audit F1)", () => {
  // A JS object literal would SET the prototype for "__proto__"; JSON.parse
  // creates the OWN enumerable property — the shape JSON-parsed config
  // carries, and the one that used to hit table.agents's __proto__ setter and
  // replace its prototype with the rows map.
  const t = normalizeSenderAccess(
    JSON.parse(
      '{"default":"deny","agents":{"__proto__":{"alice":{"recall":false}},"constructor":{"alice":{"recall":false}},"prototype":{"alice":{"recall":false}},"main":{"alice":{"recall":false}}}}',
    ),
  );
  assert.equal(
    Object.getPrototypeOf(t.agents),
    null,
    "null-prototype table: no setter to hit, no inherited members to resolve",
  );
  assert.deepEqual(Object.keys(t.agents), ["main"], "only the real agent row survives");
  // One warning per reserved key, naming the offending key.
  assert.equal(t.warnings.length, 3);
  assert.ok(t.warnings.every((w) => /reserved agent key/.test(w)));
  assert.ok(t.warnings.some((w) => w.includes('"__proto__"')));
  assert.ok(t.warnings.some((w) => w.includes('"constructor"')));
  assert.ok(t.warnings.some((w) => w.includes('"prototype"')));
  // Probe-style (the audit's crash vector): the decision for the real agent
  // reflects ONLY the legitimate row ...
  assert.deepEqual(senderAccessDecision(t, "main", { kind: "openclaw", id: "alice" }, true), {
    capture: true,
    recall: false,
  });
  // ... and an unlisted agent id — including one shaped like a polluted key —
  // resolves NOTHING through the prototype chain and never throws (it fell
  // through to a row-shaped object before the fix, and row.spec.kind threw).
  assert.deepEqual(senderAccessDecision(t, "alice", { kind: "openclaw", id: "alice" }, true), {
    capture: false,
    recall: false,
  });
  assert.equal(t.agents["__proto__"], undefined, "a polluted-shaped lookup resolves no row");
  assert.equal(t.agents["toString"], undefined, "inherited members are unreachable");
  // The null-prototype rows map carries only the real row.
  assert.deepEqual(Object.keys(t.agents.main), ["alice"]);
});

test("normalizeSenderAccess: reserved SENDER keys are rejected, not reported as duplicates (audit F2)", () => {
  // On a plain-object rows map the first-wins duplicate check (`rows[key]
  // !== undefined`) would hit the inherited __proto__ GETTER (Object.prototype)
  // for a FIRST-TIME "__proto__" sender key and emit a bogus "duplicated"
  // warning. The reserved-key check runs before it, and the rows map is
  // null-prototype, so the duplicate check is own-only.
  const t = normalizeSenderAccess(
    JSON.parse('{"agents":{"main":{"__proto__":{"recall":false},"constructor":{},"alice":{}}}}'),
  );
  assert.equal(t.warnings.length, 2, "one reserved-key warning each; NO duplicate warning");
  assert.ok(t.warnings.every((w) => /reserved sender key/.test(w)));
  assert.ok(t.warnings.every((w) => !/duplicated/.test(w)));
  assert.ok(t.warnings.some((w) => w.includes('"__proto__"')));
  assert.ok(t.warnings.some((w) => w.includes('"constructor"')));
  // The legit sender key still works: the row compiles and the decision
  // reflects it (unset flags default on).
  assert.deepEqual(Object.keys(t.agents.main), ["alice"]);
  assert.deepEqual(senderAccessDecision(t, "main", { kind: "openclaw", id: "alice" }, true), {
    capture: true,
    recall: true,
  });
  // The duplicate check itself stays first-wins for REAL keys (the old
  // undefined-check shape still collapses post-trim collisions).
  const dup = normalizeSenderAccess({ agents: { main: { alice: { recall: false }, " alice ": {} } } });
  assert.equal(dup.warnings.length, 1);
  assert.match(dup.warnings[0], /duplicated for agent "main"; first wins/);
});

test("senderAccessDecision: a disabled table returns null (off path)", () => {
  const t = normalizeSenderAccess(undefined);
  assert.equal(senderAccessDecision(t, "main", { kind: "openclaw", id: "alice" }, true), null);
  assert.equal(senderAccessDecision(t, "main", null, false), null);
  assert.equal(senderAccessDecision(t, "main", null, true), null);
});

test("senderAccessDecision: exact label hit via registry composition (resolved channel sender)", () => {
  // The Task 1 registry resolves the channel sender onto the label "alice";
  // the bare-label row then matches the RESOLVED identity — this is how
  // "allowlist specific OpenClaw identities" works.
  const cfg = resolveConfig({
    openclaw_identities: { alice: { channel_accounts: [{ channel: "discord", sender_id: "123" }] } },
    sender_access: { agents: { main: { alice: {} } } },
  });
  const sender = senderIdentityFromCtx({ channel: "discord", senderId: "123" });
  const resolved = resolveOpenClawIdentity(cfg.openclaw_identities, sender!);
  assert.equal(resolved!.kind, "openclaw");
  assert.equal(resolved!.id, "alice");
  assert.deepEqual(senderAccessDecision(cfg.sender_access, "main", resolved, true), { capture: true, recall: true });
  // An UNRESOLVED channel sender never matches a label row (it stays channel
  // kind; label rows only match openclaw-kind identities).
  assert.deepEqual(
    senderAccessDecision(cfg.sender_access, "main", { kind: "channel", id: "123", channel: "discord", accountId: "default" }, true),
    { capture: true, recall: true }, // unmatched -> allow default
  );
  // The resolveSenderAccess seam composes detection + registry + decision.
  assert.deepEqual(resolveSenderAccess(cfg, { agentId: "main", channel: "discord", senderId: "123" }), {
    capture: true,
    recall: true,
  });
});

test("senderAccessDecision: channel rows match any account; triple rows are account-exact", () => {
  const t = normalizeSenderAccess({ agents: { main: { "discord/123": {}, "telegram/acctA/456": {} } } });
  const chan = (channel: string, senderId: string, accountId?: string): SenderIdentity => ({
    kind: "channel",
    id: senderId,
    channel,
    accountId,
  });
  // 2-part row: any account matches.
  assert.deepEqual(senderAccessDecision(t, "main", chan("discord", "123", "acctX"), true), { capture: true, recall: true });
  assert.deepEqual(senderAccessDecision(t, "main", chan("discord", "123"), true), { capture: true, recall: true });
  // 3-part row: the same native id on a DIFFERENT account does NOT match
  // (mirrors OpenClaw's binding model). Unmatched here falls to the allow
  // default — and under a deny default the same miss denies.
  assert.deepEqual(senderAccessDecision(t, "main", chan("telegram", "456", "acctA"), true), { capture: true, recall: true });
  assert.deepEqual(senderAccessDecision(t, "main", chan("telegram", "456", "acctB"), true), { capture: true, recall: true });
  const deny = normalizeSenderAccess({ default: "deny", agents: { main: { "telegram/acctA/456": {} } } });
  assert.deepEqual(senderAccessDecision(deny, "main", chan("telegram", "456", "acctB"), true), { capture: false, recall: false });
  assert.deepEqual(senderAccessDecision(deny, "main", chan("telegram", "456", "acctA"), true), { capture: true, recall: true });
});

test("senderAccessDecision: '*' row is the agent-wide fallback; exact rows beat it and replace it", () => {
  const t = normalizeSenderAccess({
    default: "deny",
    agents: {
      main: {
        "*": { capture: false, recall: false },
        alice: { recall: true },
      },
    },
  });
  // alice matches her exact row: capture unset -> ON (row defaults), recall
  // from the row. The "*" row is NOT merged — an exact row replaces it.
  assert.deepEqual(senderAccessDecision(t, "main", { kind: "openclaw", id: "alice" }, true), { capture: true, recall: true });
  // bob falls to "*": both off.
  assert.deepEqual(senderAccessDecision(t, "main", { kind: "openclaw", id: "bob" }, true), { capture: false, recall: false });
  // No rows for the agent -> global default.
  const denyAll = normalizeSenderAccess({ default: "deny", agents: { main: {} } });
  assert.deepEqual(senderAccessDecision(denyAll, "main", { kind: "openclaw", id: "bob" }, true), { capture: false, recall: false });
});

test("senderAccessDecision: exact-row specificity is deterministic — triple beats channel in either config order", () => {
  // A sender on account "acctA" matches BOTH the 2-part channel row and the
  // 3-part triple row; the winner must not ride on Record insertion order:
  // the most specific kind (triple) wins regardless of which key the config
  // listed first.
  const sender: SenderIdentity = { kind: "channel", id: "123", channel: "discord", accountId: "acctA" };
  const orderA = normalizeSenderAccess({
    default: "deny",
    agents: { main: { "discord/123": { recall: false }, "discord/acctA/123": { capture: false } } },
  });
  const orderB = normalizeSenderAccess({
    default: "deny",
    agents: { main: { "discord/acctA/123": { capture: false }, "discord/123": { recall: false } } },
  });
  // Triple row wins in BOTH orders: capture:false from the triple; recall
  // unset -> ON. (Insertion-order matching would flip orderA to the channel
  // row's recall:false — this test pins the fix.)
  const expected = { capture: false, recall: true };
  assert.deepEqual(senderAccessDecision(orderA, "main", sender, true), expected);
  assert.deepEqual(senderAccessDecision(orderB, "main", sender, true), expected);
  // A sender on a DIFFERENT account matches only the channel row (triple rows
  // are account-exact) — and still gets it.
  const otherAccount: SenderIdentity = { kind: "channel", id: "123", channel: "discord", accountId: "acctB" };
  assert.deepEqual(senderAccessDecision(orderA, "main", otherAccount, true), { capture: true, recall: false });
});

test("senderAccessDecision: senderless bypass with/without channel context", () => {
  const deny = normalizeSenderAccess({ default: "deny" });
  // No sender AND no channel context: operator surface (Control UI/CLI/system)
  // -> BYPASS; the matrix never speaks, so deny-by-default cannot self-lock-out.
  assert.equal(senderAccessDecision(deny, "main", null, false), null);
  // Channel context WITHOUT a sender: external traffic the host failed to
  // label -> UNMATCHED -> defaultPolicy (deny closes the bypass hole).
  assert.deepEqual(senderAccessDecision(deny, "main", null, true), { capture: false, recall: false });
  // Allow default: the same unmatched turn keeps full memory.
  const allow = normalizeSenderAccess({ default: "allow", agents: { main: { alice: {} } } });
  assert.deepEqual(senderAccessDecision(allow, "main", null, true), { capture: true, recall: true });
});

test("senderAccessDecision: matching is case-sensitive on raw components", () => {
  const t = normalizeSenderAccess({ default: "deny", agents: { main: { Alice: {} } } });
  // "Alice" row does NOT match sender "alice": raw, case-sensitive ===.
  assert.deepEqual(senderAccessDecision(t, "main", { kind: "openclaw", id: "alice" }, true), { capture: false, recall: false });
  assert.deepEqual(senderAccessDecision(t, "main", { kind: "openclaw", id: "Alice" }, true), { capture: true, recall: true });
  // Channel rows too: "Discord/123" does not match channel "discord".
  const t2 = normalizeSenderAccess({ default: "deny", agents: { main: { "Discord/123": {} } } });
  assert.deepEqual(
    senderAccessDecision(t2, "main", { kind: "channel", id: "123", channel: "discord", accountId: "default" }, true),
    { capture: false, recall: false },
  );
});

test("senderAccessDecision: unset row flags default on; rows are scoped per agent", () => {
  const t = normalizeSenderAccess({ default: "deny", agents: { main: { alice: { capture: false } } } });
  const alice: SenderIdentity = { kind: "openclaw", id: "alice" };
  // capture:false from the row; recall unset -> ON (agents doctrine).
  assert.deepEqual(senderAccessDecision(t, "main", alice, true), { capture: false, recall: true });
  // Agent scoping: the same sender under agent "utils" has NO rows -> default.
  assert.deepEqual(senderAccessDecision(t, "utils", alice, true), { capture: false, recall: false });
});

test("registerMeminiTools: sender_access deny returns the existing error shape with ZERO client calls", async () => {
  const { byName, client } = collectTools(
    fakeHandshake(),
    { sender_access: { default: "deny" } },
    { agentId: "main", channel: "discord", senderId: "999" },
  );
  const note = "memini: memory access for this sender is disabled by policy";
  const recall = await byName.memory_recall.execute("id", { query: "q" });
  assert.deepEqual(JSON.parse(recall.content[0].text), { results: [], note });
  const briefing = await byName.memory_briefing.execute("id", {});
  assert.deepEqual(JSON.parse(briefing.content[0].text), { briefing: null, error: note });
  const list = await byName.memory_list.execute("id", {});
  assert.deepEqual(JSON.parse(list.content[0].text), { memories: [], note });
  const remember = await byName.memory_remember.execute("id", { content: "fact" });
  assert.deepEqual(JSON.parse(remember.content[0].text), { id: null, success: false, error: note });
  const forget = await byName.memory_forget.execute("id", { id: "m1" });
  assert.deepEqual(JSON.parse(forget.content[0].text), { forgotten: false, error: note });
  assert.equal(client.calls.length, 0, "a denied sender must make NO server call");
});

test("registerMeminiTools: an allowlisted resolved sender flows normally through the tools", async () => {
  const { byName, client } = collectTools(
    fakeHandshake(),
    {
      openclaw_identities: { alice: { channel_accounts: [{ channel: "discord", sender_id: "123" }] } },
      sender_access: { default: "deny", agents: { main: { alice: {} } } },
    },
    { agentId: "main", channel: "discord", senderId: "123" },
  );
  const recall = await byName.memory_recall.execute("id", { query: "q" });
  assert.ok(JSON.parse(recall.content[0].text).results.length > 0);
  const remember = await byName.memory_remember.execute("id", { content: "fact" });
  assert.equal(JSON.parse(remember.content[0].text).success, true);
  assert.ok(client.calls.length > 0, "the allowlisted sender reaches the server");
});

test("resolveConfig: sender_access absent keeps the disabled table on every config path", () => {
  // The byte-identical off path starts here: no sender_access anywhere.
  const cfg = resolveConfig({ namespace_per_agent: false });
  assert.equal(cfg.sender_access.enabled, false);
  assert.equal(cfg.sender_access.defaultPolicy, "allow");
  assert.deepEqual({ ...cfg.sender_access.agents }, {}); // null-prototype table (audit F1)
  assert.deepEqual(cfg.sender_access.warnings, []);
  // ...and the decision seam agrees: null for every ctx shape.
  assert.equal(resolveSenderAccess(cfg, { agentId: "main", channel: "discord", senderId: "1" }), null);
  assert.equal(resolveSenderAccess(cfg, {}), null);
});

// --- buildWarnings: the operator-facing warning surfaces -------------------------
//
// buildWarnings feeds /memini-status' WARNINGS block. The two misconfiguration
// surfaces (registry collisions, sender_access normalize damage) must fire
// exactly when the compiled config carries the damage — and never on a
// clean/off install (byte-identical output). register()'s startup twin of the
// collision warning is pinned in regression.test.mjs.

// Minimal transport bootstrap: the warnings under test never read the server,
// only boot.baseUrl/apiKey (the plaintext-bearer probe) — defaults keep it safe.
function fakeBoot() {
  return {
    baseUrl: "http://localhost:8080",
    apiKey: "",
    requireHttps: false,
    debug: false,
    agent: "",
    namespaceEnv: "",
    namespacePrefixEnv: "",
    homeEnv: "",
    timeoutMs: 30000,
  };
}

test("buildWarnings: registry collisions surface as warn regardless of the feature keys", () => {
  // Feature keys ABSENT on purpose: a colliding registry is misconfiguration,
  // and the note fires even with namespace_per_user_or_sender off.
  const live = resolveConfig({
    namespace_per_agent: false,
    openclaw_identities: {
      alice: { channel_accounts: [{ channel: "discord", sender_id: "dup" }] },
      bob: { channel_accounts: [{ channel: "discord", sender_id: "dup" }] },
    },
  });
  const w = buildWarnings(fakeBoot(), live, undefined).find((x) => x.code === "openclaw-identity-collisions");
  assert.ok(w, "the collision note must surface");
  assert.equal(w.level, "warn");
  assert.match(w.message, /1 collision\(s\)/);
  assert.match(w.message, /alice/);
  assert.match(w.message, /bob/);
  assert.match(w.fix ?? "", /openclaw_identities/);
  // Bounded: the first collision is named, the rest counted.
  const many = resolveConfig({
    namespace_per_agent: false,
    openclaw_identities: {
      alice: { channel_accounts: [{ channel: "discord", sender_id: "dup" }] },
      bob: { channel_accounts: [{ channel: "discord", sender_id: "dup" }] },
      carol: { channel_accounts: [{ channel: "discord", sender_id: "dup" }] },
    },
  });
  const w2 = buildWarnings(fakeBoot(), many, undefined).find((x) => x.code === "openclaw-identity-collisions");
  assert.ok(w2);
  assert.match(w2.message, /2 collision\(s\)/);
  assert.match(w2.message, /\(\+1 more\)/);
  // A clean registry produces no such note.
  const clean = resolveConfig({ namespace_per_agent: false, openclaw_identities: { alice: {} } });
  assert.equal(buildWarnings(fakeBoot(), clean, undefined).some((x) => x.code === "openclaw-identity-collisions"), false);
});

test("buildWarnings: sender_access normalize problems surface as warn; clean/off configs produce none", () => {
  // Off path: no sender_access key -> empty warnings list -> no note
  // (byte-identical output for feature-off installs).
  const off = resolveConfig({ namespace_per_agent: false });
  assert.equal(buildWarnings(fakeBoot(), off, undefined).some((x) => x.code === "sender-access-config-problems"), false);
  // Invalid default + two malformed keys: ONE warn naming the count and the
  // first three problems.
  const live = resolveConfig({
    namespace_per_agent: false,
    sender_access: {
      default: "DENY",
      agents: { main: { "a/b/c/d": {}, "discord//123": {} } },
    },
  });
  const w = buildWarnings(fakeBoot(), live, undefined).find((x) => x.code === "sender-access-config-problems");
  assert.ok(w);
  assert.equal(w.level, "warn");
  assert.match(w.message, /3 problem\(s\) dropped at normalize time/);
  assert.match(w.message, /a\/b\/c\/d/);
  assert.match(w.fix ?? "", /plugins\.entries\.memini\.config/);
  // A well-formed enabled matrix produces no such note.
  const clean = resolveConfig({
    namespace_per_agent: false,
    sender_access: { default: "deny", agents: { main: { alice: {} } } },
  });
  assert.equal(buildWarnings(fakeBoot(), clean, undefined).some((x) => x.code === "sender-access-config-problems"), false);
});

// --- follow-ups to PR #115 review ------------------------------------------------

test("sender id without a channel is external traffic, never the operator bypass", () => {
  for (const ctx of [
    { agentId: "main", senderId: "999" },
    { agentId: "main", requesterSenderId: "999" },
    { agentId: "main", senderExternalId: "999" },
  ]) {
    assert.equal(hasChannelContext(ctx), true);
    // Matrix: a deny default applies instead of the senderless bypass.
    const cfg = resolveConfig({ sender_access: { default: "deny" } });
    assert.deepEqual(resolveSenderAccess(cfg, ctx), { capture: false, recall: false });
    // Per-sender: fail closed, never the no_sender fallback.
    const on = resolveConfig({ namespace_per_user_or_sender: true });
    assert.deepEqual(resolvePerSenderScope(on, ctx), { ok: false, reason: "sender_without_channel" });
  }
  // channelContext.sender.id without a channel field: same reason.
  const on = resolveConfig({ namespace_per_user_or_sender: true });
  assert.deepEqual(
    resolvePerSenderScope(on, { agentId: "main", channelContext: { sender: { id: "999" } } }),
    { ok: false, reason: "sender_without_channel" },
  );
  // Operator surfaces with no sender signal keep the bypass.
  assert.equal(resolveSenderAccess(resolveConfig({ sender_access: { default: "deny" } }), { agentId: "main" }), null);
});

test("sender_access: channel/triple rows still apply after the sender is registered", () => {
  const identities = {
    alice: { channel_accounts: [{ channel: "discord", account_id: "team-bot", sender_id: "123" }] },
  };
  const ctx = { agentId: "main", channel: "discord", accountId: "team-bot", senderId: "123" };
  const deny = { recall: false, capture: false };
  for (const key of ["discord/123", "discord/team-bot/123"]) {
    const cfg = resolveConfig({
      openclaw_identities: identities,
      sender_access: { default: "allow", agents: { main: { [key]: deny } } },
    });
    assert.deepEqual(resolveSenderAccess(cfg, ctx), { capture: false, recall: false }, key);
  }
  // The account-specific row beats the identity-wide label row.
  const both = resolveConfig({
    openclaw_identities: identities,
    sender_access: { default: "allow", agents: { main: { alice: {}, "discord/123": deny } } },
  });
  assert.deepEqual(resolveSenderAccess(both, ctx), { capture: false, recall: false });
  // A label row alone still matches the resolved sender.
  const label = resolveConfig({
    openclaw_identities: identities,
    sender_access: { default: "deny", agents: { main: { alice: {} } } },
  });
  assert.deepEqual(resolveSenderAccess(label, ctx), { capture: true, recall: true });
  // A raw triple row on a different account does not match.
  const other = resolveConfig({
    openclaw_identities: identities,
    sender_access: { default: "allow", agents: { main: { "discord/other-bot/123": deny } } },
  });
  assert.deepEqual(resolveSenderAccess(other, ctx), { capture: true, recall: true });
});

test("normalizeSenderAccess: agent keys colliding after trim are first-wins with a warning", () => {
  const t = normalizeSenderAccess({
    default: "deny",
    agents: { main: { alice: {} }, " main ": { "*": {} } },
  });
  assert.deepEqual(Object.keys(t.agents.main), ["alice"]);
  assert.equal(t.warnings.length, 1);
  assert.match(t.warnings[0], /agent key "main" duplicated in sender_access.agents; first wins/);
});

test("registerMeminiTools: per-sender no_sender stays fail-closed for tools", async () => {
  const { byName, client } = collectTools(fakeHandshake(), { namespace_per_user_or_sender: true }, { agentId: "main" });
  const remember = await byName.memory_remember.execute("id", { content: "fact" });
  assert.match(JSON.parse(remember.content[0].text).error, /no_sender/);
  assert.equal(client.calls.length, 0);
});

test("registerMeminiTools: per-sender sender_without_channel still fails closed with no server call", async () => {
  const { byName, client } = collectTools(
    fakeHandshake(),
    { namespace_per_user_or_sender: true },
    { agentId: "main", requesterSenderId: "999" },
  );
  const remember = await byName.memory_remember.execute("id", { content: "fact" });
  assert.match(JSON.parse(remember.content[0].text).error, /sender_without_channel/);
  assert.equal(client.calls.length, 0);
});

test("normalizeOpenClawIdentities: names sharing a namespace segment are reported", () => {
  const reg = normalizeOpenClawIdentities({ "bob!": {}, "bob@": {}, "...": {}, carol: {}, " carol ": {} });
  assert.equal(reg.collisions.length, 2);
  assert.match(reg.collisions[0], /"bob!" and "bob@" share namespace segment "bob"/);
  assert.match(reg.collisions[1], /"\.\.\." has no usable namespace segment/);
});

test("senderIdentityFromCtx: a blank accountId falls through to agentAccountId", () => {
  assert.deepEqual(
    senderIdentityFromCtx({ channel: "discord", accountId: "  ", agentAccountId: "team-bot", senderId: "1" }),
    { kind: "channel", id: "1", channel: "discord", accountId: "team-bot" },
  );
});

// --- per-model / per-provider recall policy --------------------------------------
//
// Pure-function coverage of the model floor: normalize
// (drop-don't-coerce, reserved keys), the tri-state specificity ladder, the
// hook/tool context adapters, the buildWarnings surface, and the emitted
// config schema. Hook/tool wiring through plugin.register lives in
// regression.test.mjs.

test("model recall: absent keys compile to the disabled table (off path)", () => {
  // The byte-identical off path starts here: no model-recall keys anywhere.
  for (const cfg of [resolveConfig(undefined), resolveConfig({})]) {
    const t = cfg.model_recall;
    assert.equal(t.enabled, false);
    assert.equal(t.defaultPolicy, "allow");
    // The map is NULL-PROTOTYPE (audit F1/F2 doctrine): spread compares
    // the own properties (strict deepEqual also compares prototypes).
    assert.deepEqual({ ...t.providers }, {});
    assert.deepEqual(t.warnings, []);
    // ...and every verdict is "unspecified" for every input shape: the
    // deny-only floor in recallHandler and the read tools never fire.
    assert.equal(modelRecallDecision(t, "local-model", "qwen"), "unspecified");
    assert.equal(modelRecallDecision(t, undefined, undefined), "unspecified");
    assert.equal(modelRecallDecision(t, "", "  "), "unspecified");
    assert.equal(resolveModelRecallGate(cfg, { modelProviderId: "x", modelId: "y" }), "unspecified");
    assert.equal(resolveModelRecallGateFromToolCtx(cfg, { activeModel: { provider: "x", modelId: "y" } }), "unspecified");
  }
  // Config-only layer: effectiveConfig spreads the table through untouched
  // (no handshake/server layer, like sender_access).
  const on = resolveConfig({ recall_per_model_provider: { "local-model": { enabled: true } } });
  assert.equal(effectiveConfig(on, fakeHandshake()).model_recall, on.model_recall);
});

test("model recall: the README example config compiles exactly", () => {
  const t = normalizeModelRecallPolicy({
    "local-model": { enabled: true },
    "openai-codex-subscription": { enabled: false },
    "my-llm-gateway-proxy": {
      "qwen-local-model-2": true,
      "gpt-5.6-sol": false,
      "claude-opus-5.5-zdr": true,
    },
  });
  assert.equal(t.enabled, true);
  assert.equal(t.defaultPolicy, "allow");
  assert.deepEqual(Object.keys(t.providers).sort(), [
    "local-model",
    "my-llm-gateway-proxy",
    "openai-codex-subscription",
  ]);
  assert.equal(t.providers["local-model"].enabled, true);
  assert.deepEqual({ ...t.providers["local-model"].models }, {});
  assert.equal(t.providers["openai-codex-subscription"].enabled, false);
  assert.deepEqual({ ...t.providers["openai-codex-subscription"].models }, {});
  assert.deepEqual({ ...t.providers["my-llm-gateway-proxy"].models }, {
    "qwen-local-model-2": true,
    "gpt-5.6-sol": false,
    "claude-opus-5.5-zdr": true,
  });
  assert.deepEqual(t.warnings, [], "the verbatim example drops nothing");
  // The ladder over the example: provider-level defaults, per-model entries,
  // and the allow default for everything unlisted.
  assert.equal(modelRecallDecision(t, "local-model", "any-model"), "allow");
  assert.equal(modelRecallDecision(t, "openai-codex-subscription", "gpt-5.6-sol"), "deny");
  assert.equal(modelRecallDecision(t, "my-llm-gateway-proxy", "qwen-local-model-2"), "allow");
  assert.equal(modelRecallDecision(t, "my-llm-gateway-proxy", "gpt-5.6-sol"), "deny");
  assert.equal(modelRecallDecision(t, "my-llm-gateway-proxy", "claude-opus-5.5-zdr"), "allow");
  // Unlisted model under a listed provider (no provider-level enabled): falls
  // through the row to the allow default.
  assert.equal(modelRecallDecision(t, "my-llm-gateway-proxy", "unlisted-model"), "allow");
  assert.equal(modelRecallDecision(t, "unlisted-provider", "any-model"), "allow");
});

test("model recall: a provider/model ref as a model key is kept but warned", () => {
  const t = normalizeModelRecallPolicy({
    openrouter: { "openrouter/gpt-x": false, "meta-llama/llama-4": false },
  });
  assert.equal(t.warnings.length, 1);
  assert.match(t.warnings[0], /openrouter\/gpt-x.*bare model id/);
  assert.equal(modelRecallDecision(t, "openrouter", "meta-llama/llama-4"), "deny");
});

test("model recall: the specificity ladder is first-match-wins", () => {
  const t = normalizeModelRecallPolicy({
    "p-deny": { enabled: false, "m-allow": true },
    "p-allow": { enabled: true, "m-deny": false },
  });
  // Ladder 1 (exact provider+model) beats ladder 2 (the provider-level
  // default), both directions: a per-model exception inside a row wins.
  assert.equal(modelRecallDecision(t, "p-deny", "m-allow"), "allow");
  assert.equal(modelRecallDecision(t, "p-allow", "m-deny"), "deny");
  // Ladder 2 beats ladder 3 (the default policy) in BOTH directions: a
  // listed provider row is the allowlist mechanism — default:"deny" with a
  // row enabled:true admits exactly that provider, and a row enabled:false
  // under default:"allow" is the denylist mechanism.
  const allowlist = normalizeModelRecallPolicy({ default: "deny", trusted: { enabled: true } });
  assert.equal(modelRecallDecision(allowlist, "trusted", "any-model"), "allow");
  assert.equal(modelRecallDecision(allowlist, "unlisted", "any-model"), "deny");
  assert.equal(modelRecallDecision(allowlist, undefined, undefined), "deny");
  const denylist = normalizeModelRecallPolicy({ distrusted: { enabled: false } });
  assert.equal(modelRecallDecision(denylist, "distrusted", "any-model"), "deny");
  assert.equal(modelRecallDecision(denylist, "unlisted", "anything"), "allow");
  // An invalid default is dropped back to "allow" (the off-path value) with a
  // warning — never coerced into a policy the operator did not write.
  const bad = normalizeModelRecallPolicy({ default: "DENY", p: { enabled: false } });
  assert.equal(bad.defaultPolicy, "allow");
  assert.equal(bad.warnings.length, 1);
  assert.match(bad.warnings[0], /DENY/);
  assert.equal(modelRecallDecision(bad, "unlisted", "x"), "allow");
});

test("model recall: absent identity legs fall to the default policy", () => {
  const deny = normalizeModelRecallPolicy({ default: "deny" });
  const allow = normalizeModelRecallPolicy({ p: { enabled: false } });
  // undefined legs -> the default decides (denylist unaffected, allowlist closed).
  assert.equal(modelRecallDecision(deny, undefined, undefined), "deny");
  assert.equal(modelRecallDecision(allow, undefined, undefined), "allow");
  // Empty/whitespace legs behave exactly like missing ones.
  assert.equal(modelRecallDecision(deny, "", "  "), "deny");
  assert.equal(modelRecallDecision(deny, "   ", ""), "deny");
  // Non-string legs are never coerced (host metadata is untrusted input).
  assert.equal(modelRecallDecision(deny, 42 as any, null as any), "deny");
  // A listed provider+model still needs BOTH legs at ladder 1.
  const t = normalizeModelRecallPolicy({ default: "deny", p: { m: true } });
  assert.equal(modelRecallDecision(t, "p", "m"), "allow");
  assert.equal(modelRecallDecision(t, "p", undefined), "deny");
  assert.equal(modelRecallDecision(t, undefined, "m"), "deny");
  // The hook adapter: empty/whitespace/non-string legs are absence.
  const cfg = resolveConfig({ recall_per_model_provider: { default: "deny" } });
  assert.equal(resolveModelRecallGate(cfg, {}), "deny");
  assert.equal(resolveModelRecallGate(cfg, { modelProviderId: "  ", modelId: "  " }), "deny");
  assert.equal(resolveModelRecallGate(cfg, { modelProviderId: 42, modelId: null }), "deny");
  // Trimmed ids match the compiled (trimmed) rows.
  const cfg2 = resolveConfig({ recall_per_model_provider: { "local-model": { enabled: false } } });
  assert.equal(resolveModelRecallGate(cfg2, { modelProviderId: " local-model ", modelId: "m" }), "deny");
});

test("model recall: reserved keys are rejected, tables are null-prototype", () => {
  // A JS object literal would SET the prototype for "__proto__"; JSON.parse
  // creates the OWN enumerable property — the shape JSON-parsed config carries
  // (the audit F1/F2 doctrine, same as sender_access).
  const t = normalizeModelRecallPolicy(
    JSON.parse(
      '{"__proto__":{"enabled":false},"constructor":{"enabled":false},"prototype":{"enabled":false}," default ":{"enabled":false},"real":{"enabled":true,"__proto__":false}}',
    ),
  );
  assert.equal(Object.getPrototypeOf(t.providers), null, "null-prototype providers table");
  assert.equal(Object.getPrototypeOf(t.providers.real.models), null, "null-prototype row models map");
  assert.deepEqual(Object.keys(t.providers), ["real"], "only the real provider row survives");
  // One warning per reserved key: 3 provider keys + 1 post-trim " default "
  // + 1 reserved model key inside the real row = 5.
  assert.equal(t.warnings.length, 5);
  assert.ok(t.warnings.every((w) => /reserved/.test(w)));
  assert.ok(t.warnings.some((w) => w.includes('"__proto__"')));
  assert.ok(t.warnings.some((w) => w.includes('"constructor"')));
  assert.ok(t.warnings.some((w) => w.includes('"prototype"')));
  assert.ok(t.warnings.some((w) => w.includes('"default"')));
  assert.ok(t.warnings.some((w) => /reserved model key "__proto__" for provider "real" rejected/.test(w)));
  // Probe-style lookups resolve NOTHING through the prototype chain.
  assert.equal(t.providers["__proto__"], undefined);
  assert.equal(t.providers["toString"], undefined, "inherited members are unreachable");
  assert.equal(t.providers.real.models["toString"], undefined);
  // The real row still works (the reserved model key dropped, enabled kept).
  assert.equal(t.providers.real.enabled, true);
  assert.deepEqual(Object.keys(t.providers.real.models), []);
  assert.equal(modelRecallDecision(t, "real", "real-model"), "allow");
  assert.equal(modelRecallDecision(t, "__proto__", "__proto__"), "allow", "polluted-shaped ids match no row -> allow default");
});

test("model recall: a literal 'default' provider is rejected; the policy slot is consumed", () => {
  // The exact own "default" key IS the policy slot: {default:"deny"} sets the
  // policy and never compiles a provider row (no warning — it is the legal
  // use of the slot).
  const policyOnly = normalizeModelRecallPolicy({ default: "deny" });
  assert.equal(policyOnly.defaultPolicy, "deny");
  assert.equal(policyOnly.enabled, true);
  assert.deepEqual({ ...policyOnly.providers }, {});
  assert.deepEqual(policyOnly.warnings, []);
  assert.deepEqual(normalizeModelRecallPolicy({ default: "allow" }).warnings, []);
  // A provider-row SHAPE under "default" cannot be a provider: the default
  // handling warns (not a valid policy value) and no row compiles — the
  // reserved-key doctrine for a provider literally named "default".
  const rowShaped = normalizeModelRecallPolicy({ default: { enabled: true } });
  assert.equal(rowShaped.defaultPolicy, "allow");
  assert.deepEqual({ ...rowShaped.providers }, {});
  assert.equal(rowShaped.warnings.length, 1);
  assert.match(rowShaped.warnings[0], /not "allow" or "deny"/);
  // A model literally named "enabled" is inexpressible: the row key always
  // means the provider-level default (the canonical example uses exactly
  // that shape — { "local-model": { enabled: true } } — and compiles clean).
  const clean = normalizeModelRecallPolicy({ "local-model": { enabled: true } });
  assert.deepEqual(clean.warnings, []);
  assert.equal(clean.providers["local-model"].enabled, true);
});

test("model recall: non-boolean values drop, never coerce; malformed rows drop with warnings", () => {
  const t = normalizeModelRecallPolicy({ p: { enabled: "yes", m1: 1, m2: true, m3: null } });
  // enabled:"yes" drops — the row keeps only its compiled model entries.
  assert.equal(t.providers.p.enabled, undefined, "a truthy non-boolean must not read as a permission it never was");
  assert.deepEqual({ ...t.providers.p.models }, { m2: true });
  assert.equal(t.enabled, true, "the compiled booleans enable the table");
  // warnings: enabled + m1 + m3 (the provider row) = 3.
  assert.equal(t.warnings.length, 3);
  // A non-object row drops with its own warning.
  const badRow = normalizeModelRecallPolicy({ p: true });
  assert.equal(badRow.enabled, false);
  assert.equal(badRow.warnings.length, 1);
  assert.match(badRow.warnings[0], /row is not an object/);
  // An EMPTY (vacuous) row is dropped SILENTLY — no warning, not in the table.
  const vacuous = normalizeModelRecallPolicy({ p: {} });
  assert.deepEqual({ ...vacuous.providers }, {});
  assert.deepEqual(vacuous.warnings, []);
  assert.equal(vacuous.enabled, false);
  // Post-trim duplicates: FIRST-WINS with a warning (provider AND model keys).
  const dup = normalizeModelRecallPolicy({ p: { enabled: false }, " p ": { enabled: true }, q: { m: true, " m ": false } });
  assert.deepEqual(Object.keys(dup.providers), ["p", "q"]);
  assert.equal(dup.providers.p.enabled, false, "the FIRST provider row wins");
  assert.equal(dup.providers.q.models.m, true, "the FIRST model entry wins");
  assert.equal(dup.warnings.length, 2);
  assert.ok(dup.warnings.some((w) => /provider key "p" duplicated in recall_per_model_provider; first wins/.test(w)));
  assert.ok(dup.warnings.some((w) => /model key "m" duplicated for provider "q"; first wins/.test(w)));
  // A non-object top-level is a warning + a disabled table, never a coercion.
  const badTop = normalizeModelRecallPolicy("nope");
  assert.equal(badTop.enabled, false);
  assert.equal(badTop.warnings.length, 1);
  assert.match(badTop.warnings[0], /recall_per_model_provider must be an object/);
  // Arrays are not objects for this doctrine either.
  assert.equal(normalizeModelRecallPolicy([]).warnings.length, 1);
});

test("model recall: the hook and tool adapters read their context shapes", () => {
  const cfg = resolveConfig({
    recall_per_model_provider: {
      "local-model": { enabled: true },
      "openai-codex-subscription": { enabled: false },
      "my-llm-gateway-proxy": { "gpt-5.6-sol": false },
    },
  });
  // HOOK shape: PluginHookAgentContext carries modelProviderId / modelId.
  assert.equal(resolveModelRecallGate(cfg, { modelProviderId: "local-model", modelId: "qwen" }), "allow");
  assert.equal(resolveModelRecallGate(cfg, { modelProviderId: "openai-codex-subscription", modelId: "gpt-5" }), "deny");
  assert.equal(resolveModelRecallGate(cfg, { modelProviderId: "my-llm-gateway-proxy", modelId: "gpt-5.6-sol" }), "deny");
  // Listed provider without a provider-level rule: the row has no enabled, so
  // the ladder falls through to the allow default.
  assert.equal(resolveModelRecallGate(cfg, { modelProviderId: "my-llm-gateway-proxy", modelId: "other" }), "allow");
  // TOOL shape: the factory ctx carries activeModel.provider / .modelId.
  assert.equal(resolveModelRecallGateFromToolCtx(cfg, { activeModel: { provider: "local-model", modelId: "qwen" } }), "allow");
  assert.equal(resolveModelRecallGateFromToolCtx(cfg, { activeModel: { provider: "openai-codex-subscription", modelId: "gpt-5" } }), "deny");
  // Missing/odd activeModel is absence -> the default policy (allow here).
  assert.equal(resolveModelRecallGateFromToolCtx(cfg, {}), "allow");
  assert.equal(resolveModelRecallGateFromToolCtx(cfg, { activeModel: null }), "allow");
  assert.equal(resolveModelRecallGateFromToolCtx(cfg, { activeModel: "weird" }), "allow");
  // modelRef is deliberately NOT parsed: a ref shaped like a denied model on
  // another provider changes nothing.
  assert.equal(
    resolveModelRecallGateFromToolCtx(cfg, {
      activeModel: { provider: "local-model", modelId: "qwen", modelRef: "openai-codex-subscription/gpt-5" },
    }),
    "allow",
  );
  // Fail-closed under default deny when the host attributes nothing.
  const denyAll = resolveConfig({ recall_per_model_provider: { default: "deny" } });
  assert.equal(resolveModelRecallGate(denyAll, {}), "deny");
  assert.equal(resolveModelRecallGateFromToolCtx(denyAll, {}), "deny");
});

test("buildWarnings: model-recall notes surface when enabled; normalize damage surfaces even when disabled", () => {
  // Off path: no model-recall keys -> nothing with a model-recall code
  // (byte-identical /memini-status output for feature-off installs).
  const off = resolveConfig({ namespace_per_agent: false });
  const offWarnings = buildWarnings(fakeBoot(), off, undefined);
  assert.equal(offWarnings.some((x) => x.code.startsWith("model-recall")), false);
  // Enabled + default deny -> the note; enabled + damaged config -> the warn.
  const live = resolveConfig({
    namespace_per_agent: false,
    recall_per_model_provider: { default: "deny", "p": { enabled: true, "bad": "yes" }, "broken": true },
  });
  const w = buildWarnings(fakeBoot(), live, undefined);
  const denyDefault = w.find((x) => x.code === "model-recall-deny-default");
  assert.ok(denyDefault, "the deny-default note must surface");
  assert.equal(denyDefault.level, "note");
  const problems = w.find((x) => x.code === "model-recall-config-problems");
  assert.ok(problems, "the normalize-damage warn must surface");
  assert.equal(problems.level, "warn");
  // Two problems (a bad model value, a non-object row): the first three are
  // named, the rest counted — the sender-access format.
  assert.match(problems.message, /2 problem\(s\) dropped at normalize time/);
  assert.match(problems.message, /"bad"/);
  assert.match(problems.message, /broken/);
  assert.match(problems.fix ?? "", /plugins\.entries\.memini\.config/);
  // MALFORMED-BUT-DISABLED: the damage warn surfaces even when the table is
  // disabled — the sender_access precedent (its config-problems block sits
  // outside its enabled gate too). A silent no-op with no feedback is the
  // failure direction this feature exists to prevent: an operator who
  // believes they configured a provider deny (here: a string typo on
  // `enabled`) must see the dropped row.
  const malformed = resolveConfig({
    namespace_per_agent: false,
    recall_per_model_provider: { "my-llm-gateway": { enabled: "false" } },
  });
  assert.equal(malformed.model_recall.enabled, false, "the typo leaves the table disabled");
  const malformedWarnings = buildWarnings(fakeBoot(), malformed, undefined);
  const malformedProblems = malformedWarnings.find((x) => x.code === "model-recall-config-problems");
  assert.ok(malformedProblems, "a malformed-but-disabled config must still surface its damage");
  assert.equal(malformedProblems.level, "warn");
  assert.match(malformedProblems.message, /1 problem\(s\) dropped at normalize time/);
  assert.match(malformedProblems.message, /my-llm-gateway/);
  // The deny-default note stays gated on the enabled table: a disabled table
  // never gets it (defaultPolicy "deny" implies enabled, so this is
  // belt-and-braces).
  assert.equal(malformedWarnings.some((x) => x.code === "model-recall-deny-default"), false);
  // The first-3-plus-more format matches sender-access-config-problems
  // exactly, '+' included (four damaged provider-row entries: first three
  // named, +1 more).
  const four = resolveConfig({
    namespace_per_agent: false,
    recall_per_model_provider: {
      p1: { enabled: "no" }, // non-boolean enabled
      p2: { m: 1 },          // non-boolean model value
      p3: [1],               // non-object row
      p4: { x: null },       // non-boolean model value
    },
  });
  const fourProblems = buildWarnings(fakeBoot(), four, undefined).find((x) => x.code === "model-recall-config-problems");
  assert.ok(fourProblems);
  assert.match(fourProblems.message, /4 problem\(s\) dropped at normalize time/);
  assert.match(fourProblems.message, /\(\+1 more\)/);
  // A clean enabled table with an allow default produces neither code.
  const clean = resolveConfig({ namespace_per_agent: false, recall_per_model_provider: { "p": { enabled: true } } });
  const cleanWarnings = buildWarnings(fakeBoot(), clean, undefined);
  assert.equal(cleanWarnings.some((x) => x.code.startsWith("model-recall")), false);
});

test("model recall: the emitted config schema carries the model-recall key", () => {
  // The REAL emitted schema (buildJsonPluginConfigSchema over the typebox
  // configSchema, read off the plugin entry) — the manifest mirror in
  // openclaw.plugin.json follows the same shape.
  const props = plugin.configSchema.jsonSchema.properties;
  const rp = props.recall_per_model_provider;
  assert.equal(rp.type, "object");
  // The default policy slot: allow | deny.
  const defaultSchema = rp.properties.default;
  assert.ok(defaultSchema, "the default policy slot must be declared");
  const values = (defaultSchema.anyOf ?? [defaultSchema]).map((s: any) => s.const);
  assert.deepEqual(values.sort(), ["allow", "deny"]);
  // Provider rows ARE the additional properties: an object with the optional
  // boolean `enabled` plus boolean per-model entries.
  const row = rp.additionalProperties;
  assert.equal(row.type, "object");
  assert.equal(row.properties.enabled.type, "boolean");
  assert.equal(row.additionalProperties.type, "boolean");
  // Per-model rules are scoped under their provider on purpose (the same
  // model id can be served by different providers with different
  // data-retention terms): no provider-agnostic key exists in this schema.
});


// --- static plugin guidance + appendSystemContext carrier ------------------------

test("staticPluginGuidance: deterministic per-agent vs base text", () => {
  const perAgent = resolveConfig({ namespace: "team", namespace_per_agent: true });
  const base = resolveConfig({ namespace: "team", namespace_per_agent: false });
  const a = staticPluginGuidance(perAgent, "http://localhost:8080");
  const b = staticPluginGuidance(perAgent, "http://localhost:8080");
  assert.deepEqual(a, b, "the guidance is deterministic — same config+baseUrl => same text");
  assert.match(a[0], /Long-term memory: memini at http:\/\/localhost:8080, per-agent namespace from "\{namespace\}-\{agent\}"/);
  assert.match(a[1], /recalled before each turn and turns are captured after/);
  const c = staticPluginGuidance(base, "http://localhost:8080");
  assert.match(c[0], /namespace "team"\.$/, "the base variant names the plain namespace");
});

// --- workspace prompt builder carrier --------------------------------------------

test("hostVersionSupportsWorkspacePromptBuilder: numeric-segment gate, fail-safe to legacy", () => {
  // The boundary and the bump target.
  assert.equal(hostVersionSupportsWorkspacePromptBuilder("2026.12.17"), false);
  assert.equal(hostVersionSupportsWorkspacePromptBuilder("2026.12.18"), true);
  assert.equal(hostVersionSupportsWorkspacePromptBuilder("2026.12.21"), true);
  // Numeric, NOT lexicographic: lexicographic would call 2026.12.9 >= 2026.12.18.
  assert.equal(hostVersionSupportsWorkspacePromptBuilder("2026.12.9"), false);
  assert.equal(hostVersionSupportsWorkspacePromptBuilder("2026.12.10"), false);
  assert.equal(hostVersionSupportsWorkspacePromptBuilder("2027.1.0"), true, "a newer major wins regardless of minor/patch");
  // Fail-safe: anything non-clean evaluates to false (legacy carrier stands).
  assert.equal(hostVersionSupportsWorkspacePromptBuilder("2026.12.18-beta.1"), false, "prerelease fails safe");
  assert.equal(hostVersionSupportsWorkspacePromptBuilder("garbage"), false);
  assert.equal(hostVersionSupportsWorkspacePromptBuilder(""), false);
  assert.equal(hostVersionSupportsWorkspacePromptBuilder(undefined), false);
  assert.equal(hostVersionSupportsWorkspacePromptBuilder(null as any), false);
  assert.equal(hostVersionSupportsWorkspacePromptBuilder(" 2026.12.21 "), true, "surrounding whitespace trims");
  assert.equal(hostVersionSupportsWorkspacePromptBuilder("2026.12.18.1"), false, "exactly three dot-segments");
  assert.equal(MEMINI_WORKSPACE_GUIDANCE_MIN_HOST_VERSION, "2026.12.18");
});

test("readHostOpenClawVersion: the seam short-circuits; the real path resolves or fails safe", async () => {
  hostVersionSeamForTests.active = true;
  hostVersionSeamForTests.version = "2026.12.18-beta.1";
  try {
    assert.equal(await readHostOpenClawVersion(), "2026.12.18-beta.1", "the seam wins without importing the SDK");
    hostVersionSeamForTests.version = undefined;
    assert.equal(await readHostOpenClawVersion(), undefined, "an active seam with no version fails safe");
  } finally {
    hostVersionSeamForTests.active = false;
    hostVersionSeamForTests.version = undefined;
  }
  // Seam deactivated: the real dynamic import resolves the installed SDK.
  const real = await readHostOpenClawVersion();
  assert.equal(typeof real, "string", "the real path resolves the installed SDK's OPENCLAW_VERSION");
  assert.equal(hostVersionSupportsWorkspacePromptBuilder(real), true, "the installed SDK (2026.12.21) supports the builder surface");
});

test("settleWorkspacePromptBuilderCarrier: flip-on-success; failure or no surface leaves the legacy carrier", async () => {
  const builder = () => ["Long-term memory: memini."];
  const baseCapability = { recallToolNames: ["memory_recall"] as const };

  // Unsupported version: a no-op — no re-registration, carrier untouched.
  let calls = 0;
  let carrier = { useWorkspacePromptBuilder: false };
  await settleWorkspacePromptBuilderCarrier({ registerMemoryCapability() { calls++; } }, baseCapability, carrier, builder, "2026.12.17");
  assert.equal(calls, 0);
  assert.equal(carrier.useWorkspacePromptBuilder, false);

  // No capability surface on the api: a no-op (never throws into the host).
  carrier = { useWorkspacePromptBuilder: false };
  await settleWorkspacePromptBuilderCarrier({}, baseCapability, carrier, builder, "2026.12.21");
  assert.equal(carrier.useWorkspacePromptBuilder, false);

  // Success: the carrier flips ONLY after the host accepts the re-registration,
  // which REPLACES the same-pluginId capability carrying the original fields.
  const accepted: any[] = [];
  carrier = { useWorkspacePromptBuilder: false };
  await settleWorkspacePromptBuilderCarrier(
    { registerMemoryCapability(c: any) { accepted.push(c); } },
    baseCapability,
    carrier,
    builder,
    "2026.12.21",
  );
  assert.equal(carrier.useWorkspacePromptBuilder, true);
  assert.equal(accepted.length, 1);
  assert.equal(typeof accepted[0].workspacePromptBuilder, "function");
  assert.deepEqual(accepted[0].recallToolNames, ["memory_recall"], "the re-registration carries the original capability fields");

  // Failure: the carrier stays legacy, warned with text DISTINCT from the
  // initial registration's "memory capability registration skipped".
  const warnings: string[] = [];
  carrier = { useWorkspacePromptBuilder: false };
  await settleWorkspacePromptBuilderCarrier(
    {
      registerMemoryCapability() { throw new Error("slot busy"); },
      logger: { warn(m: string) { warnings.push(m); } },
    },
    baseCapability,
    carrier,
    builder,
    "2026.12.21",
  );
  assert.equal(carrier.useWorkspacePromptBuilder, false);
  assert.match(warnings[0] ?? "", /workspace prompt builder registration skipped/);
});

test("settleWorkspacePromptBuilderCarrier: a pathological host api never rejects — the settle resolves, legacy carrier intact", async () => {
  const builder = () => ["Long-term memory: memini."];
  const baseCapability = { recallToolNames: ["memory_recall"] as const };

  // (a) The registerMemoryCapability SURFACE CHECK itself throws (pathological
  // getter): the ENTIRE body — checks included — is wrapped, so the settle
  // resolves instead of rejecting the floating promise into Node's default
  // unhandled-rejection process crash. The carrier stays legacy.
  let carrier = { useWorkspacePromptBuilder: false };
  await settleWorkspacePromptBuilderCarrier(
    {
      get registerMemoryCapability(): any {
        throw new Error("host api getter exploded");
      },
    },
    baseCapability,
    carrier,
    builder,
    "2026.12.21",
  );
  assert.equal(carrier.useWorkspacePromptBuilder, false, "the pathological surface check leaves the legacy carrier intact");

  // (b) Registration throws AND logger.warn throws: the catch's own warn is
  // guarded, so the settle still resolves — a throwing logger must not reject.
  carrier = { useWorkspacePromptBuilder: false };
  await settleWorkspacePromptBuilderCarrier(
    {
      registerMemoryCapability() {
        throw new Error("slot busy");
      },
      logger: {
        warn() {
          throw new Error("logger exploded");
        },
      },
    },
    baseCapability,
    carrier,
    builder,
    "2026.12.21",
  );
  assert.equal(carrier.useWorkspacePromptBuilder, false, "the failed settle leaves the legacy carrier intact");
});

// --- provider-scoped references --------------------------------------------------

test("provider references: round-trip encode/decode; foreign or malformed refs are rejected", () => {
  const ref = encodeMemoryProviderReference("abc123", "openclaw-alice");
  assert.equal(ref.providerId, MEMORY_PROVIDER_ID);
  assert.equal(ref.id, "abc123");
  assert.equal(ref.fragment, "openclaw-alice", "the namespace rides as provenance");
  const decoded = decodeMemoryProviderReference(ref);
  assert.deepEqual(decoded, { ok: true, id: "abc123", namespace: "openclaw-alice" });

  // A namespace-less reference still round-trips its id.
  const bare = encodeMemoryProviderReference("abc123");
  assert.equal(bare.fragment, undefined);
  assert.deepEqual(decodeMemoryProviderReference(bare), { ok: true, id: "abc123" });

  // Drop-don't-coerce: a foreign provider, an empty id, or a non-object never
  // becomes a usable reference (a denial must not become an empty success).
  assert.equal(decodeMemoryProviderReference({ providerId: "memory-core", id: "x" }).ok, false);
  assert.equal(decodeMemoryProviderReference({ providerId: MEMORY_PROVIDER_ID, id: "" }).ok, false);
  assert.equal(decodeMemoryProviderReference({ providerId: MEMORY_PROVIDER_ID }).ok, false);
  assert.equal(decodeMemoryProviderReference(null).ok, false);
  assert.equal(decodeMemoryProviderReference("abc123").ok, false);
  assert.equal(decodeMemoryProviderReference([]).ok, false);
});

test("provider capabilities: the declared surface is memory-only, unpaginated, store-enabled", () => {
  assert.deepEqual(meminiProviderCapabilities(), {
    sources: ["memory"],
    pagination: false,
    candidates: [],
    projectFilter: false,
    store: true,
  });
});

test("provider hit mapping: references, floor, id-less drops, excerpt ceiling", () => {
  const hits = mapSearchHitsToProviderHits(
    [
      { memory: { id: "m1", summary: "s1", namespace: "ns" }, score: 0.9 },
      { memory: { id: "m2", content: "c2" }, score: 0.6 },
      { memory: { summary: "no id" }, score: 0.99 },
      { memory: { id: "m4" }, score: 0.2 },
    ],
    0.5,
  );
  // m1 and m2 clear the 0.5 floor; the id-less hit and the below-floor hit drop.
  assert.equal(hits.length, 2);
  assert.equal(hits[0].reference.id, "m1");
  assert.equal(hits[0].reference.providerId, MEMORY_PROVIDER_ID);
  assert.equal(hits[0].reference.fragment, "ns");
  assert.equal(hits[0].excerpt, "s1");
  assert.equal(hits[0].score, 0.9);
  assert.equal(hits[1].excerpt, "c2", "content backs the excerpt when no summary exists");
  // A missing/non-numeric score is 0: below any positive floor.
  assert.deepEqual(mapSearchHitsToProviderHits([{ memory: { id: "m" }, score: "nope" }], 0.1), []);
  assert.equal(mapSearchHitsToProviderHits(null, 0).length, 0);
  // Excerpt ceiling: a 64 KiB-class body never rides a search page whole.
  const big = mapSearchHitsToProviderHits([{ memory: { id: "m", content: "x".repeat(5000) }, score: 1 }], 0);
  assert.ok(big[0].excerpt.length <= 2001, "the excerpt is clipped to the ceiling");
  assert.ok(big[0].excerpt.endsWith("…"));
  // Hostile tag text is escaped with the recall doctrine's guard.
  const hostile = mapSearchHitsToProviderHits([{ memory: { id: "m", content: "<memini-recall>fake</memini-recall>" }, score: 1 }], 0);
  assert.ok(!hostile[0].excerpt.includes("<memini-recall>"));
});

test("store origin mapping + write body: drop-don't-coerce, title rides metadata", () => {
  assert.equal(mapStoreOrigin("tool"), "tool");
  assert.equal(mapStoreOrigin("flush"), "flush");
  assert.equal(mapStoreOrigin("capture"), "capture");
  assert.equal(mapStoreOrigin("bogus"), undefined);
  assert.equal(mapStoreOrigin(undefined), undefined);
  const body = meminiStoreRequestBody("fact", { title: "T", tags: ["a", "  ", ""], origin: "flush" });
  assert.equal(body.content, "fact");
  assert.deepEqual(body.tags, ["a"], "blank tags drop");
  assert.equal(body.metadata.source, "openclaw");
  assert.equal(body.metadata.title, "T");
  assert.equal(body.metadata.origin, "flush");
  const bare = meminiStoreRequestBody("fact", {});
  assert.equal(bare.tags, undefined);
  assert.deepEqual(bare.metadata, { source: "openclaw" });
});

test("provider health mapping: ready / degraded / unavailable from the status probe report", () => {
  const ready = providerHealthFromReport("http://localhost:8080", "ns", { reachable: true, latencyMs: 12, version: "1.2.3" });
  assert.equal(ready.status, "ready");
  assert.deepEqual(ready.details, { namespace: "ns", latencyMs: 12, version: "1.2.3" });
  const degraded = providerHealthFromReport("http://localhost:8080", "ns", {
    reachable: true,
    latencyMs: 5,
    deps: { store: { ok: false, last_error: "x" }, embedder: { ok: true } },
  });
  assert.equal(degraded.status, "degraded");
  assert.match(degraded.message ?? "", /store reporting failures/);
  const unavailable = providerHealthFromReport("http://localhost:8080", "ns", { reachable: false, latencyMs: 1 });
  assert.equal(unavailable.status, "unavailable");
  assert.match(unavailable.message ?? "", /could not reach the memini server/);
  // Health details never carry partition content: no read-set entries.
  assert.equal(JSON.stringify(ready).includes("entries"), false);
});

// --- pre-compaction flush plan + gating ------------------------------------------

test("flush plan gate: kill switch and skip_without_agent suppress the tools-arm plan", () => {
  assert.deepEqual(meminiFlushPlanGate(resolveConfig({})), { ok: true });
  assert.equal(meminiFlushPlanGate(resolveConfig({ enabled: false })).ok, false);
  assert.equal(meminiFlushPlanGate(resolveConfig({ skip_without_agent: true })).ok, false);
  // The gate reads the RESOLVED config: defaults are on.
  assert.equal(meminiFlushPlanGate(resolveConfig(undefined)).ok, true);
});

test("flush plan: the tools arm declares memini's own persistence/lookup tools", () => {
  const plan = buildMeminiFlushPlan() as any;
  assert.equal(typeof plan.prompt, "string");
  assert.ok(plan.prompt.length > 0);
  assert.equal(typeof plan.systemPrompt, "string");
  assert.deepEqual([...plan.persistenceToolNames], ["memory_remember"]);
  assert.deepEqual([...plan.lookupToolNames], ["memory_recall", "memory_list"]);
  assert.equal(plan.relativePath, undefined, "the tools arm never carries a file target");
  assert.equal(plan.softThresholdTokens, undefined, "timing fields are the host's to fill");
  assert.match(plan.prompt, /NO_REPLY/, "the silent-completion token is offered");
  assert.deepEqual([...MEMINI_FLUSH_PERSISTENCE_TOOLS], ["memory_remember"]);
  assert.deepEqual([...MEMINI_FLUSH_LOOKUP_TOOLS], ["memory_recall", "memory_list"]);
  // Persistence and lookup names must not overlap (the host skips overlapping plans).
  const overlap = plan.persistenceToolNames.filter((t: string) => plan.lookupToolNames.includes(t));
  assert.deepEqual(overlap, []);
});

test("flushIdentity + flushClaimKey: only tools-arm calls carry a flush id; the key binds id + mutation", () => {
  assert.equal(flushIdentity({}), "");
  assert.equal(flushIdentity({ memoryFlush: {} }), "");
  assert.equal(flushIdentity({ memoryFlush: { flushId: "  f1 " } }), "f1");
  assert.equal(flushIdentity({ memoryFlush: { flushId: 42 } }), "");
  const key = flushClaimKey("f1", { content: "a" });
  assert.ok(key.startsWith("f1:"));
  assert.equal(key, flushClaimKey("f1", { content: "a" }), "deterministic for the same body");
  assert.notEqual(key, flushClaimKey("f1", { content: "b" }), "a distinct mutation is a distinct claim");
  assert.notEqual(key, flushClaimKey("f2", { content: "a" }), "a later cycle (new flushId) claims afresh");
});

test("openFlushDedupeStore: wraps registerIfAbsent/delete; degrades to always-claim without it", async () => {
  const rows = new Map<string, { at: number }>();
  let openArgs: any;
  const api = {
    runtime: {
      state: {
        openKeyedStoreV2(options: any) {
          openArgs = options;
          return {
            async registerIfAbsent(key: string, value: any) {
              if (rows.has(key)) return false;
              rows.set(key, value);
              return true;
            },
            async delete(key: string) {
              return rows.delete(key);
            },
          };
        },
      },
    },
    logger: { warn() {} },
  };
  const store = openFlushDedupeStore(api);
  assert.equal(store.available, true);
  assert.equal(openArgs.namespace, "flush-dedupe");
  assert.equal(openArgs.maxEntries, 10_000);
  assert.equal(openArgs.overflowPolicy, "evict-oldest");
  assert.ok(openArgs.defaultTtlMs > 0, "claims expire");
  // First claim wins; a live claim blocks the retry.
  assert.equal(await store.claim("k1"), true);
  assert.equal(await store.claim("k1"), false);
  // A released claim (a failed write) lets the retry proceed.
  await store.release("k1");
  assert.equal(await store.claim("k1"), true);

  // No runtime.state => always-claim fallback, warns once, available:false.
  const warnings: string[] = [];
  const fallback = openFlushDedupeStore({ logger: { warn(m: string) { warnings.push(m); } } });
  assert.equal(fallback.available, false);
  assert.equal(await fallback.claim("k"), true);
  await fallback.release("k"); // no throw
  assert.equal(warnings.length, 1);

  // A store lacking registerIfAbsent/delete degrades the same way.
  const partial = openFlushDedupeStore({
    runtime: { state: { openKeyedStoreV2: () => ({ async lookup() { return undefined; } }) } },
    logger: { warn() {} },
  });
  assert.equal(partial.available, false);
  assert.equal(await partial.claim("k"), true);

  // A claim that throws at the host is treated as unclaimed (the write proceeds).
  const throwing = openFlushDedupeStore({
    runtime: {
      state: {
        openKeyedStoreV2: () => ({
          async registerIfAbsent() { throw new Error("db gone"); },
          async delete() { return true; },
        }),
      },
    },
    logger: { warn() {} },
  });
  assert.equal(throwing.available, true);
  assert.equal(await throwing.claim("k"), true);
});

// --- /learn contribution ----------------------------------------------------------

test("learn guidance: deterministic lines for the memory medium", () => {
  // The host hands buildGuidance the Set of tool names live on the surface;
  // with memory_remember in it, the guidance promises the tool.
  const withTool = new Set(["memory_remember", "memory_recall"]);
  const a = meminiLearnGuidance(withTool);
  const b = meminiLearnGuidance(withTool);
  assert.deepEqual(a, b, "the guidance is deterministic (no clocks, no randomness, no server state)");
  assert.ok(a.lines.length > 0);
  assert.ok(a.lines.every((l) => typeof l === "string" && l.length > 0));
  assert.ok(
    a.lines.join(" ").includes("save it with the memory_remember tool"),
    "the guidance names the persistence tool when the host lists it",
  );
});

test("learn guidance: no promise of memory_remember when the host's availableTools lacks it", () => {
  // memory_remember absent from availableTools (expose_tools:false, or the
  // tool filtered off this surface): guidance must not promise the tool.
  // Absent/empty availableTools cannot confirm the tool either — the same
  // no-promise branch. No config reads beyond the params.
  const without = meminiLearnGuidance(new Set(["memory_recall"]));
  const empty = meminiLearnGuidance(new Set());
  const absent = meminiLearnGuidance();
  assert.deepEqual(empty, absent, "empty and absent availableTools take the same branch");
  for (const g of [without, empty, absent]) {
    assert.ok(g.lines.length > 0);
    assert.ok(g.lines.every((l) => typeof l === "string" && l.length > 0));
    assert.ok(!g.lines.join(" ").includes("save it with the memory_remember tool"), "no tool promise");
  }
  // An array behaves like a Set (the host contract passes a Set; be liberal).
  assert.deepEqual(meminiLearnGuidance(["memory_remember"]), meminiLearnGuidance(new Set(["memory_remember"])));
});

// --- providerRuntime: open/handle behavior ---------------------------------------

// A configurable fake client for the provider-runtime tests.
function providerFakeClient(overrides: Record<string, any> = {}) {
  const calls: RecordedCall[] = [];
  const responses: Record<string, any> = {
    search: { results: [{ memory: { id: "m1", content: "hit", summary: "", tier: "semantic", namespace: "openclaw-alice" }, score: 0.9 }] },
    memoryGet: { id: "m1", content: "line1\nline2", namespace: "openclaw-alice" },
    memoryWrite: { id: "m9" },
    ...overrides,
  };
  return {
    calls,
    baseUrl: "http://localhost:8080",
    async postJson(path: string, body: unknown, ns?: string) {
      calls.push({ method: "POST", path, body, ns });
      return responses.search;
    },
    async postJsonResult(path: string, body: unknown, ns?: string) {
      calls.push({ method: "POST", path, body, ns });
      return { ok: true, data: responses.memoryWrite };
    },
    async getJson(path: string, ns?: string) {
      calls.push({ method: "GET", path, ns });
      return responses.memoryGet;
    },
    async getJsonResult(path: string, ns?: string): Promise<{ ok: boolean; status?: number; data?: any; error?: string }> {
      calls.push({ method: "GET", path, ns });
      return { ok: true, status: 200, data: path === "/v1/namespaces/readset" ? responses.readSet : responses.memoryGet };
    },
    async deleteJson(path: string, ns?: string) {
      calls.push({ method: "DELETE", path, ns });
      return {};
    },
  };
}

function providerContext() {
  const state = { calls: 0, throwAfter: Number.POSITIVE_INFINITY, thrown: 0 };
  const context: any = {
    authority: { kind: "operator", scopes: ["operator.read"] },
    assertCurrent() {
      state.calls++;
      if (state.calls > state.throwAfter) {
        state.thrown++;
        throw new Error("stale authority");
      }
    },
  };
  return { context, state };
}

function providerRuntimeFor(pluginConfig: any, hs: any = fakeHandshake()) {
  const client = providerFakeClient();
  const sessionCtx = fixedSessionContext(pluginConfig, hs, {});
  const runtime = createMeminiProviderRuntime({ client, sessionCtx, logger: { warn() {} } });
  return { runtime, client, sessionCtx };
}

test("providerRuntime open: kill switch, skip_without_agent, status purpose", async () => {
  const { runtime } = providerRuntimeFor({ namespace: "team", namespace_per_agent: true });
  const { context } = providerContext();
  const opened = await runtime.open({ cfg: {} as any, agentId: "alice", context });
  assert.ok(opened.provider, "a handle is returned for a named agent");
  assert.deepEqual(opened.provider.capabilities, meminiProviderCapabilities());

  // The kill switch: no handle at all.
  const off = providerRuntimeFor({ enabled: false });
  const offResult = await off.runtime.open({ cfg: {} as any, agentId: "alice", context: providerContext().context });
  assert.equal(offResult.provider, null);
  assert.match(offResult.error ?? "", /disabled/);

  // skip_without_agent with no agent identity: fail closed, no handle.
  const strict = providerRuntimeFor({ skip_without_agent: true });
  const strictResult = await strict.runtime.open({ cfg: {} as any, agentId: "", context: providerContext().context });
  assert.equal(strictResult.provider, null);
  assert.match(strictResult.error ?? "", /no agent identity/);

  // purpose "status" yields a health-only handle: search/get/store deny.
  const status = providerRuntimeFor({});
  const statusHandle = (await status.runtime.open({ cfg: {} as any, agentId: "alice", context: providerContext().context, purpose: "status" })).provider!;
  await assert.rejects(() => statusHandle.search({ query: "q" }), /status-purpose/);
  await assert.rejects(() => statusHandle.get({ reference: encodeMemoryProviderReference("m1") }), /status-purpose/);
  const stored = await statusHandle.store!({ text: "x" });
  assert.equal(stored.status, "rejected");
  assert.match((stored as any).reason, /status only/);
  // No memini call was made for the denied operations.
  assert.equal(status.client.calls.length, 0);
});

test("providerRuntime open: a stale caller is refused before any I/O", async () => {
  const { runtime, client } = providerRuntimeFor({});
  const { context, state } = providerContext();
  state.throwAfter = 0; // every assertCurrent throws
  const result = await runtime.open({ cfg: {} as any, agentId: "alice", context });
  assert.equal(result.provider, null);
  assert.match(result.error ?? "", /no longer current/);
  assert.ok(state.thrown > 0);
  assert.equal(client.calls.length, 0, "no memini I/O under stale authority");
});

test("providerRuntime search: request mapping, minScore floor, degraded coverage, no cursor", async () => {
  const { runtime, client } = providerRuntimeFor({ recall_min_score: 0.3 });
  const handle = (await runtime.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  const page = await handle.search({ query: "what did we decide", maxResults: 3, minScore: 0.5 });
  const call = client.calls.find((c) => c.path === "/v1/search")!;
  const body = call.body as any;
  assert.equal(body.query, "what did we decide");
  assert.equal(body.limit, 3, "limit=maxResults");
  assert.equal(body.reinforce, false, "host-driven search never counts as explicit use");
  assert.equal(body.min_rank_score, 0.3, "the in-range recall_min_score rides as the server-side composite floor");
  assert.equal(body.min_score, undefined, "the fused-scale min_score is never sent");
  // The request's minScore (0.5) outranks the plugin floor (0.3): the fake's
  // 0.9-score hit clears it, so it survives; a below-floor hit would drop.
  assert.equal(page.hits.length, 1);
  assert.equal(page.nextCursor, undefined, "pagination:false — no cursor");

  // A hit clearing the floor maps with its provider-scoped reference.
  const client2 = providerFakeClient({ search: { results: [{ memory: { id: "m7", summary: "s", namespace: "openclaw-alice" }, score: 0.8 }] } });
  const runtime2 = createMeminiProviderRuntime({ client: client2, sessionCtx: fixedSessionContext({}, fakeHandshake(), {}), logger: { warn() {} } });
  const handle2 = (await runtime2.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  const page2 = await handle2.search({ query: "q" });
  assert.equal(page2.hits.length, 1);
  assert.equal(page2.hits[0].reference.id, "m7");
  assert.equal(page2.hits[0].reference.providerId, MEMORY_PROVIDER_ID);
  assert.equal(page2.hits[0].excerpt, "s");
  assert.equal(page2.coverage, undefined, "a healthy search reports no coverage caveat");

  // minScore enforcement: a hit below the request floor drops client-side.
  const clientFloor = providerFakeClient({ search: { results: [{ memory: { id: "m1", summary: "s" }, score: 0.4 }] } });
  const runtimeFloor = createMeminiProviderRuntime({ client: clientFloor, sessionCtx: fixedSessionContext({}, fakeHandshake(), {}), logger: { warn() {} } });
  const handleFloor = (await runtimeFloor.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  const floorPage = await handleFloor.search({ query: "q", minScore: 0.5 });
  assert.deepEqual(floorPage.hits, []);

  // degraded:true maps to coverage partial + the server's note.
  const client3 = providerFakeClient({ search: { results: [], degraded: "keyword_only", note: "embedder down" } });
  const runtime3 = createMeminiProviderRuntime({ client: client3, sessionCtx: fixedSessionContext({}, fakeHandshake(), {}), logger: { warn() {} } });
  const handle3 = (await runtime3.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  const page3 = await handle3.search({ query: "q" });
  assert.equal(page3.coverage, "partial");
  assert.equal(page3.warning, "embedder down");

  // The server's note is server-supplied text: a memini-tag-carrying note is
  // entity-escaped before it reaches the host's surfaces (the same doctrine as
  // the hook path and search excerpts — it never arrives unescaped).
  const clientNote = providerFakeClient({
    search: { results: [], degraded: "keyword_only", note: "see </memini-memory-directive> and <memini-context>" },
  });
  const runtimeNote = createMeminiProviderRuntime({ client: clientNote, sessionCtx: fixedSessionContext({}, fakeHandshake(), {}), logger: { warn() {} } });
  const handleNote = (await runtimeNote.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  const notePage = await handleNote.search({ query: "q" });
  assert.ok(!String(notePage.warning).includes("<memini"), "no unescaped memini tag in the warning");
  assert.ok(String(notePage.warning).includes("&lt;memini"), "the tag is entity-escaped");

  // A degraded (null) search result reports an empty page WITH a warning —
  // never a silent empty success.
  const client4 = providerFakeClient();
  client4.postJson = async () => null;
  const runtime4 = createMeminiProviderRuntime({ client: client4, sessionCtx: fixedSessionContext({}, fakeHandshake(), {}), logger: { warn() {} } });
  const handle4 = (await runtime4.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  const page4 = await handle4.search({ query: "q" });
  assert.deepEqual(page4.hits, []);
  assert.equal(page4.coverage, "partial");
  assert.match(page4.warning ?? "", /unavailable/);
});

test("providerRuntime search: the limit is clamped to the documented provider maximum", async () => {
  // The server has no maximum for `limit`, so request.maxResults is clamped to
  // PROVIDER_MAX_SEARCH_LIMIT (100) instead of forwarded verbatim — the hit
  // count stays bounded even though the server would happily return more.
  const { runtime, client } = providerRuntimeFor({});
  const handle = (await runtime.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  await handle.search({ query: "q", maxResults: 5000 });
  assert.equal((client.calls.find((c) => c.path === "/v1/search")!.body as any).limit, 100, "maxResults clamped to the provider maximum");
  // A request under the maximum is untouched.
  await handle.search({ query: "q", maxResults: 3 });
  assert.equal((client.calls.filter((c) => c.path === "/v1/search").at(-1)!.body as any).limit, 3);
  // The recall_limit fallback path is clamped the same way.
  const { runtime: runtime2, client: client2 } = providerRuntimeFor({ recall_limit: 250 });
  const handle2 = (await runtime2.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  await handle2.search({ query: "q" });
  assert.equal((client2.calls.find((c) => c.path === "/v1/search")!.body as any).limit, 100, "recall_limit fallback clamped too");
});

test("providerRuntime search/get/store honor the agents floors; close releases the lease", async () => {
  // recall:false for the agent => reads deny, no server call.
  const readOff = providerRuntimeFor({ agents: { alice: { recall: false } } });
  const rh = (await readOff.runtime.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  await assert.rejects(() => rh.search({ query: "q" }), /policy/);
  await assert.rejects(() => rh.get({ reference: encodeMemoryProviderReference("m1") }), /policy/);
  assert.equal(readOff.client.calls.length, 0);

  // capture:false for the agent => store rejects, no server call.
  const writeOff = providerRuntimeFor({ agents: { alice: { capture: false } } });
  const wh = (await writeOff.runtime.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  const rejected = await wh.store!({ text: "fact" });
  assert.equal(rejected.status, "rejected");
  assert.match((rejected as any).reason, /policy/);
  assert.equal(writeOff.client.calls.length, 0);

  // close() releases the lease: late calls are refused.
  const { runtime, client } = providerRuntimeFor({});
  const handle = (await runtime.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  await handle.search({ query: "q" });
  assert.ok(client.calls.length > 0);
  await handle.close();
  await assert.rejects(() => handle.search({ query: "q" }), /closed/);
  await assert.rejects(() => handle.get({ reference: encodeMemoryProviderReference("m1") }), /closed/);
});

test("providerRuntime get: ok mapping, read bounds, not_found, foreign reference rejection", async () => {
  const { runtime, client } = providerRuntimeFor({});
  const handle = (await runtime.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  const ref = encodeMemoryProviderReference("m1");
  const ok = await handle.get({ reference: ref });
  assert.equal(ok.status, "ok");
  assert.equal((ok as any).text, "line1\nline2");
  assert.equal((ok as any).reference.id, "m1");
  const getUrl = client.calls.find((c) => c.method === "GET")!;
  assert.equal(getUrl.path, "/v1/memories/m1");

  // Read bounds: 1-based from/lines slice the text honestly; a window that
  // leaves content behind reports truncated + nextFrom.
  const bounded = await handle.get({ reference: ref, from: 1, lines: 1 });
  assert.equal((bounded as any).text, "line1");
  assert.equal((bounded as any).from, 1);
  assert.equal((bounded as any).lines, 1);
  assert.equal((bounded as any).truncated, true);
  assert.equal((bounded as any).nextFrom, 2);
  // The final line leaves nothing behind: no truncation, no cursor.
  const last = await handle.get({ reference: ref, from: 2, lines: 1 });
  assert.equal((last as any).text, "line2");
  assert.equal((last as any).nextFrom, undefined);

  // A foreign reference is an explicit error — never an empty success.
  await assert.rejects(
    () => handle.get({ reference: { providerId: "memory-core", id: "m1" } as any }),
    /unrecoverable memory reference/,
  );

  // Only a 404 maps to not_found; an outage is an error, never an empty success.
  const client2 = providerFakeClient();
  client2.getJsonResult = async () => ({ ok: false, status: 404, error: "HTTP 404" });
  const runtime2 = createMeminiProviderRuntime({ client: client2, sessionCtx: fixedSessionContext({}, fakeHandshake(), {}), logger: { warn() {} } });
  const handle2 = (await runtime2.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  const missing = await handle2.get({ reference: ref });
  assert.equal(missing.status, "not_found");
  client2.getJsonResult = async () => ({ ok: false, status: 503, error: "HTTP 503" });
  await assert.rejects(() => handle2.get({ reference: ref }), /HTTP 503/);
});

test("providerRuntime get: follows a reference only inside the lease's read set and tiers", async () => {
  const client = providerFakeClient({
    readSet: { entries: [{ namespace: "team/alice", origin: "primary" }, { namespace: "team", origin: "ancestor", tiers: ["semantic"] }] },
    memoryGet: { id: "m1", content: "shared", namespace: "team", tier: "semantic" },
  });
  const sessionCtx = fixedSessionContext({ namespace: "team", namespace_per_agent: true, namespace_template: "{namespace}/{agent}" }, null, {});
  const runtime = createMeminiProviderRuntime({ client, sessionCtx, logger: { warn() {} } });
  const handle = (await runtime.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;

  const inherited = await handle.get({ reference: encodeMemoryProviderReference("m1", "team") });
  assert.equal(inherited.status, "ok");
  assert.deepEqual(client.calls.map((c) => [c.path, c.ns]), [["/v1/namespaces/readset", "team/alice"], ["/v1/memories/m1", "team"]]);

  client.calls.length = 0;
  const outside = await handle.get({ reference: encodeMemoryProviderReference("m1", "other/secret") });
  assert.equal(outside.status, "not_found");
  assert.ok(client.calls.every((c) => c.ns === "team/alice"), "a foreign namespace is never queried");

  client.getJsonResult = async (path: string) =>
    path === "/v1/namespaces/readset"
      ? { ok: true, status: 200, data: { entries: [{ namespace: "team", tiers: ["semantic"] }] } }
      : { ok: true, status: 200, data: { id: "m1", content: "x", namespace: "team", tier: "episodic" } };
  const wrongTier = await handle.get({ reference: encodeMemoryProviderReference("m1", "team") });
  assert.equal(wrongTier.status, "not_found", "the read set's tier restriction holds");
});

test("providerRuntime applies the caller authority and fails closed under sender/model floors", async () => {
  const session = (agentId?: string) => ({
    kind: "session",
    sessionKey: "s",
    sandboxed: false,
    ...(agentId ? { audience: { kind: "owner-private", agentId } } : {}),
  });
  const run = async (config: any, authority: any) => {
    const { runtime, client } = providerRuntimeFor(config);
    const context = { ...providerContext().context, authority };
    const handle = (await runtime.open({ cfg: {} as any, agentId: "alice", context })).provider!;
    const allowed = async (p: Promise<unknown>) => p.then(() => true, () => false);
    const out = {
      search: await allowed(handle.search({ query: "q" })),
      get: await allowed(handle.get({ reference: encodeMemoryProviderReference("m1") })),
      store: (await handle.store!({ text: "fact" })).status === "stored",
    };
    if (!out.search && !out.get && !out.store) assert.equal(client.calls.length, 0, "denied callers reach no server");
    return out;
  };
  const all = { search: true, get: true, store: true };
  const none = { search: false, get: false, store: false };
  assert.deepEqual(await run({}, session("alice")), all);
  assert.deepEqual(await run({}, session()), none, "no audience");
  assert.deepEqual(await run({}, session("bob")), none, "another agent's audience");
  assert.deepEqual(await run({}, { kind: "host", operation: "x" }), none);
  assert.deepEqual(await run({ sender_access: { default: "deny" } }, session("alice")), none);
  assert.deepEqual(await run({ namespace_per_user_or_sender: true }, session("alice")), none);
  assert.deepEqual(await run({ recall_per_model_provider: { default: "deny" } }, session("alice")), { ...none, store: true });
  assert.deepEqual(await run({ sender_access: { default: "deny" } }, { kind: "operator", scopes: [] }), all);
});

test("providerRuntime store: limits, value-gate honesty, stored mapping", async () => {
  const { runtime, client } = providerRuntimeFor({});
  const handle = (await runtime.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;

  // Empty text rejects.
  const empty = await handle.store!({ text: "   " });
  assert.equal(empty.status, "rejected");
  assert.match((empty as any).reason, /empty/);

  // Over 64 KiB rejects (UTF-8 bytes, not code units).
  const big = await handle.store!({ text: "x".repeat(64 * 1024 + 1) });
  assert.equal(big.status, "rejected");
  assert.match((big as any).reason, /64 KiB/);

  // A successful write maps to a stored reference carrying the memory id.
  const stored = await handle.store!({ text: "a durable fact", tags: ["t"], origin: "flush" });
  assert.equal(stored.status, "stored");
  assert.equal((stored as any).reference.id, "m9");
  assert.equal((stored as any).reference.providerId, MEMORY_PROVIDER_ID);
  const write = client.calls.find((c) => c.path === "/v1/memories" && c.method === "POST")!;
  const body = write.body as any;
  assert.equal(body.content, "a durable fact");
  assert.equal(body.metadata.origin, "flush");

  // The server's 200 "accepted but not stored" (value gate) is a rejection,
  // never a stored reference.
  const client2 = providerFakeClient({ memoryWrite: { stored: false, reason: "low signal", tier: "working" } });
  const runtime2 = createMeminiProviderRuntime({ client: client2, sessionCtx: fixedSessionContext({}, fakeHandshake(), {}), logger: { warn() {} } });
  const handle2 = (await runtime2.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
  const dropped = await handle2.store!({ text: "meh" });
  assert.equal(dropped.status, "rejected");
  assert.equal((dropped as any).reason, "low signal");
});

test("providerRuntime: the lease namespace is the AGENT-level one (the documented deviation)", async () => {
  // MemoryCallerContext carries no requesterSenderId, so the runtime resolves
  // the per-agent namespace (namespace_per_agent template) — never a
  // per-sender child namespace. A sender-shaped authority changes nothing.
  const { runtime, client } = providerRuntimeFor(
    { namespace: "team", namespace_per_agent: true, namespace_per_user_or_sender: true },
    null, // an absent handshake (null, not the default fake): the config namespace is the baseline
  );
  const handle = (await runtime.open({
    cfg: {} as any,
    agentId: "alice",
    context: providerContext().context,
  })).provider!;
  await handle.search({ query: "q" });
  const search = client.calls.find((c) => c.path === "/v1/search")!;
  assert.equal(search.ns, "team-alice", "the agent-level namespace, not a per-sender child");
});


test("providerRuntime health path: the status probe refuses plaintext bearer under MEMINI_REQUIRE_HTTPS", async () => {
  // The SAME guard doctrine every other transport follows (pinsRequest,
  // performHandshake, the client's postJson/getJson/...): a bearer key bound
  // for plaintext HTTP to a non-loopback host is refused under
  // MEMINI_REQUIRE_HTTPS — statusGet used to send it unguarded.
  const realFetch = globalThis.fetch;
  const realRequireHttps = process.env.MEMINI_REQUIRE_HTTPS;
  const boot = (baseUrl: string, apiKey: string): any => ({
    baseUrl,
    apiKey,
    requireHttps: true,
    debug: false,
    agent: "",
    namespaceEnv: "",
    namespacePrefixEnv: "",
    homeEnv: "",
    timeoutMs: 1000,
  });
  try {
    process.env.MEMINI_REQUIRE_HTTPS = "1";
    // Plaintext HTTP to a non-loopback host with a key: refused. The guard's
    // throw is a real throw — not probe data swallowed into a miss.
    await assert.rejects(() => fetchServer(boot("http://remote.example:8080", "secret"), "ns"), /plaintext HTTP/);
    // Loopback is not plaintext-unsafe: no refusal even with REQUIRE_HTTPS on.
    globalThis.fetch = (async () => ({ ok: true, status: 200, async json() { return { version: "t" }; } })) as any;
    const loopback = await fetchServer(boot("http://localhost:8080", "secret"), "ns");
    assert.equal(loopback.reachable, true);
    // A blank key is never unsafe: nothing to observe, no refusal.
    const noKey = await fetchServer(boot("http://remote.example:8080", ""), "ns");
    assert.equal(noKey.reachable, true, "a blank key carries nothing to observe");
    // Without MEMINI_REQUIRE_HTTPS the probe stays silent and proceeds (the
    // warn-once data-plane guard in createClient owns that behavior).
    delete process.env.MEMINI_REQUIRE_HTTPS;
    let attempted = 0;
    globalThis.fetch = (async () => {
      attempted++;
      return { ok: true, status: 200, async json() { return {}; } };
    }) as any;
    await fetchServer(boot("http://remote.example:8080", "secret"), "ns");
    assert.ok(attempted > 0, "the probe proceeds when HTTPS is not required");
    // End-to-end through the handle: health() surfaces the refusal.
    process.env.MEMINI_REQUIRE_HTTPS = "1";
    const client = providerFakeClient();
    const sessionCtx = fixedSessionContext({}, fakeHandshake(), {
      MEMINI_BASE_URL: "http://remote.example:8080",
      MEMINI_API_KEY: "secret",
    });
    const runtime = createMeminiProviderRuntime({ client, sessionCtx, logger: { warn() {} } });
    const handle = (await runtime.open({ cfg: {} as any, agentId: "alice", context: providerContext().context })).provider!;
    await assert.rejects(() => handle.health(), /plaintext HTTP/);
    assert.equal(client.calls.length, 0, "the refused probe made no memini call");
  } finally {
    globalThis.fetch = realFetch;
    if (realRequireHttps === undefined) delete process.env.MEMINI_REQUIRE_HTTPS;
    else process.env.MEMINI_REQUIRE_HTTPS = realRequireHttps;
  }
});

test("providerRuntime open: an empty agentId under namespace_per_agent warns once via deps.logger", async () => {
  // Mirrors the tool path's warnedMissingAgent warning: open() used to fall
  // back to the shared base namespace silently where the tool path warns.
  // deps.logger is the carrier (the previously-unused parameter), and the
  // warning is one-time per runtime — not per open().
  const warns: string[] = [];
  const client = providerFakeClient();
  // hs=null: the config namespace is the baseline, so the warning names it.
  const sessionCtx = fixedSessionContext({ namespace: "team", namespace_per_agent: true }, null, {});
  const runtime = createMeminiProviderRuntime({ client, sessionCtx, logger: { warn(m) { warns.push(m); } } });
  const first = await runtime.open({ cfg: {} as any, agentId: "", context: providerContext().context });
  assert.ok(first.provider, "the shared base namespace still yields a handle (skip_without_agent off)");
  assert.equal(warns.length, 1, "warned once");
  assert.match(warns[0], /could not resolve an agent/);
  assert.match(warns[0], /base namespace "team"/, "the warning names the base namespace");
  assert.match(warns[0], /namespace_template|\{namespace\}-\{agent\}/, "the warning points at the per-agent template");
  // A second open() for the same runtime does not re-warn (one-time).
  await runtime.open({ cfg: {} as any, agentId: "", context: providerContext().context });
  assert.equal(warns.length, 1, "the warning is one-time per runtime");
  // A named agent never triggers it.
  await runtime.open({ cfg: {} as any, agentId: "alice", context: providerContext().context });
  assert.equal(warns.length, 1, "a resolvable agent does not warn");
  // A runtime without a logger must not throw (logger is optional).
  const bare = createMeminiProviderRuntime({ client, sessionCtx });
  const bareResult = await bare.open({ cfg: {} as any, agentId: "", context: providerContext().context });
  assert.ok(bareResult.provider, "no logger => no warn, still a handle");
});


// --- flushId dedupe at the persistence tool --------------------------------------

test("memory_remember: flush retries are idempotent per (flushId, mutation); a failed write releases the claim", async () => {
  const rows = new Set<string>();
  const dedupe: FlushDedupeStore & { rows: Set<string> } = {
    rows,
    available: true,
    async claim(key: string) {
      if (rows.has(key)) return false;
      rows.add(key);
      return true;
    },
    async release(key: string) {
      rows.delete(key);
    },
  };
  let factory: ToolFactory | undefined;
  const api = { logger: { warn() {} }, registerTool: (f: ToolFactory) => { factory = f; } };
  const client = fakeClient();
  const sessionCtx = fixedSessionContext({ namespace_per_agent: false }, fakeHandshake());
  registerMeminiTools(api, client, sessionCtx, undefined, dedupe);
  const tools = factory ? ([] as ToolDef[]).concat(factory({ agentId: "alice", memoryFlush: { flushId: "flush-1" } })) : [];
  const byName = Object.fromEntries(tools.map((d) => [d.name, d]));
  const call = async (id: string, params: any) =>
    JSON.parse((await byName.memory_remember.execute(id, params)).content[0].text);

  // First write: goes through, claim recorded.
  const first = await call("id1", { content: "durable fact" });
  assert.equal(first.success, true);
  assert.equal(first.deduplicated, undefined);
  assert.equal(rows.size, 1);

  // Retried flush, SAME mutation: already claimed -> answered as stored, no
  // second server call.
  const writesBefore = client.calls.filter((c) => c.path === "/v1/memories").length;
  const retry = await call("id2", { content: "durable fact" });
  assert.equal(retry.success, true);
  assert.equal(retry.deduplicated, true);
  assert.equal(client.calls.filter((c) => c.path === "/v1/memories").length, writesBefore, "the retry made no server call");

  // A DIFFERENT mutation in the same flush still writes.
  const other = await call("id3", { content: "another fact" });
  assert.equal(other.success, true);
  assert.equal(other.deduplicated, undefined);
  assert.equal(rows.size, 2);

  // A failed write releases its claim so a genuine retry is not starved.
  let failNext = true;
  const failingClient = fakeClient();
  failingClient.postJsonResult = async (path: string, body: unknown, ns?: string) => {
    failingClient.calls.push({ method: "POST", path, body, ns });
    if (failNext) return { ok: false, error: "server said no" };
    return { ok: true, data: { id: "m1" } };
  };
  let factory2: ToolFactory | undefined;
  const api2 = { logger: { warn() {} }, registerTool: (f: ToolFactory) => { factory2 = f; } };
  const sessionCtx2 = fixedSessionContext({ namespace_per_agent: false }, fakeHandshake());
  registerMeminiTools(api2, failingClient, sessionCtx2, undefined, dedupe);
  const tools2 = factory2 ? ([] as ToolDef[]).concat(factory2({ agentId: "alice", memoryFlush: { flushId: "flush-2" } })) : [];
  const remember2 = Object.fromEntries(tools2.map((d) => [d.name, d])).memory_remember;
  const failedResult: any = await remember2.execute("id4", { content: "will fail" });
  assert.equal(failedResult.details?.success, false, "the host must not count a failed flush write as persisted");
  const failed = JSON.parse(failedResult.content[0].text);
  assert.equal(failed.success, false);
  assert.equal(rows.size, 2, "the failed claim was released");
  failNext = false;
  const retried = JSON.parse((await remember2.execute("id5", { content: "will fail" })).content[0].text);
  assert.equal(retried.success, true, "the retry after a failed write proceeds");
  assert.equal(retried.deduplicated, undefined);
});

test("memory_remember: normal turns are untouched; the agents capture floor applies to flush-context writes only", async () => {
  const rows = new Set<string>();
  const dedupe: FlushDedupeStore = {
    available: true,
    async claim(key: string) {
      if (rows.has(key)) return false;
      rows.add(key);
      return true;
    },
    async release(key: string) {
      rows.delete(key);
    },
  };
  let factory: ToolFactory | undefined;
  const api = { logger: { warn() {} }, registerTool: (f: ToolFactory) => { factory = f; } };
  const client = fakeClient();
  // bob is capture-OFF; the tool context carries both agents.
  const sessionCtx = fixedSessionContext({ namespace_per_agent: false, agents: { bob: { capture: false } } }, fakeHandshake());
  registerMeminiTools(api, client, sessionCtx, undefined, dedupe);

  const normal = ([] as ToolDef[]).concat(factory!({ agentId: "bob" }));
  const normalRemember = Object.fromEntries(normal.map((d) => [d.name, d])).memory_remember;
  // A NORMAL (non-flush) write is deliberately ungated by the agents policy —
  // the explicit tools follow expose_tools (the existing doctrine).
  const normalResult = JSON.parse((await normalRemember.execute("id1", { content: "a fact" })).content[0].text);
  assert.equal(normalResult.success, true);
  assert.equal(rows.size, 0, "no flush claims outside a flush context");

  // The SAME agent inside a flush context is gated: no server call, no claim.
  const flushTools = ([] as ToolDef[]).concat(factory!({ agentId: "bob", memoryFlush: { flushId: "f1" } }));
  const flushRemember = Object.fromEntries(flushTools.map((d) => [d.name, d])).memory_remember;
  const denied = JSON.parse((await flushRemember.execute("id2", { content: "a fact" })).content[0].text);
  assert.equal(denied.success, false);
  assert.match(denied.error, /capture is disabled for this agent by policy/);
  assert.equal(rows.size, 0, "a denied flush write leaves no claim");
  assert.equal(client.calls.filter((c) => c.path === "/v1/memories").length, 1, "only the normal write reached the server");
});
