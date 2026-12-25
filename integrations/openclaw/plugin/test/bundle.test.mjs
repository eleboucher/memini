// Run: node --test (from this directory), after `pnpm run build`.
//
// Guards against the class of packaging bug where a plugin ships a runtime
// dependency on an unpublished workspace package (see issue #34): the clawpack
// is installed with a plain `npm install` under whatever package manager the
// host runtime uses, so any `workspace:`/`file:`/`link:` spec — or any
// `@memini/*` package that only exists inside this monorepo — makes the whole
// plugin uninstallable. The build bundles those internal packages into
// dist/index.js instead; these tests fail loudly if that ever regresses.
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";

const pkg = JSON.parse(
  readFileSync(new URL("../package.json", import.meta.url), "utf8"),
);
const distUrl = new URL("../dist/index.js", import.meta.url);

test("package.json declares only installable, published specs", () => {
  for (const field of ["dependencies", "devDependencies", "peerDependencies"]) {
    for (const [name, spec] of Object.entries(pkg[field] ?? {})) {
      assert.ok(
        !/^(workspace|file|link):/.test(spec),
        `${field}.${name} = "${spec}" is a monorepo-only spec that a host's npm install cannot resolve`,
      );
      assert.ok(
        !name.startsWith("@memini/"),
        `${field}.${name} depends on an unpublished workspace package; bundle it into dist/ instead of declaring it`,
      );
    }
  }
});

test("ClawHub release packs the allowlisted npm artifact before upload", () => {
  assert.match(
    pkg.scripts?.["pack:clawhub"] ?? "",
    /npm pack --pack-destination \.clawhub/,
    "pack:clawhub must create the small npm artifact instead of publishing the working directory",
  );
  assert.match(
    pkg.scripts?.["publish:clawhub"] ?? "",
    /npm pack --silent --pack-destination \.clawhub/,
    "publish:clawhub must upload the packed artifact, not the source folder",
  );
});

