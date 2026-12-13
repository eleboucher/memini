# memini

> A shared, persistent memory service for AI agents.

`memini` gives any [MCP](https://modelcontextprotocol.io)-capable agent (Claude Code, Cursor, Codex, opencode, Hermes, OpenClaw, Open WebUI) one place to `remember` and `recall`, with retrieval quality that compounds over time. It runs as a single Go binary, boots with zero configuration, and scales from an embedded SQLite file on a laptop to Postgres in Kubernetes.

## Documentation

| I want to...                                 | Go to                                                                                                      |
| -------------------------------------------- | ---------------------------------------------------------------------------------------------------------- |
| Get it running in five minutes               | [Quick start](#quick-start), then [Solo laptop](docs/guides/solo-laptop.md)                                |
| Self-host it for my team                     | [Homelab and team](docs/guides/homelab-team.md)                                                            |
| **Fix bad recall**                           | [Tuning recall](docs/guides/tuning-recall.md)                                                              |
| Lay out namespaces for several agents        | [Multi-agent namespaces](docs/guides/multi-agent-namespaces.md)                                            |
| **Upgrade, and my server will not start**    | [Upgrading](docs/operations/upgrading.md)                                                                  |
| Look up a setting                            | [Configuration](docs/reference/configuration.md)                                                           |
| Look up an MCP tool, CLI command or endpoint | [MCP tools](docs/reference/mcp-tools.md), [CLI](docs/reference/cli.md), [REST](docs/reference/rest-api.md) |
| Understand how it works under the hood       | [How it works](docs/how-it-works/README.md)                                                                |
| See a full worked example                    | [Examples](docs/examples/README.md)                                                                        |
| Understand tiers, scopes, categories, keys   | [Concepts](docs/README.md#concepts)                                                                        |
| See the retrieval numbers                    | [Benchmarks](bench/README.md)                                                                              |

Everything is indexed in [`docs/`](docs/README.md).

## How it works

memini draws on three earlier projects:

- A curated, deduplicated artifact rather than a pile of chunks (after Karpathy's "LLM wiki").
- Tiered memory (working, episodic, semantic, procedural) with decay and hybrid (vector + keyword) retrieval that fuses the two legs' normalized scores. See [docs/tiers.md](docs/tiers.md) for what each tier means and how memories move between them.
- A stateless, K8s-native HTTP service with an opt-in LLM consolidation pipeline, per-memory TTLs, per-namespace isolation, Prometheus metrics, and an `fsck` consistency checker (after `mnemory`).

Hybrid results are re-ranked by a composite of relevance, access recency, and importance rather than similarity alone, and near-duplicates are collapsed at recall time.

An LLM is optional. With one configured, writes are stored immediately and then deduplicated and contradiction-resolved in the background, and each fresh episodic capture is distilled into durable semantic facts at write time, so a fact stated once is durable immediately. Without one, marker heuristics run the same lifecycle, so durable knowledge still accumulates in an embedder-only deployment.

| Concern    | Choice                                                                                          |
| ---------- | ----------------------------------------------------------------------------------------------- |
| Language   | Go: single static binary, tiny image, low memory                                                |
| Storage    | Pluggable: **sqlite-vec** (embedded, default) or **Postgres + VectorChord** (scale)             |
| Embeddings | External OpenAI-compatible endpoint (you deploy the model)                                      |
| LLM        | **Opt-in**: runs headless without one                                                           |
| Ranking    | Hybrid (vector + keyword) score fusion, re-ranked by relevance and memory quality, deduplicated |
| Interfaces | REST + MCP (stdio and Streamable HTTP) + embedded web UI, sharing one service layer             |

## Quick start

The usual setup is one memini server shared by all your machines, often on a Kubernetes cluster, with the agent plugins on each laptop pointing at it. memini also runs as a single binary on one machine.

### 1. Run the server

Nothing else has to be running: no database, no embeddings endpoint, no LLM. That is keyword-only mode: everything works (remember, recall, the memory lifecycle, the UI), and recall matches on words rather than meaning until you add an embeddings endpoint in step 3.

**On Kubernetes**, with the Helm chart (published as an OCI artifact; pick a release tag):

```sh
helm install memini \
  oci://registry.erwanleboucher.dev/eleboucher/charts/memini \
  --version v<version> -f my-values.yaml
```

Set `MEMINI_API_KEY` from a Secret before you expose `/v1` or `/mcp` outside the cluster, and give each person or agent its own key with a keys file ([access control](docs/guides/access-control.md)). Routes, persistence, Postgres and monitoring are covered in [Deployment](docs/operations/deployment.md#kubernetes).

**On one machine**, with the prebuilt binary (Linux and macOS, amd64 and arm64). Download `memini_<version>_<os>_<arch>.tar.gz` from the [releases page](https://git.erwanleboucher.dev/eleboucher/memini/releases), then:

```sh
tar -xzf memini_<version>_<os>_<arch>.tar.gz
./memini_<version>_<os>_<arch>/memini
```

Or with Docker, from a checkout of this repository:

```sh
docker compose -f compose.sqlite.yaml up --build
```

Either way the API, the MCP endpoint and the admin UI are on port 8080 (`curl -s localhost:8080/healthz`, then open `http://localhost:8080/`). The binary keeps its database in `~/.local/share/memini/memini.db` (see [`MEMINI_SQLITE_PATH`](docs/reference/configuration.md#memini_sqlite_path)); the container keeps it in a named volume. `memini service install` writes a launchd agent or systemd user unit that keeps it running.

Signature verification, the macOS quarantine flag on the downloaded binary and the prebuilt container images are covered in [Deployment](docs/operations/deployment.md#prebuilt-artifacts). To run from source instead, `mise run run`.

### 2. Point your agents at it

On each machine you work from, tell the plugins where the server is and which key to use:

```sh
export MEMINI_BASE_URL=https://memini.example.com   # http://localhost:8080 for a local server
export MEMINI_API_KEY=<your key>                      # leave unset if the server runs without keys
```

Then install the [plugin](#agent-plugin) for your agent. For a host with no plugin, `memini connect <host> --url https://memini.example.com/mcp --api-key <your key>` writes the MCP entry into its configuration ([one page per host](docs/guides/connect/README.md)); without `--url` it registers a local `memini mcp` over stdio instead.

### 3. Add embeddings

Point memini at any OpenAI-compatible embeddings endpoint and restart it. On Kubernetes these go in the chart's `env` values; on one machine, in the server's environment:

```sh
export MEMINI_EMBED_BASE_URL=http://localhost:8081/v1
export MEMINI_EMBED_MODEL=bge-m3
export MEMINI_EMBED_DIMS=1024   # must match the model
```

Memories written in keyword-only mode get their vectors in the background once the endpoint answers. There is no command to run; `GET /healthz?verbose=1` shows the count still pending.

One thing to decide early. A store is created for one embedding model and one vector width, taken from `MEMINI_EMBED_MODEL` (default `text-embedding-3-small`) and `MEMINI_EMBED_DIMS` (default `1536`) the first time it starts, whether or not an endpoint is configured. If you already know which model you will use, set those two in step 1; they need no endpoint, and step 3 is then only the base URL. If you started on the defaults and then pick a different model:

- same width: set the new name and run `memini reembed` (see [changing the embedding model later](docs/guides/solo-laptop.md#changing-the-embedding-model-later));
- different width: the store cannot be converted. `memini export`, start a fresh database with the new settings, `memini import`.

`MEMINI_EMBED_DIMS` has to match the model you point at. That is the most common setup mistake. It does not corrupt anything: vectors of the wrong width are rejected, so every write is stored without a vector and recall is keyword-only until the two match. The boot log and `GET /healthz?verbose=1` name the mismatch, and `MEMINI_EMBED_DIMS_STRICT=true` makes the server refuse to start instead.

For the full walk-through, including wiring it into an agent, see [Solo laptop](docs/guides/solo-laptop.md). For Compose with Postgres, single containers and Kubernetes, see [Deployment](docs/operations/deployment.md).

## Agent plugin

Most integrations read **`MEMINI_BASE_URL`** for the server and **`MEMINI_API_KEY`** for the token. `MEMINI_URL` and `MEMINI_TOKEN` are removed: clients warn once at session start and otherwise ignore them. The Codex and Cursor plugins are the exception: their bundled MCP config uses a fixed local URL with static env-based headers; see the remote override recipe below. Where an integration has its own config (opencode options, Open WebUI Valves, `openclaw.json`), that config wins over the environment.

**Claude Code:**

```
/plugin marketplace add eleboucher/memini
/plugin install memini
```

**opencode:** add the plugin to `opencode.json` (or `~/.config/opencode/opencode.json`):

```json
{
  "plugin": ["@eleboucher/opencode-memini"]
}
```

**Hermes:** `hermes plugins install eleboucher/memini-hermes`

**OpenClaw:** `openclaw plugins install clawhub:@eleboucher/memini`

**Open WebUI:** paste [`filter/memini_memory.py`](integrations/openwebui/filter/memini_memory.py) into Admin Panel, Functions, and optionally [`tools/memini_tools.py`](integrations/openwebui/tools/memini_tools.py) into Workspace, Tools.

**Codex:**

```sh
codex plugin marketplace add eleboucher/memini
codex plugin add memini@memini
```

Start the local server first (`memini`, default `http://localhost:8080`), set `MEMINI_API_KEY` when authentication is enabled, review and trust the bundled hooks with `/hooks`, then start a new thread. Remote and custom-server setup is covered in [`integrations/codex/`](integrations/codex/).

**Cursor:**

```sh
ln -s "$PWD/plugin" ~/.cursor/plugins/local/memini
```

Reload the window (**Developer: Reload Window**) and confirm under Customize → Plugins; teams can instead import the repo as a marketplace (Dashboard → Plugins → Import from Repo). The bundled MCP server targets a fixed `http://localhost:8080/mcp`; authentication and remote setup (a `~/.cursor/mcp.json` override) are covered in [`plugin/README.md`](plugin/README.md#cursor).

Full details, edge cases and every client-side setting live in [`integrations/`](integrations/) and [`plugin/README.md`](plugin/README.md). If a variable seems to have no effect, check [server vs client variables](docs/reference/env-vars.md): four names mean different things on each side.

## Using it as an MCP server

memini speaks the Model Context Protocol, over two transports:

- **Remote (Streamable HTTP):** `http://<host>:8080/mcp`
- **Local (stdio):** `memini mcp`

The nine tools an agent sees, their parameters, and the standing policy the server sends every client on connect are in [MCP tools](docs/reference/mcp-tools.md). Ready-to-paste client configs are in [`integrations/`](integrations/).

## Benchmarks

memini's hybrid retrieval beats `agentmemory`'s published LongMemEval-S numbers on the same model, dataset and metric (98.4% recall@5 against 95.2%), and reranking adds double-digit gains on the turn-level sets where base recall still has headroom.

```sh
mise run bench
```

Full tables, per-leg and per-category breakdowns, the tune and held-out split, parameter sweeps, methodology, caveats, and the cited LoCoMo figures for mem0 and Letta (memini's own run on that benchmark is still pending) are in [`bench/README.md`](bench/README.md).

## Contributing

See [`CONTRIBUTING.md`](CONTRIBUTING.md) for the dev loop, the generated-code drift gates, and the docs conventions. The short version: the reference under [`docs/reference/`](docs/reference/) is generated from the code (`mise run docs`), and CI fails if it has drifted. If you add a setting, a CLI command or an MCP tool, run `mise run docs` and commit the result. The generator refuses to run when a new setting has no doc comment or belongs to no section, which is deliberate: that is how a knob ships undocumented.

## License

[AGPL-3.0](LICENSE).
