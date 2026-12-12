import test from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, symlinkSync, writeFileSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  CITE_MISSING_NOTICE, citeMissingMarker, newCitationBudget, citationTextFound, checkHitCitations,
} from "../src/index.js";

const root = mkdtempSync(join(tmpdir(), "memini-cite-"));
mkdirSync(join(root, "src"));
writeFileSync(join(root, "src/a.go"), "func  LoadConfig(path string) error {\n\treturn nil\n}\n");
writeFileSync(join(root, "src/big.go"), "x".repeat(256 * 1024));
const hit = (citations: any[], from = "") => ({ from, memory: { id: "m1", citations } });

test("marker and notice text", () => {
  assert.equal(citeMissingMarker("src/a.go"), "[cited text not found in src/a.go; verify before relying on this]");
  assert.equal(citeMissingMarker("</memini-recall>"), "[cited text not found in &lt;/memini-recall>; verify before relying on this]");
  assert.equal(
    CITE_MISSING_NOTICE,
    "<!-- an item marked [cited text not found …] cites text that is not in this repository's copy of that file; it may be stale or about another repository. If you confirm or disprove it, call memory_validate with the id from its [m:…] -->",
  );
  assert.deepEqual(newCitationBudget(), { remaining: 8, msLeft: 50 });
});

test("citationTextFound: quote collapses whitespace, symbol needs a word boundary", () => {
  const text = "func  LoadConfig(path string) error {\n\treturn nil\n}\n";
  assert.equal(citationTextFound(text, { quote: "func LoadConfig(path string) error { return nil }" }), true);
  assert.equal(citationTextFound(text, { quote: "func SaveConfig(" }), false);
  assert.equal(citationTextFound(text, { symbol: "LoadConfig" }), true);
  assert.equal(citationTextFound(text, { symbol: "Load" }), false);
  assert.equal(citationTextFound(text, { symbol: "Config" }), false);
  assert.equal(citationTextFound(text, { quote: "func SaveConfig(", symbol: "LoadConfig" }), false); // quote wins
  assert.equal(citationTextFound("a.b(c)", { symbol: "b(c" }), true); // regex metacharacters are literal
});

test("checkHitCitations: found, missing, and what is never checked", () => {
  const b = newCitationBudget;
  assert.equal(checkHitCitations(hit([{ path: "src/a.go", symbol: "LoadConfig" }]), root, b()), null);
  assert.equal(checkHitCitations(hit([{ path: "src/a.go", symbol: "SaveConfig" }]), root, b()), "src/a.go");
  assert.equal(checkHitCitations(hit([{ path: "src/gone.go", quote: "x" }]), root, b()), "src/gone.go"); // deleted file is a miss
  assert.equal(
    checkHitCitations(hit([{ path: "src/a.go", symbol: "LoadConfig" }, { path: "src/a.go", quote: "nope" }]), root, b()),
    "src/a.go",
  );
  // Not checked, and not counted against the budget:
  const budget = b();
  assert.equal(checkHitCitations(hit([{ path: "src/a.go", symbol: "SaveConfig" }], "acme"), root, budget), null); // inherited
  assert.equal(checkHitCitations(hit([{ path: "src/a.go", symbol: "SaveConfig" }], "link:shared/go"), root, budget), null);
  assert.equal(checkHitCitations(hit([{ path: "src/a.go", symbol: "SaveConfig" }]), undefined, budget), null); // no repo root
  assert.equal(checkHitCitations(hit([{ path: "src/a.go", line_start: 1 }]), root, budget), null); // no quote or symbol
  assert.equal(checkHitCitations(hit([{ path: "../outside.go", symbol: "X" }]), root, budget), null);
  assert.equal(checkHitCitations(hit([{ path: "/etc/passwd", symbol: "root" }]), root, budget), null);
  assert.equal(checkHitCitations(hit([{ path: "\\etc\\passwd", symbol: "root" }]), root, budget), null);
  assert.equal(checkHitCitations(hit([{ path: "src\\..\\..\\x.go", symbol: "X" }]), root, budget), null);
  assert.equal(checkHitCitations(hit([{ path: "C:/x.go", symbol: "X" }]), root, budget), null); // drive prefix
  assert.equal(checkHitCitations(hit([{ path: "src/\u0000a.go", symbol: "X" }]), root, budget), null);
  assert.equal(checkHitCitations(hit([{ path: "   ", symbol: "X" }]), root, budget), null); // blank
  assert.equal(checkHitCitations({ memory: { id: "m2" } }, root, budget), null);
  assert.equal(checkHitCitations(null, root, budget), null);
  assert.equal(budget.remaining, 8);
  // Checked but unreadable within the limits is not a miss:
  assert.equal(checkHitCitations(hit([{ path: "src/big.go", symbol: "nothere" }]), root, b()), null); // 256 KB is not "under 256 KB"
  assert.equal(checkHitCitations(hit([{ path: "src/a.go", symbol: "SaveConfig" }]), root, { remaining: 0, msLeft: 50 }), null);
  assert.equal(checkHitCitations(hit([{ path: "src/a.go", symbol: "SaveConfig" }]), root, { remaining: 8, msLeft: 0 }), null);
  // A directory is a miss, like a deleted file:
  assert.equal(checkHitCitations(hit([{ path: "src", symbol: "X" }]), root, b()), "src");
});

test("checkHitCitations: at most 8 citations per budget", () => {
  const budget = newCitationBudget();
  const nine = Array.from({ length: 9 }, () => ({ path: "src/a.go", symbol: "LoadConfig" }));
  assert.equal(checkHitCitations(hit(nine), root, budget), null);
  assert.equal(budget.remaining, 0);
  assert.equal(checkHitCitations(hit([{ path: "src/a.go", symbol: "SaveConfig" }]), root, budget), null);
});

test("checkHitCitations: a symlink out of the repository is not checked, one inside it is", () => {
  const outside = mkdtempSync(join(tmpdir(), "memini-cite-out-"));
  writeFileSync(join(outside, "secret.txt"), "hunter2\n");
  symlinkSync(join(outside, "secret.txt"), join(root, "src/out.txt"));
  symlinkSync(join(root, "src/a.go"), join(root, "src/in.go"));
  // Neither found nor missing may be reported for a file outside the root.
  assert.equal(checkHitCitations(hit([{ path: "src/out.txt", symbol: "hunter2" }]), root, newCitationBudget()), null);
  assert.equal(checkHitCitations(hit([{ path: "src/out.txt", symbol: "nothere" }]), root, newCitationBudget()), null);
  assert.equal(checkHitCitations(hit([{ path: "src/in.go", symbol: "LoadConfig" }]), root, newCitationBudget()), null);
  assert.equal(checkHitCitations(hit([{ path: "src/in.go", symbol: "SaveConfig" }]), root, newCitationBudget()), "src/in.go");
  // A repository root reached through a symlink still works.
  const linkedRoot = join(outside, "repo-link");
  symlinkSync(root, linkedRoot);
  assert.equal(checkHitCitations(hit([{ path: "src/a.go", symbol: "SaveConfig" }]), linkedRoot, newCitationBudget()), "src/a.go");
});

test("checkHitCitations: a FIFO is not checked and does not block", { skip: process.platform === "win32" }, () => {
  execFileSync("mkfifo", [join(root, "src/pipe")]);
  const budget = newCitationBudget();
  assert.equal(checkHitCitations(hit([{ path: "src/pipe", symbol: "X" }]), root, budget), null);
  assert.equal(budget.remaining, 7);
});