test("dist bundle inlines workspace packages (no bare @memini/* import)", (t) => {
  // The build (esbuild) inlines @memini/* workspace packages; this only runs
  // against a built dist/. CI always builds before testing, so the guard fires
  // there; a source-only local run without a build skips it rather than failing.
  if (!existsSync(distUrl)) {
    t.skip("dist/index.js not built");
    return;
  }
  const code = readFileSync(distUrl, "utf8");
  assert.ok(
    !/["']@memini\//.test(code),
    "dist/index.js still imports an @memini/* package; the build must bundle it",
  );
});

// --- Control UI browser entry -------------------------------------------------
//
// The manifest declares a full-runtime Control UI contribution at
// controlUi.entry; the host serves it as a bare ESM import, so the bundle must
// be self-contained (no bare openclaw// @memini/ runtime specifiers) and its
// default export must satisfy the loader contract (module.default.id === the
// plugin id and a function activate). activate() is DOM-free by contract, so
// it is driven here with a fake host under node --test.
const manifestUrl = new URL("../openclaw.plugin.json", import.meta.url);
const browserDistUrl = new URL("../dist/control-ui/index.js", import.meta.url);
// The host built-entry validation regex (src/plugins/manifest-control-ui.ts).
const HOST_ENTRY_REGEX = /^dist\/(?:[\w-][\w.-]*\/)+[\w-][\w.-]*\.m?js$/u;

test("manifest declares a host-valid Control UI entry (full runtime, not settings-only)", () => {
  const manifest = JSON.parse(readFileSync(manifestUrl, "utf8"));
  const entry = manifest.controlUi?.entry;
  assert.equal(typeof entry, "string", "controlUi.entry must be declared");
  assert.ok(HOST_ENTRY_REGEX.test(entry), `controlUi.entry "${entry}" must match the host built-entry regex`);
  assert.equal(
    manifest.controlUi.activation,
    undefined,
    "omitting activation is what makes this a full runtime UI (settings-only is memory-core's mode)",
  );
  if (!existsSync(browserDistUrl)) {
    // CI always builds before testing; a source-only local run skips the
    // on-disk leg rather than failing (same pattern as the dist guard above).
    return;
  }
  assert.ok(existsSync(browserDistUrl), "controlUi.entry must point at a built file");
});

test("manifest configSchema mirrors the per-sender keys", () => {
  // The manifest is the host-facing mirror of the typebox schema in src/index.ts;
  // the per-sender feature keys must be declared there or hosts reject them.
  // The mirror is GENERATED (buildJsonPluginConfigSchema output — see the parity
  // test below), so record shapes use typebox's JSON-schema idiom:
  // Record<String, T> compiles to patternProperties "^.*$".
  const manifest = JSON.parse(readFileSync(manifestUrl, "utf8"));
  const props = manifest.configSchema?.properties ?? {};
  assert.equal(props.namespace_per_user_or_sender?.type, "boolean");
  assert.equal(props.openclaw_identities?.type, "object", "openclaw_identities must be mirrored in the manifest schema");
  // The nested shape mirrors the typebox schema: identity rows with profile_id
  // and channel_accounts entries (channel + sender_id required).
  const row = props.openclaw_identities?.patternProperties?.["^.*$"];
  assert.equal(row?.properties?.profile_id?.type, "string");
  assert.equal(row?.properties?.channel_accounts?.items?.properties?.channel?.type, "string");
  assert.equal(row?.properties?.channel_accounts?.items?.properties?.sender_id?.type, "string");
  assert.deepEqual(row?.properties?.channel_accounts?.items?.required, ["channel", "sender_id"]);
});

test("manifest configSchema mirrors sender_access", () => {
  // The access matrix must be declared in the manifest mirror too, or hosts
  // reject the key. Nested shape mirrors the typebox schema: an object with
  // default (allow|deny) and agents = Record<agentId, Record<senderKey, row>>
  // — nested additionalProperties records, same pattern as the `agents` entry.
  const manifest = JSON.parse(readFileSync(manifestUrl, "utf8"));
  const props = manifest.configSchema?.properties ?? {};
  const sa = props.sender_access;
  assert.equal(sa?.type, "object", "sender_access must be mirrored in the manifest schema");
  assert.equal(sa?.additionalProperties, false);
  // Literal unions compile to anyOf/const in the generated mirror.
  assert.deepEqual(sa?.properties?.default?.anyOf, [
    { type: "string", const: "allow" },
    { type: "string", const: "deny" },
  ]);
  const agentMap = sa?.properties?.agents?.patternProperties?.["^.*$"];
  const rowMap = agentMap?.patternProperties?.["^.*$"];
  assert.equal(rowMap?.additionalProperties, false);
  assert.equal(rowMap?.properties?.capture?.type, "boolean");
  assert.equal(rowMap?.properties?.recall?.type, "boolean");
});

test("manifest configSchema mirrors the model-recall key", () => {
  // The per-model / per-provider recall key must be declared in the manifest
  // mirror too, or hosts reject them. Nested shape mirrors the typebox schema:
  // recall_per_model_provider = { default?: allow|deny, [providerId]: { enabled?:
  // boolean, [modelId]: boolean } } (provider rows are the additionalProperties;
  // the per-model entries are the row's additionalProperties). Per-model rules
  // are scoped under their provider on purpose (the same model id can be
  // served by different providers with different data-retention terms), so no
  // provider-agnostic key exists in this schema at all.
  const manifest = JSON.parse(readFileSync(manifestUrl, "utf8"));
  const props = manifest.configSchema?.properties ?? {};
  const rp = props.recall_per_model_provider;
  assert.equal(rp?.type, "object", "recall_per_model_provider must be mirrored in the manifest schema");
  assert.deepEqual(rp?.properties?.default?.anyOf, [
    { type: "string", const: "allow" },
    { type: "string", const: "deny" },
  ]);
  assert.equal(rp?.additionalProperties?.properties?.enabled?.type, "boolean");
  assert.equal(rp?.additionalProperties?.additionalProperties?.type, "boolean");
});

// ADR-0001 decision 8: the hand-duplicated-schema drift risk is killed here.
// openclaw.plugin.json's configSchema must BE the output of
// buildJsonPluginConfigSchema(typeboxConfigSchema) — the same call the runtime
// schema is built from (src/index.ts). The builder's output is
// { safeParse, jsonSchema }; the serializable jsonSchema half is what a JSON
// manifest can carry, and what the host's pre-runtime mirror consumes (the
// bundled plugins' manifests ship the same idioms: patternProperties/anyOf).
test("manifest configSchema deep-equals the built typebox schema (drift guard)", async (t) => {
  if (!existsSync(distUrl)) {
    t.skip("dist/index.js not built");
    return;
  }
  const { typeboxConfigSchema } = await import(distUrl.href);
  const { buildJsonPluginConfigSchema } = await import("openclaw/plugin-sdk/plugin-entry");
  const manifest = JSON.parse(readFileSync(manifestUrl, "utf8"));
  assert.deepEqual(
    manifest.configSchema,
    buildJsonPluginConfigSchema(typeboxConfigSchema).jsonSchema,
    "openclaw.plugin.json configSchema drifted from buildJsonPluginConfigSchema(typeboxConfigSchema); regenerate it",
  );
});
test("browser bundle is self-contained (no bare openclaw/ or @memini/ runtime specifiers)", (t) => {
  if (!existsSync(browserDistUrl)) {
    t.skip("dist/control-ui/index.js not built");
    return;
  }
  const code = readFileSync(browserDistUrl, "utf8");
  assert.ok(
    !/["']openclaw\//.test(code),
    "dist/control-ui/index.js still imports a bare openclaw/* specifier; the build must bundle it",
  );
  assert.ok(
    !/["']@memini\//.test(code),
    "dist/control-ui/index.js still imports a bare @memini/* specifier; the build must bundle it",
  );
});

test("browser entry activates under node with a fake host (DOM-free contract)", async (t) => {
  if (!existsSync(browserDistUrl)) {
    t.skip("dist/control-ui/index.js not built");
    return;
  }
  const mod = await import(browserDistUrl.href);
  // The host loader contract (control-ui-loader.ts): default.id must match the
  // plugin id and default.activate must be a function.
  assert.equal(mod.default?.id, "memini");
  assert.equal(typeof mod.default?.activate, "function");

  const actions = [];
  const requests = [];
  const toasts = [];
  let invalidated = 0;
  let listener = () => {};
  let override = null;
  const host = {
    sessions: { rows: [{ key: "agent:alice:s1", agentId: "alice" }], selectedKey: "agent:alice:s1", normalizeKey: (k) => k },
    connection: { connected: true, canRead: true, canWrite: true, canGrant: false, canAdmin: false },
    async request(method, params) {
      requests.push({ method, params });
      if (method === "memini.recallToggle.get") {
        return {
          sessionKey: params.sessionKey,
          override,
          explicit: override !== null,
          effective: override ? override.enabled : true,
          configDefault: true,
        };
      }
      if (method === "plugins.sessionAction") {
        const action = params.payload.action;
        override = action === "default" ? null : { enabled: action === "on", updatedAt: Date.now() };
      }
      return { ok: true };
    },
    subscribe: (fn) => { listener = fn; return () => {}; },
    ui: {
      invalidate() { invalidated++; },
      registerAction(action) { actions.push(action); return () => {}; },
      showToast(toast) { toasts.push(toast); },
    },
  };
  const dispose = mod.default.activate(host);

  // Two composer actions (on/off icons) + one session-menu reset.
  assert.equal(actions.length, 3);
  const composer = actions.find((a) => a.id === "recall-toggle");
  const composerOff = actions.find((a) => a.id === "recall-toggle-off");
  const reset = actions.find((a) => a.id === "recall-reset");
  assert.ok(composer, "composer toggle action registered");
  assert.equal(composer.placement, "composer");
  assert.equal(composer.icon, "brain", "the toolbar slot only renders icon actions");
  assert.equal(typeof composer.resolve, "function");
  assert.equal(typeof composer.run, "function");
  assert.equal(composerOff.placement, "composer");
  assert.equal(composerOff.icon, "circleX");
  assert.ok(reset, "session-menu reset action registered");
  assert.equal(reset.placement, "session");

  // Activation refreshes the selected session (the request is async).
  await new Promise((resolve) => setTimeout(resolve, 60));
  assert.ok(
    requests.some((r) => r.method === "memini.recallToggle.get" && r.params.sessionKey === "agent:alice:s1"),
    "activation must fetch the selected session's state",
  );
  assert.ok(invalidated > 0, "the UI must invalidate after a refresh");

  // resolve() is synchronous and reflects the cached state (icon-only button:
  // the label carries it). No explicit override => the "(default)" leg.
  const composerState = composer.resolve({ sessionKey: "agent:alice:s1" });
  assert.match(composerState.label, /memini recall: on \(default\)/);
  assert.equal(composerState.disabled, false);
  assert.equal(composerState.hidden, false);
  assert.equal(composerOff.resolve({ sessionKey: "agent:alice:s1" }).hidden, true);
  // Unread sessions keep the brain icon.
  assert.equal(composer.resolve({ sessionKey: "agent:alice:unread" }).hidden, false);
  assert.equal(composerOff.resolve({ sessionKey: "agent:alice:unread" }).hidden, true);
  // The reset action stays hidden until an explicit override is known.
  assert.equal(reset.resolve({ sessionKey: "agent:alice:s1" }).hidden, true);

  // A composer click flips the effective state through the session action and
  // toasts; it never throws.
  await composer.run({ sessionKey: "agent:alice:s1", agentId: "alice" });
  const write = requests.find((r) => r.method === "plugins.sessionAction");
  assert.ok(write, "run must invoke the plugins.sessionAction RPC");
  assert.equal(write.params.pluginId, "memini");
  assert.equal(write.params.actionId, "recallToggle.set");
  assert.equal(write.params.sessionKey, "agent:alice:s1");
  assert.deepEqual(write.params.payload, { action: "off" }, "effective on => flip to explicit off");
  assert.ok(toasts.some((toast) => toast.severity === "info"), "success must toast");

  const offState = composerOff.resolve({ sessionKey: "agent:alice:s1" });
  assert.equal(offState.hidden, false);
  assert.match(offState.label, /memini recall: off \(session\)/);
  assert.equal(composer.resolve({ sessionKey: "agent:alice:s1" }).hidden, true);

  await composerOff.run({ sessionKey: "agent:alice:s1", agentId: "alice" });
  const writes = requests.filter((r) => r.method === "plugins.sessionAction");
  assert.deepEqual(writes.at(-1).params.payload, { action: "on" }, "effective off => flip to explicit on");
  assert.equal(composer.resolve({ sessionKey: "agent:alice:s1" }).hidden, false);

  // Host change notifications only trigger a read when the selected session
  // changes, not on every gateway/session update.
  const gets = () => requests.filter((r) => r.method === "memini.recallToggle.get").length;
  const before = gets();
  listener();
  listener();
  await new Promise((resolve) => setTimeout(resolve, 10));
  assert.equal(gets(), before, "no read while the selected session is unchanged");
  host.sessions.selectedKey = "agent:alice:s2";
  listener();
  listener();
  await new Promise((resolve) => setTimeout(resolve, 10));
  assert.equal(gets(), before + 1, "one read per selected-session change");

  // A write failure surfaces as an error toast, never a throw.
  const failingHost = {
    ...host,
    async request(method, params) {
      if (method === "plugins.sessionAction") throw new Error("gateway said no");
      return host.request(method, params);
    },
  };
  const actions2 = [];
  failingHost.ui = { ...host.ui, registerAction(a) { actions2.push(a); return () => {}; } };
  const dispose2 = mod.default.activate(failingHost);
  await new Promise((resolve) => setTimeout(resolve, 60));
  const composer2 = actions2.find((a) => a.id === "recall-toggle");
  await composer2.run({ sessionKey: "agent:alice:s1" });
  assert.ok(
    toasts.some((toast) => toast.severity === "error" && /could not change recall/.test(toast.message)),
    "a failed write must surface an error toast",
  );

  // The host reports a refused action as a resolved {ok:false}, not a throw.
  toasts.length = 0;
  failingHost.request = async (method, params) =>
    method === "plugins.sessionAction" ? { ok: false, error: "not allowed" } : host.request(method, params);
  await composer2.run({ sessionKey: "agent:alice:s1" });
  assert.deepEqual(toasts.map((toast) => toast.severity), ["error"]);
  assert.match(toasts[0].message, /not allowed/);

  if (typeof dispose === "function") dispose();
  if (typeof dispose2 === "function") dispose2();
});
