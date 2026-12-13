# Contributing to memini

## Quick start

[mise](https://mise.jdx.dev/) is the single source of truth for tool versions and dev tasks (`.mise/config.toml`). Both CI workflows (`.forgejo/workflows/ci.yml`, `.github/workflows/ci.yml`) install the tools from that file and run every gate as `mise run <task>`, so a task that is green locally is the command CI runs. Edit only the Forgejo workflow: the GitHub one is rendered from it by `mise run ci-gen`, and `ci-gen-check` fails when they differ. Python is the one exception: the Hermes and Open WebUI suites use whatever `python3` is on your PATH, and CI sets up 3.15.

```sh
mise install     # toolchain + git hooks (lefthook, via the postinstall hook)
mise run test    # gofmt + go vet + unit tests with coverage
mise run build   # build ./bin/memini with the embedded UI
mise run run     # run the server from source
mise tasks       # everything else
```

A devcontainer exists (`.devcontainer/devcontainer.json`: Debian base, mise, docker-in-docker; `postCreateCommand` runs `mise trust && mise install`), so "open in container" lands you in a ready environment.

The dev SQLite database is kept out of your way: `.mise/config.toml` sets `MEMINI_SQLITE_PATH` to `bin/memini.dev.db` (gitignored).

Note on the CLI: the server is bare `memini` — there is no `serve` subcommand.

## Pre-commit gates (lefthook)

`mise install` installs the git hooks (`.lefthook.toml`). On commit:

| Hook            | Runs on staged          | Does                                                                    |
| --------------- | ----------------------- | ----------------------------------------------------------------------- |
| `gofmt`         | `*.go`                  | `gofmt -w`, re-stages the fixes                                         |
| `golangci-lint` | `*.go`                  | `golangci-lint run`                                                     |
| `format`        | `*.{md,json,yaml,yml}`  | `oxfmt --write` (honours `.prettierignore`), re-stages                  |
| `tidy`          | `go.{mod,sum}`          | `go mod tidy`, re-stages                                                |
| drift gates     | each generator's inputs | the matching `mise run *-check` task from the table below (glob-scoped) |

On push: `go test ./...` (the offline retrieval gate skips there; run it with `mise run bench-gate`), plus a compile-only check of the bench harnesses (`go test -tags bench -run=^$ ./bench/` — builds them, runs nothing, so the minutes-long live-embedder eval never triggers accidentally) and the tests of the bench-tagged code (`go test -tags bench ./cmd/bench/ ./internal/search/ ./internal/service/`). `cmd/bench` builds only with `-tags bench`.

## Generated files and drift gates

Several committed files are generated. **Never hand-edit generated output** — change the generator's input and regenerate. CI (and the pre-commit hooks) fail on drift by regenerating and diffing.

When you touch X, run Y:

| When you touch                                                                    | Run                     | Regenerates                                                                                                                                        | Gate              |
| --------------------------------------------------------------------------------- | ----------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------- |
| `internal/config/config.go` (env tags, doc comments), `api/openapi.yaml`          | `mise run docs`         | `docs/reference/` — `configuration.md`, `cli.md`, `mcp-tools.md`, `rest-api.md` (`env-vars.md` is the hand-written exception)                      | `docs-check`      |
| `packages/memini-client/src/**/*.ts`, `packages/memini-client/scripts/bundle.mjs` | `mise run build-client` | `plugin/scripts/_client.gen.mjs` and `integrations/opencode/plugin/_client.gen.mjs` (both plugins ship as raw files, so the bundles are committed) | `client-check`    |
| `api/openapi.yaml`, `internal/api/rest/oapi-codegen.yaml`                         | `mise run rest-check`   | `internal/api/rest/api.gen.go`                                                                                                                     | `rest-check`      |
| `api/openapi.yaml`, `ui/scripts/gen-catalog.mjs`                                  | `mise run gen-api`      | `ui/src/settings-catalog.gen.ts`, `ui/src/api-schema.gen.ts`                                                                                       | `gen-api-check`   |
| `charts/memini/**` (values comments, `Chart.yaml`, `README.md.gotmpl`)            | `mise run helm-docs`    | `charts/memini/README.md`, `charts/memini/values.schema.json`                                                                                      | `helm-docs-check` |

**Warning — vendor the chart dependencies before `mise run helm-docs`.** The dependency archive under `charts/memini/charts/` is gitignored, so a fresh checkout does not have it. Run:

```sh
helm repo add bjw-s https://bjw-s-labs.github.io/helm-charts
helm dependency build charts/memini
```

first. Without the vendored dependency, `helm-schema` silently truncates `values.schema.json` instead of failing — you commit a broken schema and only the CI drift gate (which vendors deps first) catches it.

Each `*-check` task regenerates and then `git diff --exit-code`s the output, so running the check also fixes your working tree.

## Tests

`mise run test` runs the unit suite (SQLite-backed, no external services). `mise run test-plugin` and `mise run test-client` cover the Node plugin scripts (Claude Code, Codex, Cursor) and the shared TypeScript client; `mise run plugin-validate` runs `claude plugin validate --strict` on `plugin/`.

### Build tags

| Tag           | What lives behind it                                                                                                                                                                                                                                                                                                |
| ------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `integration` | Suites needing external services or a full server boot: the Postgres store conformance tests (`internal/store/postgres`) and the end-to-end server tests (`cmd/memini`). Run with `mise run test-integration`.                                                                                                      |
| `gendocs`     | `cmd/memini/gendocs.go` — the `gen-docs` subcommand that renders `docs/reference/cli.md`. Behind a tag so the doc generator stays out of the shipped binary; invoked as `go run -tags gendocs ./cmd/memini gen-docs` by `mise run docs`.                                                                            |
| `bench`       | The live-embedder retrieval-eval harnesses in `bench/` (need a live embedder, take minutes). Compile-checked in CI and on push; run via `mise run bench`. The offline gate, report and fixture tests are untagged; the heavier gate tests skip unless `MEMINI_BENCH_GATE` is set, which `mise run bench-gate` does. |

### The Postgres conformance suite

The Postgres-backed tests are enabled by `MEMINI_TEST_POSTGRES_DSN`; without it they `t.Skip`. The database must ship VectorChord — the easiest local one is the compose service:

```sh
docker compose up -d db
export MEMINI_TEST_POSTGRES_DSN="postgres://postgres:memini@localhost:5432/memini?sslmode=disable"
mise run test-postgres
mise run test-e2e
```

CI runs exactly this (against `ghcr.io/tensorchord/vchord-postgres`) so the Postgres backend cannot rot untested; the SQLite paths of the e2e suite run with the tag even without the DSN.

### The retrieval gate

`mise run bench-gate` runs the offline retrieval gate: it ingests the two fixed suites with a deterministic embedder and compares the result with the committed files in `bench/baselines/`. It fails when recall drops at all, MRR drops by more than 0.005, mean injected tokens rise by more than 10%, or a harm count (stale results, results for questions with no answer, answerable questions left empty) rises. The failure names the questions that regressed. CI runs it as its own step; it is skipped in a plain `go test ./...` because it takes longer than the push hook should.

When a change is meant to move the numbers, run `mise run bench-baseline`, read the diff, and commit the regenerated baselines in the same commit as the change that caused them, with the diff output in the commit body. `bench/baselines/` is in `.prettierignore` so the format hook does not rewrite the JSON. See `bench/README.md` for what the suites measure and for recording a real-embedder baseline.

## Documentation conventions

- **Generated files are never hand-edited** (see the drift-gate table). Any _generated markdown_ must also be listed in `.prettierignore`: the pre-commit `oxfmt` hook reformats markdown, and a reformatted generated page fails its drift gate on an otherwise clean tree.
- **No emojis**, in docs or in user-facing output.
- Prose style follows the existing docs: sentence-case headings, concrete commands with realistic values, American English, tables where they beat prose.
- Worked examples in `docs/examples/` end with a `Validated by:` footer naming the Go test file that pins the example's behavioral claims (the quoted outputs are shapes those tests assert). If you change an example, change its test; if you add one, add a test.
- **`docs/scopes.md#knobs` is load-bearing.** The boot-fatal messages for removed scope variables in `internal/config/config.go` cite that anchor, and `internal/config/config_test.go` (`assertFatalMessageComplete`) pins the citation. Renaming or moving the `## Knobs` heading requires changing the code and the test in lockstep — treat `scopes.md` as append-only around it.
