// Renders .github/workflows/ci.yml from .forgejo/workflows/ci.yml, so the two
// CI definitions cannot drift. Edit the Forgejo file and run `mise run ci-gen`.
// The GitHub copy differs only in what the runners require:
//   - runner label `docker` → `ubuntu-latest`;
//   - actions are referenced on github.com, not through data.forgejo.org;
//   - mise comes from jdx/mise-action instead of a checksummed download;
//   - jobs run on the host, so the Postgres service publishes its port and the
//     tests reach it on localhost instead of the service hostname.
// `--check` exits 1 when the committed GitHub file differs from the render.
import { readFileSync, writeFileSync } from "node:fs";

const SRC = ".forgejo/workflows/ci.yml";
const DST = ".github/workflows/ci.yml";
const HEADER =
  "# Generated from .forgejo/workflows/ci.yml by scripts/gen-github-ci.mjs. Do not edit.\n";

function render(src) {
  const lines = src.split("\n");
  const out = [];
  for (let i = 0; i < lines.length; i++) {
    let line = lines[i];
    line = line.replace(/^(\s*runs-on: )docker$/, "$1ubuntu-latest");
    line = line.replace(/uses: https:\/\/data\.forgejo\.org\/(actions\/)/, "uses: $1");
    line = line.replace("@postgres:5432/", "@localhost:5432/");

    // The Postgres service: publish the port right before its health options.
    if (/^\s*postgres:$/.test(line) && /services:\s*$/.test(lines[i - 1] ?? "")) {
      out.push(line);
      const indent = line.match(/^\s*/)[0] + "  ";
      while (i + 1 < lines.length && !/^\s*options: >-$/.test(lines[i + 1])) out.push(lines[++i]);
      out.push(
        `${indent}# The job runs on the host (not in a container), so reach Postgres over`,
        `${indent}# a published port on localhost rather than the service hostname.`,
        `${indent}ports:`,
        `${indent}  - 5432:5432`,
      );
      continue;
    }

    // The mise download step becomes jdx/mise-action with the same tools.
    if (/^\s*- name: Setup mise$/.test(line) && /^\s*run: \|$/.test(lines[i + 1] ?? "")) {
      const indent = lines[i + 1].match(/^\s*/)[0];
      let j = i + 2;
      let tools = null;
      while (j < lines.length && lines[j].startsWith(indent + "  ")) {
        const m = lines[j].match(/^\s*mise install (.+)$/);
        if (m) tools = m[1];
        j++;
      }
      if (!tools) throw new Error(`Setup mise step at line ${i + 1} has no "mise install" line`);
      out.push(
        line,
        `${indent}uses: jdx/mise-action@v5`,
        `${indent}with:`,
        `${indent}  version: \${{ env.MISE_VERSION }}`,
        `${indent}  install_args: ${tools}`,
      );
      i = j - 1;
      continue;
    }
    out.push(line);
  }
  let text = out.join("\n");
  text = text.startsWith("---\n") ? "---\n" + HEADER + text.slice(4) : HEADER + text;
  return text;
}

const rendered = render(readFileSync(SRC, "utf8"));
if (process.argv.includes("--check")) {
  if (readFileSync(DST, "utf8") !== rendered) {
    console.error(`${DST} is stale: run \`mise run ci-gen\` and commit the result`);
    process.exit(1);
  }
} else {
  writeFileSync(DST, rendered);
}
