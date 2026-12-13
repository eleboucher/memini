import assert from "node:assert/strict";
import { test } from "node:test";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { gateTurnCapture } from "../src/capture.js";
import {
  createPlaintextBearerAuthGuard,
  DEFAULT_RECALL_BUDGET_MS,
  envRecallBudgetMs,
  recallAttemptTimeoutMs,
} from "../src/bootstrap.js";

// Replays the capture-gate, recall-budget and transport fixtures; hermes and
// the Open WebUI filter replay the same files. Cases go in the fixtures.
const __dirname = path.dirname(fileURLToPath(import.meta.url));
const fixture = (name: string) =>
  JSON.parse(fs.readFileSync(path.join(__dirname, "..", "..", "test", "fixtures", name), "utf8"));

const gate = fixture("capture-gate-vectors.json") as {
  cases: {
    name: string;
    capture: boolean;
    degraded: boolean;
    min_capture_chars: number;
    user: string;
    assistant: string;
    expect: { skip: string } | { user: string; assistant: string };
  }[];
};

for (const v of gate.cases) {
  test(`capture gate vector: ${v.name}`, () => {
    const got = gateTurnCapture({
      capture: v.capture,
      degraded: v.degraded,
      minCaptureChars: v.min_capture_chars,
      userText: v.user,
      assistantText: v.assistant,
    });
    const want = "skip" in v.expect ? v.expect : { userText: v.expect.user, assistantText: v.expect.assistant };
    assert.deepEqual(got, want);
  });
}

const budget = fixture("recall-budget-vectors.json") as {
  default_ms: number;
  env: { name: string; raw: string | null; expect: number }[];
  attempt: { name: string; left_ms: number | null; timeout_ms: number; expect: number }[];
};

test("recall budget vectors: the fixture's default is this implementation's default", () => {
  assert.equal(budget.default_ms, DEFAULT_RECALL_BUDGET_MS);
});

for (const v of budget.env) {
  test(`recall budget env vector: ${v.name}`, () => {
    assert.equal(envRecallBudgetMs(v.raw ?? undefined), v.expect);
  });
}

for (const v of budget.attempt) {
  test(`recall attempt vector: ${v.name}`, () => {
    const now = 1_000_000;
    const deadline = v.left_ms === null ? undefined : now + v.left_ms;
    assert.equal(recallAttemptTimeoutMs(deadline, now, v.timeout_ms), v.expect);
  });
}

const transport = fixture("transport-vectors.json") as {
  cases: { name: string; base_url: string; secret: string; require_https: string | null; expect: string }[];
};

for (const v of transport.cases) {
  test(`transport vector: ${v.name}`, () => {
    const warnings: string[] = [];
    const env = v.require_https === null ? {} : { MEMINI_REQUIRE_HTTPS: v.require_https };
    const guard = createPlaintextBearerAuthGuard((m) => warnings.push(m), env);
    let got: string;
    try {
      guard(v.base_url, v.secret);
      got = warnings.length ? "warn" : "ok";
    } catch {
      got = "refuse";
    }
    assert.equal(got, v.expect);
  });
}

test("createPlaintextBearerAuthGuard warns once per guard", () => {
  const warnings: string[] = [];
  const guard = createPlaintextBearerAuthGuard((m) => warnings.push(m), {});
  guard("http://memini.example.com", "k");
  guard("http://memini.example.com", "k");
  assert.equal(warnings.length, 1);
});
