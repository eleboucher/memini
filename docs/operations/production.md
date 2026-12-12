# Production hardening

What changes when memini stops being a toy on your laptop and starts holding a team's memory. [deployment.md](deployment.md) gets it running; this page is about running it seriously.

## TLS and reverse proxies

memini serves plain HTTP. Terminate TLS in front of it — and do it from day one, because the clients enforce it from their side too.

**The client-side guard:** every bundled client (the Claude Code/Codex hooks, the MCP header helper, the other integrations) checks whether a bearer token is about to be sent over plaintext HTTP to a non-loopback host. By default that only warns; with `MEMINI_REQUIRE_HTTPS=1` set in the client's environment it is a hard refusal — the hook or MCP request throws instead of sending the key. Enabling the guard is the recommended posture for any remote server, which means a "TLS later" proxy quietly breaks every remote client the day someone turns the guard on. Loopback (`localhost`, SSH tunnels landing on `127.0.0.1`) is always allowed.

Caddy, which provisions certificates itself, is the short version:

```
memini.example.com {
	reverse_proxy localhost:8080
}
```

nginx needs the certificate wired up, and one non-default: `/mcp` is a long-lived SSE stream, so buffering must be off and the read timeout generous.

```nginx
server {
    listen 443 ssl;
    server_name memini.example.com;

    ssl_certificate     /etc/nginx/certs/memini.example.com.pem;
    ssl_certificate_key /etc/nginx/certs/memini.example.com.key;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_http_version 1.1;

        # /mcp is long-lived SSE: never buffer it, and outlive idle stretches.
        proxy_buffering off;
        proxy_read_timeout 1h;
    }
}
```

Align timeouts while you are here: the server bounds a single `/v1` REST request, and a single tool call over `/mcp`, at `MEMINI_REQUEST_TIMEOUT` (default 60s; it never applies to `/healthz`, `/readyz`, or `/metrics`). A proxy timeout below it turns slow but legitimate requests — `POST /v1/answer` riding a long LLM call — into proxy 502s that the server-side logs will not explain. See [`MEMINI_REQUEST_TIMEOUT`](../reference/configuration.md#memini_request_timeout).

If you route the admin UI, keep it on a trusted (internal) hostname even though the shell is credential-free — the signed-in SPA keeps its token in `localStorage`. See [web-ui.md](web-ui.md).

## Resource sizing

Starting points, not gospel — measure your own workload via `/metrics`.

memini itself is a small static Go binary. Baseline memory is tens of megabytes; what grows it is the SQLite page cache and WAL on the sqlite backend, or the client connection pool on Postgres. CPU is bursty: embedding calls are remote, so the server's own work is parsing, SQL, and ranking.

The heavy part of a memini deployment is usually not memini. A co-resident embeddings service (text-embeddings-inference on CPU, llama.cpp, vLLM) costs more memory and CPU than the server it feeds. Size that separately and first.

Conservative starting numbers for the memini container on Kubernetes:

| Resource | Request | Limit   |
| -------- | ------- | ------- |
| CPU      | `100m`  | `500m`  |
| Memory   | `128Mi` | `512Mi` |

Raise the memory numbers if you run a large sqlite store with heavy recall traffic, or a big Postgres pool. There is no memory limit tuning inside memini itself; it uses what the workload demands.

## Postgres operations

The Postgres backend targets Postgres with the **VectorChord** extension. At first boot the server runs its own migration, including `CREATE EXTENSION IF NOT EXISTS vchord CASCADE` — so the database image must ship VectorChord (compose and CI use `ghcr.io/tensorchord/vchord-postgres`), and the role in the DSN needs privileges to create the extension on first boot against a fresh database.

```sh
MEMINI_BACKEND=postgres
MEMINI_POSTGRES_DSN="postgres://memini:secret@db.internal:5432/memini?sslmode=require&pool_max_conns=10"
```

**Pool sizing lives in the DSN.** The server builds its pool with pgx's `pgxpool`, which reads pool parameters from the connection string: `pool_max_conns`, `pool_min_conns`, `pool_max_conn_lifetime`, and friends. There is no separate environment variable. When you scale replicas (`controllers.main.type: deployment`), remember the total connection count is `replicas × pool_max_conns` — budget it against the database's `max_connections`.

**Vector indexes** are `vchordrq` indexes on the memory and chunk embedding columns, created by the migration with `CREATE INDEX IF NOT EXISTS`. On a store restored or bulk-imported into a fresh database, the first boot (or the `pg_restore` itself) pays the index build; on a large corpus that is the slow step, not the data copy.

**What CI actually tests:** the sqlite backend runs in every `go test ./...`. The Postgres backend runs behind the `integration` build tag — a store conformance suite (`internal/store/postgres`) and the end-to-end server tests (`cmd/memini`) — against `ghcr.io/tensorchord/vchord-postgres` (currently pg18), enabled by `MEMINI_TEST_POSTGRES_DSN`. Plain Postgres with only pgvector, or other vector extensions, is not a tested combination.

## API keys: rotation means restart

`MEMINI_API_KEYS_FILE` is read **once, at boot**, with fail-loud validation (a malformed file refuses the boot, naming the offending entry). There is no live reload and no SIGHUP handler: editing the file on disk changes nothing until the process restarts. That is deliberate — the file is the GitOps-shaped source of truth, and a config change rolling the Deployment (or `systemctl restart memini`) is the apply step.

Consequences worth planning around:

- Rotating or revoking a file key = update the file (Secret), then restart. Until the restart, the old secret still authenticates.
- A file key that shares a name with a database key **shadows** it at auth time; the server logs a warning at boot listing shadowed keys.
- Keys created at runtime via `memini key` / the REST API live in the store, not the file, and need no restart — but they are not in Git either.

The full rotation ceremony (overlap window, client rollout, revocation) is in [access-control.md](../guides/access-control.md#step-5-the-rotation-ceremony).

## Troubleshooting: Dynamic Client Registration rejected (HTTP 404)

Someone on a Claude Code client reports that memini's MCP tools keep vanishing, and `/mcp` says:

> Failed to reconnect to plugin:memini:memini: Dynamic Client Registration rejected (HTTP 404): {}

**What it means, in one line: no valid bearer reached the server.** memini has never spoken OAuth, and none of this is an OAuth problem. The sequence is that a request to `/mcp` arrived without a token the server accepts, the server answered `401`, and the client did what MCP clients do with an unauthenticated endpoint — it tried OAuth discovery, POSTing Dynamic Client Registration to `/register` and fetching the `.well-known` metadata documents. memini implements no OAuth server behind those paths, so the visible error names the last thing that failed rather than the thing that broke. The `401` is the signal; the registration 404 is the echo.

The server answers those probes so the echo carries the diagnosis: `POST /register` and `GET` on `/.well-known/oauth-protected-resource`, `/.well-known/oauth-authorization-server`, and `/.well-known/openid-configuration` (plus the RFC 9728 path-suffixed variants) all return a JSON 404 whose message says memini does not use OAuth, that no valid bearer arrived, and where to look next. Claude Code surfaces that body verbatim, so on a current server the error text explains itself. A literal `{}` body means either an older server or something in front of memini answering on its behalf.

Two things this is _not_, anymore. Restarting the server no longer strands anyone: `/mcp` is served statelessly, so a stale `Mcp-Session-Id` from before the restart is ignored instead of 404'd, and rolling a Deployment no longer pushes every client through the reconnect path where this failure lives. And a client whose environment simply lacks `MEMINI_API_KEY` no longer deletes the stored credential the other sessions authenticate with — see the plugin's [tri-state retirement rules](../../plugin/README.md#retiring-the-stored-credential-is-a-three-state-decision).

Causes, in the order they are worth checking:

1. **The client's MCP header helper lost the bearer.** This is the common one, and it is entirely client-side: Claude Code ≥ 2.1.238 runs a plugin's `headersHelper` without inherited credential env vars, so the hooks stay authenticated (briefings and recall keep working) while MCP calls arrive with no `Authorization` at all. The user-visible tell is exactly that asymmetry — reads healthy, tools gone. Have them run `/memini:status`: a `cred-file-stale` warning or a `cred-file-only` note tells you which side of the mirror is empty. Full explanation and fix: [plugin/README.md § Claude Code 2.1.238 and credential env vars](../../plugin/README.md#claude-code-21238-and-credential-env-vars).
2. **A reverse proxy is stripping or rewriting `Authorization`.** Usually an auth-handling layer in front — oauth2-proxy, an ingress with its own auth annotation, or a leftover `proxy_set_header Authorization ""` in a copied template — consuming the header instead of passing it through. Bisect it with the same token against both paths: `curl -sS -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $MEMINI_API_KEY" https://memini.example.com/v1/self` versus the same request against `http://127.0.0.1:8080/v1/self` on the server itself. `200` on loopback and `401` through the proxy is a conclusive verdict on the proxy. The rest of the proxy configuration this page recommends — including the `/mcp` buffering and timeout settings that break the stream in subtler ways — is under [TLS and reverse proxies](#tls-and-reverse-proxies).
3. **The key is wrong, revoked, or rotated away.** `curl -sS -H "Authorization: Bearer <key>" https://memini.example.com/v1/self` from the operator's own machine settles it: a `401` means the server does not accept the token, full stop. Remember that keys from `MEMINI_API_KEYS_FILE` are read once at boot — editing the Secret without restarting leaves the old key working and the new one rejected, which presents to the user as exactly this error. See [API keys: rotation means restart](#api-keys-rotation-means-restart).

## Metrics topology

The Helm chart lays the surface out across three ports; the same split applies to any deployment shape:

| Port   | Listener              | Auth                                                     |
| ------ | --------------------- | -------------------------------------------------------- |
| `8080` | `MEMINI_HTTP_ADDR`    | REST `/v1` + MCP, bearer-gated when `MEMINI_API_KEY` set |
| `8081` | `MEMINI_UI_ADDR`      | Admin UI shell (credential-free; SPA signs in itself)    |
| `9090` | `MEMINI_METRICS_ADDR` | `/metrics`, **unauthenticated by design**                |

The `/metrics` semantics follow from where it is served:

- On a **dedicated port** (`MEMINI_METRICS_ADDR: ":9090"`), it is unauthenticated on purpose: the port is meant to stay in-cluster or behind a firewall, attached to no route or ingress, so the scraper needs no bearer token. Exposing that port publicly exposes your metrics — do not route it.
- On the **main port** (`MEMINI_METRICS_ADDR: ""`), `/metrics` sits behind the same bearer gate as everything else: when `MEMINI_API_KEY` is set, the scraper must send it.

The chart's ServiceMonitor wiring for both cases is in [deployment.md](deployment.md#servicemonitor); the reasoning behind the metrics/healthz asymmetry is in [api-keys.md](../api-keys.md#the-metricshealthz-asymmetry).

## Embedder health: metrics and alerts

Embed timeouts have several causes that look the same from a client: a cold or overloaded local model, a dropped connection, a hosted API rate limit, background jobs crowding out recalls. These series tell them apart. All of them count only calls that reached the backend (cache hits are excluded) and include time spent waiting behind memini's own concurrency caps.

| Series                               | Labels            | Meaning                                                                                                                                                                           |
| ------------------------------------ | ----------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `memini_embed_call_duration_seconds` | `class`, `result` | Latency histogram. `class` is `recall` (a recall query), `write` (a caller is waiting) or `background` (repair, backfill, dedup, promotion, import). `result` is `ok` or `error`. |
| `memini_embed_call_errors_total`     | `class`, `kind`   | Failures. `kind` is `timeout`, `connect`, `rate_limit`, `http_status`, `dims`, `canceled` (the caller went away) or `other`.                                                      |
| `memini_recall_breaker_state`        | `dependency`      | Recall circuit breaker for `embedder` and `reranker`: `0` closed, `1` open (recalls skip the dependency), `2` half-open (the next recall probes it).                              |
| `memini_recall_degraded_total`       | `reason`          | Recalls that fell back to keyword-only search.                                                                                                                                    |
| `memini_remember_degraded_total`     | `reason`          | Writes stored without a vector, waiting for repair.                                                                                                                               |

`GET /healthz?verbose=1` shows the last embedder error as `deps.embedder.last_error` with its time in `last_error_at`, next to `last_success`.

Alert recipes (Prometheus rules; tune the thresholds to your traffic):

```yaml
groups:
  - name: memini-embedder
    rules:
      # Recalls are running keyword-only because the embedder is being skipped.
      - alert: MeminiEmbedBreakerOpen
        expr: max_over_time(memini_recall_breaker_state{dependency="embedder"}[5m]) >= 1
        for: 5m
      # More than 5% of recall query embeds fail.
      - alert: MeminiRecallEmbedErrors
        expr: |
          sum(rate(memini_embed_call_errors_total{class="recall",kind!="canceled"}[10m]))
            / sum(rate(memini_embed_call_duration_seconds_count{class="recall"}[10m])) > 0.05
        for: 10m
      # p95 of a recall query embed is close to MEMINI_RECALL_EMBED_TIMEOUT (2s by default).
      - alert: MeminiRecallEmbedSlow
        expr: |
          histogram_quantile(0.95,
            sum by (le) (rate(memini_embed_call_duration_seconds_bucket{class="recall"}[10m]))) > 1
        for: 10m
      # The provider is rate limiting.
      - alert: MeminiEmbedRateLimited
        expr: sum(rate(memini_embed_call_errors_total{kind="rate_limit"}[10m])) > 0
        for: 10m
      # Vectorless writes are not being repaired.
      - alert: MeminiRepairBacklog
        expr: memini_repair_oldest_age_seconds{state="pending"} > 1800
        for: 15m
```

Reading the `kind` label when a report of "embed timeouts after a while" comes in:

- `timeout` on `recall` only, with `write` and `background` healthy: the model is slower than the 2 s recall budget, typically a cold start after idle or a queue behind background work.
- `connect`: the endpoint is down, or connections are being dropped between memini and it.
- `rate_limit`: a hosted API quota. Lower background pressure before raising timeouts.
- `http_status`: the endpoint answers with an error; `last_error` in verbose health has the status.
- `dims`: `MEMINI_EMBED_DIMS` does not match the model. Nothing else will fix it.

## Embedder settings by type

The defaults are meant to be safe for both a local model and a hosted API. What is worth changing depends on which you run.

| Embedder                                                                                                | What limits it                                                             | Settings to look at                                                                                                                                                                                                                                                                                                                       |
| ------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Local model serving one request at a time (Ollama, llama.cpp, a single TEI or Infinity instance on CPU) | Requests queue inside the model server; a cold model takes seconds to load | Keep `MEMINI_EMBED_BACKGROUND_CONCURRENCY=1`. Set `MEMINI_EMBED_MAX_CONCURRENCY` to 1 or 2 so recall bursts queue in memini rather than in the server. Lower `MEMINI_EMBED_MAX_BATCH` if one background batch takes longer than `MEMINI_RECALL_EMBED_TIMEOUT`. Raise `MEMINI_BACKGROUND_EMBED_TIMEOUT` if repairs time out on a slow CPU. |
| Local model with real parallelism (TEI or vLLM on a GPU with batching)                                  | GPU memory and batch size                                                  | Defaults. Raise `MEMINI_EMBED_BACKGROUND_CONCURRENCY` to 2-4 to drain a backlog faster.                                                                                                                                                                                                                                                   |
| Hosted API (OpenAI, OpenRouter and similar)                                                             | Requests and tokens per minute, network latency                            | Leave `MEMINI_EMBED_MAX_CONCURRENCY` at 0. Raise `MEMINI_EMBED_BACKGROUND_CONCURRENCY` only if the quota allows; watch `kind="rate_limit"`. If p95 recall embed latency is near 2 s from a distant region, raise `MEMINI_RECALL_EMBED_TIMEOUT` rather than accept keyword-only recalls.                                                   |

On a rate limit (HTTP 429, or a 5xx with `Retry-After`) memini fails the waiting recall or write at once, pauses background embedding for the advertised time (5 minutes at most per pause), and resumes on its own. Repairs wait out the pause without being parked.

## Keeping a local model loaded

Some local model servers unload a model that has been idle. Ollama does after 5 minutes by default; llama-server does when started with `--sleep-idle-seconds`. The next request then waits for the model to load, which takes longer than the 2 second recall budget and often longer than the 5 second write budget. The symptom is recalls that go keyword-only "after a while": the first recalls after a quiet period time out, three in a row open the circuit breaker, and for the next 20 seconds no recall tries the embedder at all, so nothing loads the model until the breaker's probe. In metrics this is `memini_embed_call_errors_total{class="recall",kind="timeout"}` in bursts that follow idle periods.

Two ways to fix it. Prefer the first when you control the model server:

1. **Stop the server unloading the model.** For Ollama, set `OLLAMA_KEEP_ALIVE=-1` on the server (a negative value keeps models loaded indefinitely; a duration such as `24h` also works). For llama-server, do not pass `--sleep-idle-seconds` (sleeping is off by default).
2. **Have memini keep it warm.** Set `MEMINI_EMBED_KEEPWARM_INTERVAL` below the server's idle limit, for example `4m` against Ollama's default 5 minutes. memini then sends a one-text embedding request whenever the embedder has gone that long without one. The request runs as background work: it waits for recall queries, counts against `MEMINI_EMBED_BACKGROUND_CONCURRENCY`, is bounded by `MEMINI_BACKGROUND_EMBED_TIMEOUT` (long enough for a cold load), and is not sent while a rate limit has background embedding paused.

Leave keep-warm off for a hosted API: there is nothing to keep loaded and every request is billed.

## Related

- [backup-restore.md](backup-restore.md) — before it matters.
- [upgrading.md](upgrading.md) — what breaks between versions.
