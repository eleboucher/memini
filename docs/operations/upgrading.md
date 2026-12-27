# Upgrading

What breaks between versions, and what to do about it.

memini treats removed configuration in two ways. Most removed variables are **ignored with a startup warning**: the server boots, but a value you were relying on silently stops applying. Two are **fatal**: the server refuses to boot at all, because booting as if they were never set would quietly change what your agents can see.

Start here if the server will not start.

## "My server will not start"

If the boot fails with a message like:

```
fatal: MEMINI_GLOBAL_NAMESPACE is set; the scope model changed: namespaces are now
always merged via the ancestor cascade, replacing the old opt-in global namespace...
```

then one of these two variables is still in your environment:

| Variable                  | What it used to do                                                       |
| ------------------------- | ------------------------------------------------------------------------ |
| `MEMINI_GLOBAL_NAMESPACE` | Merged one namespace read-only into _every_ namespace, store-wide.       |
| `MEMINI_TENANT_SHARED`    | Merged `<tenant>/_shared` read-only into every sibling under `<tenant>`. |

Both named the old **opt-in shared-scope model**. That model is gone. Namespaces now merge through an always-on **ancestor cascade**: a recall in `acme/phoenix/api` already reads `acme/phoenix` and `acme`, because interior namespaces _are_ the shared layer. See [scopes.md](../scopes.md), and [scopes.md#knobs](../scopes.md#knobs) for the replacement knobs (the boot-refusal message points there too).

The refusal is deliberate. Both variables expressed "these agents should also see this shared pool". Silently ignoring them would drop that expectation with no error, and your agents would quietly stop seeing memories they used to see. So the boot fails instead.

### Runbook

**1. Back up the store.** Everything below moves and tombstones data.

```sh
# sqlite
cp /data/memini.db /data/memini.db.bak

# postgres
pg_dump "$MEMINI_POSTGRES_DSN" > memini-backup.sql
```

**2. Dry-run the migration.** `memini migrate scopes` folds every namespace literally named `<prefix>/_shared` into `<prefix>`, moves link endpoints along with it, then runs a dedup pass against the target to collapse facts the merge just duplicated. It **defaults to a dry-run report**; there is no `--dry-run` flag, only a `--yes` to apply.

```sh
memini migrate scopes
```

Read the report. It lists each `FROM → TO` merge with the number of memories moved and the dedup clusters it would collapse. A bare `_shared` (no prefix) has no parent to merge into and is left alone, reported as a note.

**3. Apply it.**

```sh
memini migrate scopes --yes
```

The apply path needs a working embeddings endpoint (`MEMINI_EMBED_BASE_URL`) up front, because the post-merge dedup pass embeds as it goes. The command fails before touching anything rather than moving data and erroring mid-dedup. It is idempotent: once no `<prefix>/_shared` namespace holds memories, re-running finds nothing to do.

**4. Adopt the old global namespace.** `migrate scopes` does _not_ rewrite `MEMINI_GLOBAL_NAMESPACE` for you; it prints what to do and leaves the decision to you, because the right answer depends on who reads that pool. Say your old global was `shared/golang`:

- **Single operator.** Set `MEMINI_HOME=shared/golang` on the clients that read it. The home leg is merged read-only (durable tiers only) into every recall.

  `sh export MEMINI_HOME=shared/golang `

- **A team.** Add a read link per namespace that needs it. Links are stored in the store, so every client of that namespace inherits them with no client-side config.

  `sh memini link add acme/phoenix shared/golang memini link add personal/kit  shared/golang `

**5. Verify.**

```sh
memini doctor          # namespace mismatches and store health
memini namespace list  # namespaces and their memory counts
memini link ls         # every read link in the store
```

**6. Unset the variable** and restart.

```sh
unset MEMINI_GLOBAL_NAMESPACE MEMINI_TENANT_SHARED
```

### There is no deadlock

Worth saying explicitly, because it looks like there should be one: the fatal check is **not** in `config.Load()`. It lives in the two server-boot paths, `runServer` and `runMCP` (`cmd/memini/root.go`, `cmd/memini/mcp.go`), which call `config.FatalDeprecatedVars()` before loading config.

`memini migrate scopes` also calls `config.Load()`, and it separately reads `MEMINI_GLOBAL_NAMESPACE` so it can print the adoption instructions in step 4. If the refusal lived in `Load()`, the one command that fixes the problem could never run while the variable that triggers it was set.

So: **you can run `memini migrate scopes` with the variable still set.** In fact you should, so it can tell you what your old global was. Every one-shot CLI command (`migrate`, `doctor`, `reembed`, `namespace`, `link`, `export`) is unaffected. Only booting a long-running server (REST or MCP) refuses.

## The other removed variables

Nineteen more variables were removed without being fatal. They are **ignored**, and each one logs a warning at startup:

```
WARN deprecated configuration detail="MEMINI_FUSION_ALPHA is removed and ignored; ..."
```

That warning is the only signal. If you tuned one of these and never read your startup logs, your tuning stopped applying and retrieval behaviour changed under you. Grep your environment, your Compose file, and your Helm values for all of them.

### Renamed or collapsed

The three write-dedup score thresholds were three knobs for one decision. They collapsed into a single score plus an action:

| Removed                           | Replacement                                                                    |
| --------------------------------- | ------------------------------------------------------------------------------ |
| `MEMINI_WRITE_DEDUP_MIN_SCORE`    | `MEMINI_WRITE_DEDUP_SCORE` with `MEMINI_WRITE_DEDUP_ACTION=coalesce`           |
| `MEMINI_MERGE_HINT_MIN_SCORE`     | `MEMINI_WRITE_DEDUP_SCORE` with `MEMINI_WRITE_DEDUP_ACTION=hint` (the default) |
| `MEMINI_AUTO_SUPERSEDE_MIN_SCORE` | `MEMINI_WRITE_DEDUP_SCORE` with `MEMINI_WRITE_DEDUP_ACTION=supersede`          |

One threshold now decides _whether_ a write is a near-duplicate; `MEMINI_WRITE_DEDUP_ACTION` decides what happens when it is (`hint`, `coalesce`, `supersede`, or `off`).

### Now a fixed internal value

These are no longer configurable. The value in parentheses is what the code now uses unconditionally.

| Removed                         | Now fixed at                                                                                    |
| ------------------------------- | ----------------------------------------------------------------------------------------------- |
| `MEMINI_FUSION_ALPHA`           | `0.5` (a baked retrieval default; tune via the benchmark harness, not env)                      |
| `MEMINI_TEMPORAL_BOOST`         | `0.40`                                                                                          |
| `MEMINI_DEDUP_NEIGHBOURS`       | `20`                                                                                            |
| `MEMINI_DEDUP_MIN_CLUSTER_SIZE` | `2`                                                                                             |
| `MEMINI_CONSOLIDATE_QUEUE_CAP`  | `1024`                                                                                          |
| `MEMINI_NAMESPACE_HEADER`       | `X-Memini-Namespace` (the header name is fixed; clients and plugins all send this exact header) |

The two fixed retrieval ones are the ones to care about. If you had moved `MEMINI_FUSION_ALPHA` or `MEMINI_TEMPORAL_BOOST` off their defaults, your ranking has changed. There is no env knob to put it back; the way to influence these now is the benchmark harness under [`bench/`](../../bench).

### Raw semantic recall gating is enabled by default

`MEMINI_RECALL_MIN_SEMANTIC_SCORE` is now a live setting with a default of `0.46`, rather than an ignored variable. It gates the raw vector leg before keyword/vector fusion, preventing keyword overlap from restoring semantically weak candidates. Set it to `0` to preserve the old ungated behavior, or tune it for your embedding model. When query embedding fails or times out, the gate is skipped and recall still falls back to keyword-only search.

### Now always on

Behaviour that used to be opt-in (or opt-out) is now unconditional. Setting these does nothing.

| Removed                          | Now                                                                               |
| -------------------------------- | --------------------------------------------------------------------------------- |
| `MEMINI_REDACT_SECRETS`          | Secret redaction is always on.                                                    |
| `MEMINI_WRITE_DEDUP_FINGERPRINT` | Exact-restatement dedup is always on.                                             |
| `MEMINI_REINFORCE_SKIP_MARKERS`  | Always on.                                                                        |
| `MEMINI_EXTRACT_ON_WRITE`        | Use `MEMINI_DISTILL_ON_WRITE` for both LLM distillation and heuristic extraction. |
| `MEMINI_DISTILL_DROP_NO_FACT`    | Removed; episodic captures are always kept.                                       |
| `MEMINI_QUARANTINE_GARBLED`      | Removed; garbled-content downranking is no longer configurable.                   |

If you had _disabled_ one of these (say `MEMINI_REDACT_SECRETS=false`), it is now on and you cannot turn it off.

The full generated table lives in [configuration.md](../reference/configuration.md#removed-settings), which is generated from the code and is always current.

`MEMINI_DISTILL_ON_WRITE` is configurable again (default `true`). Set it to
`false` to keep episodic captures without building durable facts at write time.
Usage-driven promotion still runs independently.

## Long memories can now be searched past the embedding budget (opt-in)

`MEMINI_EMBED_MAX_ITEM_CHARS` bounds what a memory's vector can represent, not what it stores. Past it, text is kept and returned whole but vector recall cannot match it. Raising the budget moves that ceiling; `MEMINI_CHUNK_EMBED=true` removes it, by additionally embedding long memories in overlapping segments and merging those hits into recall.

It is off by default, and off is exactly the previous behaviour. On, it is purely additive: the whole-memory vector is unchanged and still searched, so enabling it can only add results — it never removes one, and never rewrites, merges, or tombstones a memory. Turning it back off restores the previous behaviour immediately, leaving unused rows behind.

Two things to know before enabling it:

- **Chunks are built in the background**, on `MEMINI_BACKFILL_INTERVAL`, not at write time. A long memory is many embedder round-trips, and doing that inside a write would blow `MEMINI_WRITE_EMBED_TIMEOUT` for exactly the writes this helps. So a long memory becomes fully searchable shortly after it is written, not instantly — its whole-memory vector works the entire time.
- **It costs embedder calls and rows**, once per long memory, plus a re-run after anything rewrites that memory's content. Memories at or under `MEMINI_CHUNK_MIN_CONTENT` are skipped entirely and cost nothing.

One limitation to know up front: `MEMINI_CHUNK_SIZE` and its siblings apply to memories chunked from that point on, not retroactively. A memory that already has chunks keeps the split it was built with, because the background loop looks for memories with no chunks rather than for memories chunked differently. Those chunks stay valid and keep serving recall at the old granularity, so retuning is safe, it just does not reach back. Plan on picking a size before a large corpus is chunked.

Existing memories are picked up by the same background loop — there is no migration step and no downtime. Both storage backends gain a table; a rollback to an older binary ignores it.

## Two truncation budgets are configurable again

`MEMINI_EMBED_MAX_ITEM_CHARS` and `MEMINI_RERANK_MAX_DOC_CHARS` were listed above as removed, fixed internally at `8000` and `2048`. **Both are settings again**, at the same defaults, so an upgrade changes nothing until you set one.

They came back because `MEMINI_EMBED_MAX_ITEM_CHARS` does not bound a payload — it bounds **what can be found**. Text past it is stored and returned whole, but the memory's vector covers only the prefix, so recall cannot match the rest. At a fixed `8000` that ceiling was unreachable, undiscoverable, and, on a backend with a larger context, pointless. If you store long memories, raise it toward your embedder's real window (`text-embedding-3-small` accepts 8191 tokens, roughly 32000 characters) and watch for the `embed: truncating over-long text` warning, which is now logged at WARN rather than DEBUG.

Do not set `MEMINI_EMBED_MAX_ITEM_CHARS=0` unless you are certain every memory fits your backend's context. It disables truncation entirely, and an oversized text is then rejected by the backend, stored without a vector, and retried by the backfill forever.

## Non-ASCII content now classifies and promotes like ASCII

Four length gates compared **bytes** while meaning characters. Because UTF-8 spends up to three bytes per CJK character, non-ASCII prose hit them at roughly a third of the nominal length. They now count runes.

If you write memories in a non-ASCII script, this fixes two silent losses:

- **Tier classification** (`MEMINI_CLASSIFY_MAX_CHARS`, 400): content that blew the ceiling on bytes fell back to the short-lived `working` tier and expired. It can now earn `semantic` or `procedural`.
- **Whole-content promotion** (`MEMINI_PROMOTE_WHOLE_MAX_CHARS`, 240): an eligible memory over 240 _bytes_ was never promoted however often it was recalled. The bound is now 240 characters.

Expect durable-tier volume to rise on non-ASCII deployments — that is the bug being fixed, not a regression. It cuts the other way in one narrow case: the 20-character floor was also byte-based, so a very short non-ASCII string that cleared 20 bytes but not 20 characters used to classify and no longer does. ASCII behaviour is unchanged at every boundary.

## Behaviour changes that are not variables

### MCP now normalizes the namespace header like REST

The MCP transport used to capture `X-Memini-Namespace` verbatim (trimming only surrounding spaces), while REST always canonicalized it (surrounding slashes stripped, `//` collapsed). The same client input could therefore address two different namespaces depending on the transport. MCP now normalizes exactly like REST.

If MCP-written memories seem missing after upgrading, the likely cause is a non-canonical namespace string that accumulated rows before the change — for example a static `MEMINI_NAMESPACE="team/proj/"` wired straight into an MCP header. `memini doctor` flags every stored namespace that is not in canonical form and prints the merge command; the fix is:

```sh
memini namespace move --from "team/proj/" --to "team/proj"
```

Official plugin installs are unaffected: the plugin resolves namespaces through the server handshake, which always produced canonical names.

Not every breaking change shows up as a removed variable. These change what the server does without changing what you configure.

### Hermes: removing or replacing a MEMORY.md / USER.md entry now deletes its mirror

The Hermes provider used to mirror only additions: an entry you later replaced or removed in Hermes stayed in memini. It now stores each mirrored entry under an id derived from its text, and on a replace or remove deletes the memory stored for the previous text. Entries mirrored by an earlier plugin version have server-generated ids, are not found, and stay as they are; delete those with `memory_forget` if you want them gone.

The same release caps the provider's automatic recall at 6 s per turn (Hermes drops a provider's prefetch after 8 s anyway). Tool calls keep `MEMINI_TIMEOUT_MS`.

### Durable memories now demote after 7 days

`MEMINI_DEMOTE_AFTER` shipped opt-in, defaulting to `0` (disabled). **Its default is now `168h` (7 days).** Older documentation, including the README, said `0`. It does not.

A durable (semantic or procedural) memory is demoted back to the episodic tier, inheriting the episodic TTL, when _all_ of these hold:

- it has never been recalled (`AccessCount == 0`),
- its importance is below `0.75` (raw importance — an LLM assessment does not confer immunity),
- its effective confidence is below the demotion floor (uncorroborated),
- it is not pinned,
- it was last updated more than `MEMINI_DEMOTE_AFTER` ago.

The intent is that low-quality durable debris (a bulk import, mostly) ages out on its own, while anything an agent actually recalled, marked important, or corroborated is kept. But if you were relying on durable meaning _permanent_, that changed. A never-recalled fact written 8 days ago is now episodic and on a 30-day clock.

Set `MEMINI_DEMOTE_AFTER=0` to restore the old behaviour, or raise it (for example `1440h`, 60 days) if you want the sweep but on a longer horizon.

### The periodic dedup pass no longer runs at boot

The background dedup job (`MEMINI_DEDUP_INTERVAL`, daily by default) used to run its first pass the moment the server started. It now waits 10 minutes (or one interval, if you set a shorter one), then repeats on the interval as before. A pass also reads the vectors already stored instead of re-embedding every live memory, so it only calls the embedder for memories that have no vector yet.

Nothing to configure. If you restart the server and look for the `dedup pass complete` log line straight away, it now appears 10 minutes later. `POST /v1/dedup` and `memini migrate scopes` still run immediately.

### Namespace moves commit in batches and can be re-run

`memini namespace move` and `POST /v1/namespaces/move` used to relocate a whole namespace in one transaction, which held the write lock for the entire move on a large namespace. They now move 500 memories per transaction, so other writes get through while a big move runs. `namespace split` batches the same way.

The trade is that a move is no longer all-or-nothing. If it fails or is interrupted partway, the batches already committed stay in the target namespace and the rest stay in the source; while it runs, a recall can see the namespace half moved. To finish an interrupted move, run the same command again: it moves whatever is left, then rewrites the namespace links, API-key bindings and pins that still name the source. That rewrite now also runs when the source holds no memories, which is what lets a re-run complete a move that was interrupted after its last batch.

### A new index is built on the first boot after upgrading

The maintenance jobs (the sweeper, `doctor`, `scrub`, `namespace split`, supersession repair) now walk a namespace one page at a time instead of loading it whole, and that walk needs an index on `(namespace, id)`. The server creates `idx_memories_namespace_id` on the `memories` table the first time it starts on this release, on both sqlite and Postgres.

Nothing to configure. On a large store the first boot takes a little longer while the index builds, and on Postgres writes to `memories` wait for it, as with the indexes earlier releases added. Downgrading is safe: an older release ignores the index, and you can drop it by hand if you want the space back.

### MCP is stateless now, and reads its headers per request

Two changes to how `/mcp` is served. Both take effect the moment you restart into the new version; neither has a variable to turn it off.

**MCP sessions no longer live in server memory.** The streamable-HTTP transport runs stateless, so restarting stops invalidating anything: an `Mcp-Session-Id` minted before the restart is ignored instead of being answered with "session not found", and connected agents are no longer pushed through a reconnect — the path where a client whose bearer has gone missing ends up in the OAuth-discovery dead end described in [production.md](production.md#troubleshooting-dynamic-client-registration-rejected-http-404). Rolling a Deployment is now uneventful for the clients attached to it.

The one visible consequence is on the other end of the endpoint: a bare `GET /mcp` — the standalone SSE stream a client may open for server-initiated messages — now answers `405` with `Allow: POST`. That is the spec-correct response from a stateless server, and it costs memini nothing, because memini is a tool-only server that never pushes on that stream. A strict client will log the 405 where it previously held an open connection. Tool calls (`POST /mcp`) are unaffected.

**`X-Memini-Namespace` and `X-Memini-Home` are now resolved per request**, instead of being frozen when the session was created. The old freezing was a bug: requests 2..N of a session inherited the first request's namespace, home, and identity, so a client that changed namespace mid-session kept writing to the old one, and a different valid key reusing a session ID inherited the first key's identity and read-only flag. If you have out-of-tree tooling that sets those headers only on the first request of a session, send them on every request — they now apply where they are sent.

### A query_rewrite recall now counts as one recall

A recall with `query_rewrite` runs the query and two or three rewrites, then fuses them. Each of those used to behave as its own recall: a memory several variants found had its `access_count` raised once per variant, the activity feed showed one recall event per variant, and a call that sent no `limit` returned every fused candidate instead of the default 10. One failing variant also threw away the others and fell back to the plain query.

Now the variants only gather candidates. The fused result is capped at the same limit as any other recall (10 when omitted, 100 at most), reinforced once, and logged as one event under the query the caller sent. A failed variant is left out and the rest are still fused. The event for a rewritten recall no longer lists hits a `min_rank_score` floor dropped inside a variant. Returned scores are unchanged.

### A failing embedder or reranker is skipped for 20 seconds

During an embedder outage every recall used to wait out `MEMINI_RECALL_EMBED_TIMEOUT` (2s) before falling back to keyword-only search, and every reranked recall waited out `MEMINI_RERANK_TIMEOUT` (10s). Now, after three recalls in a row fail on the query embed, recalls skip the embedder for 20 seconds and go straight to keyword-only search, still marked `degraded: "keyword_only"`. Then one recall tries the embedder again: if it answers, recall is back to normal; if not, another 20 seconds. The reranker gets the same treatment, with the same result a failed rerank already had. Both numbers are fixed. Nothing changes when `MEMINI_RECALL_EMBED_TIMEOUT=0`: an embed error still fails the recall. Writes and background jobs are not affected.

While the embedder is skipped, a query whose embedding is already cached is also answered keyword-only.

The embeddings client now retries a failing recall query once instead of six times. Writes and background jobs keep six.

### A failed relevance-gated rerank is now reported as degraded

With `MEMINI_RERANK_MIN_SCORE` set, a reranker that fails or times out returns no results on purpose, so the gate is never bypassed. That empty result used to look exactly like "nothing matched". It now carries `degraded: "rerank_unavailable"` and a note, on REST and MCP, and the activity feed shows the recall as degraded. `memini_recall_degraded_total` gains the reasons `rerank_error` and `rerank_timeout`. A reranker that answers "nothing is relevant" is still a healthy empty result. Clients that only check for `keyword_only` should treat any `degraded` value as "incomplete".

### Secret redaction catches JSON-shaped pairs and spares token counts

The key/value redaction rule now matches a quoted key, so `"password":"..."` and `"api_key": "..."` are scrubbed the same way `password=...` always was. Stripe-style keys (`sk_live_`, `rk_live_`, `sk_test_`) are scrubbed wherever they appear, and tags are scrubbed along with content, summary and metadata.

In the other direction, keys that only name a count or a component are no longer treated as secrets: `max_tokens: 4096`, `tokenizer=...`, and plural `tokens` / `secrets` keys keep their values. The exemption is by key name only — `password: 12345678` is still redacted.

A local `memini import` now applies the same redaction before it embeds a record rather than only before it stores it, so a secret in an imported file no longer reaches the embedding endpoint. It also strips invalid UTF-8 and control bytes from imported text, as the write API always has; a record with nothing left after that is reported as an error instead of being stored.

This applies to new writes. Text that was already stored with `[REDACTED]` in place of a harmless value cannot be restored, and rows written before the upgrade are not re-scanned.

### LLM consolidation only acts on the memories it was shown

A consolidation decision is now checked before it is applied. An `update` or `supersede` that names a memory the model was not offered as a candidate is discarded, as is a merged text far longer than the two memories it merges; linked IDs outside the offered set are dropped. A discarded decision stores the new memory unmerged and counts under the existing `error` consolidation result, with a warning in the log.

The prompt itself is bounded too: at most 10 candidates are offered (the two search legs used to add up to as many as 20), drawn alternately from the vector and keyword legs, and each candidate's text is cut to 2000 characters. A candidate that was cut can still be superseded or linked, but an `update` into it is discarded, because the merge would have been written without seeing the whole memory. That is not counted as an error: it has its own `skipped_truncated` result in `memini_consolidate_results_total` and is logged at debug level.

A consolidation `update` rewrites the target memory in place. It now also writes an `update` event to the activity log (when `MEMINI_ACTIVITY_LOG` is on, the default) whose detail carries `consolidated: true` and `prior_content`, the text that was replaced, so the earlier wording stays recoverable for as long as the event is retained. These merges did not appear in the activity feed before. The replaced text does not outlive the memory: when the memory is removed for good (a forget, a namespace delete, an expiry sweep, the purge of a superseded memory) `prior_content` is removed from its events in the same transaction, and the events themselves stay. A superseded memory that can still be restored keeps it until that purge.

### A failed distillation is retried instead of losing the captures

When the distiller call failed (a timeout, a provider error, a reply cut off at the token limit), the captures in that batch used to stay marked as promoted and never produced facts. They are now released and picked up by the next promoter pass even if they were never recalled, up to three attempts in total; after the third failure they are left marked, with a warning in the log. The attempt count is kept on the capture as `metadata.distill_retry`. This covers the periodic promoter, distill-on-write and the per-session distill batcher alike. The retries run on the promoter's schedule, so they need `MEMINI_PROMOTE_INTERVAL` to be enabled.

Each capture's text is cut to 8000 characters in the distill prompt, and a reply that hit the model's max-tokens limit is reported as `response truncated at the max-tokens limit` rather than as a JSON decode error. If you see that message, raise the LLM max-tokens setting.

### Fewer importance-assessment calls, and one bad batch no longer blocks the rest

Async consolidation already asked the model for an importance score but kept it only when it merged two memories. It now keeps the score for memories it stores as new or as a replacement too, so the importance-assessment job (`MEMINI_ASSESS_INTERVAL`) has fewer rows left to rate and makes fewer LLM calls. Rows whose importance the writer chose are still never rated.

The assessment job itself used to abandon the whole pass when its first batch failed. Because it works oldest-first, a batch the model could not answer was retried first on every pass and nothing behind it was ever rated. A failed batch is now skipped and the pass continues; it stops early only after three failed batches in a row, which is taken to mean the provider is down. The interval and batch sizes are unchanged.

### A wrong `MEMINI_EMBED_DIMS` is now reported as such

When the embeddings endpoint returns vectors of another width than `MEMINI_EMBED_DIMS`, the store was never corrupted (mismatched vectors are rejected), but the symptom was misleading: the boot log said the endpoint was "unreachable", and the repair worker kept re-embedding the affected memories. Now:

- the boot log names the mismatch with the configured and returned widths, and `GET /healthz?verbose=1` shows it as the embedder's `last_error`;
- memories waiting for a vector are parked on this error instead of being retried, and the hourly repair sweep re-arms them once the configuration is fixed and the server restarted;
- on Postgres, a boot warning says so when the `memories` table was created at another width than `MEMINI_EMBED_DIMS` (SQLite already refuses to open in that case).

The server still starts and serves keyword-only recall, as before. Set [`MEMINI_EMBED_DIMS_STRICT=true`](../reference/configuration.md#memini_embed_dims_strict) to make it refuse to start instead; an endpoint that is merely unreachable never stops the boot.

### MCP tool calls now honour `MEMINI_REQUEST_TIMEOUT`

A tool call over `/mcp` used to run with no deadline, so a hung embedder or LLM held the call open for as long as the client was willing to wait. Each call is now bounded by [`MEMINI_REQUEST_TIMEOUT`](../reference/configuration.md#memini_request_timeout) (default 60s), the same limit `/v1` requests already had, and a call that runs out of time returns a tool error naming the timeout.

If `memory_answer` regularly rides a slow LLM past 60s over MCP, raise `MEMINI_REQUEST_TIMEOUT`; `0` removes the limit on both surfaces. The stdio transport (`memini mcp`) is not affected.

### An instance with no API key refuses browser writes from other origins

With no credential configured (no `MEMINI_API_KEY`, keys file or named key), `/v1` accepts unauthenticated requests. Until now that included a `POST` sent by any web page open in a browser that could reach the port, so a page on another site could write to or delete from a local instance. Those requests are now answered `403`.

Nothing changes for `curl`, the SDKs, the plugins or any other non-browser client: they send neither `Origin` nor `Sec-Fetch-Site`, and such requests are always accepted, with or without a `Content-Type`. Reads (`GET`), the admin UI on the main port or on `MEMINI_UI_ADDR`, and every request carrying a valid API key are unaffected too. `/mcp` is unchanged.

You are affected only if a browser page served from a different origin writes to an instance that has no API key, or if a reverse proxy rewrites `Host` in front of such an instance and the browser sends no `Sec-Fetch-Site` header (browsers omit it over plain HTTP to any host but localhost). List those origins in [`MEMINI_TRUSTED_ORIGINS`](../reference/configuration.md#memini_trusted_origins), for example `MEMINI_TRUSTED_ORIGINS=https://ui.example.com`, or configure an API key. `MEMINI_CROSS_ORIGIN_PROTECTION=false` restores the old behaviour.

### New embedder metrics and the time of the last dependency error

Additive; no existing series or label changed. `memini_embed_call_duration_seconds{class,result}` and `memini_embed_call_errors_total{class,kind}` split embedding calls that reach the backend by who is waiting (`recall`, `write`, `background`) and by failure kind (`timeout`, `connect`, `rate_limit`, `http_status`, `dims`, `canceled`, `other`). `memini_recall_breaker_state{dependency}` reports the recall circuit breakers (0 closed, 1 open, 2 half-open). `GET /healthz?verbose=1` gains `last_error_at` beside each dependency's `last_error`. Alert recipes are in [production.md](production.md#embedder-health-metrics-and-alerts).

### Background embedding stands aside for recall

Default behaviour change. Repair, backfill, dedup, promotion, import and reembed now share a concurrency cap of their own on the embeddings backend, `MEMINI_EMBED_BACKGROUND_CONCURRENCY` (default `1`), and each background request waits, for at most 2 seconds, while a recall query is in flight. Before, every job sent requests with no ordering, and on a backend that serves one request at a time a recall query queued behind one request per job until its 2 second budget ran out.

Recall queries and writes are not capped by this; they behave as before unless you set `MEMINI_EMBED_MAX_CONCURRENCY`. What you may notice: a large backlog (a long outage, a first chunk backfill, `memini reembed`) drains one request at a time. On a hosted API that serves requests in parallel, raise `MEMINI_EMBED_BACKGROUND_CONCURRENCY`; `0` removes the cap and restores the old behaviour apart from the brief wait for recall queries. A background request already sent is not taken back, so on a slow single-request backend a recall can still wait for the one in flight: lower `MEMINI_EMBED_MAX_BATCH` if that request is longer than your recall budget.

### Connections to the embedder, reranker and LLM are retired sooner and checked while idle

Default behaviour change. The three outbound clients now share one connection policy: an idle connection is closed after 30 seconds (it was Go's 90 seconds for the embedder and the LLM, and 4 seconds for the reranker), connecting is bounded at 5 seconds for the TCP dial and 5 seconds for the TLS handshake (30 and 10 before), TCP keep-alive probes start after 15 seconds of silence, and HTTP/2 connections are pinged after 15 seconds of silence and dropped if the ping is not answered within 5.

This targets requests that hang because they were written to a connection the far side or a NAT, proxy or load balancer had already dropped. There is deliberately no timeout on how long an established connection may take to answer, so a slow or cold model is not cut off; `MEMINI_RECALL_EMBED_TIMEOUT`, `MEMINI_WRITE_EMBED_TIMEOUT`, `MEMINI_BACKGROUND_EMBED_TIMEOUT` and `MEMINI_LLM_TIMEOUT` still decide that.

The idle lifetime is [`MEMINI_BACKEND_IDLE_CONN_TIMEOUT`](../reference/configuration.md#memini_backend_idle_conn_timeout), 30 seconds by default (the reranker client used 4 before). llama-server and uvicorn-based servers close idle sockets after about 5 seconds; embedding and rerank requests now carry an `X-Idempotency-Key` header, which lets the HTTP client resend one that landed on a connection the server had just closed, so those servers work with the default. LLM calls are not resent this way. Lower the setting only if you still see failures on reused connections.

### A rate-limited embedder fails the waiting caller at once and pauses background work

Default behaviour change. When the embeddings endpoint answers 429 (or a 5xx with `Retry-After`):

- A recall query or a write made under an embed budget (`MEMINI_RECALL_EMBED_TIMEOUT`, `MEMINI_WRITE_EMBED_TIMEOUT`, both set by default) is no longer retried. The recall goes keyword-only and the write is stored and repaired later, straight away. Before, the client slept for `Retry-After` (up to two minutes) or backed off inside the budget, so the caller usually waited the full 2 or 5 seconds and then reported a timeout.
- Background embedding (repair, backfill, dedup, promotion, import, reembed) stops for the advertised `Retry-After`, at most 5 minutes at a time, then tries again. A repair that meets the limit is put back for that long and is never parked because of it. With no `Retry-After` header, background calls keep the previous retry with backoff.
- Rate-limit answers do not count toward the recall circuit breaker. They come back at once, so skipping the embedder would save nothing, and an open breaker would keep recalls keyword-only for 20 seconds after the limit lifted. Recall queries and writes are still sent during a background pause: the limit that stopped a large batch may not apply to one short text.

With a budget set to `0`, where an embed error fails the request, a rate limit is still retried as before, except that the client no longer sleeps toward a `Retry-After` that ends after the request's own deadline. These failures show up as `memini_embed_call_errors_total{kind="rate_limit"}`; settings per embedder type are in [production.md](production.md#embedder-settings-by-type).

### Optional keep-warm for embedders that unload an idle model

New setting, off by default: `MEMINI_EMBED_KEEPWARM_INTERVAL`. When set, memini sends a one-text embedding request whenever the embedder has gone that long without a request, so the model stays loaded. See [production.md](production.md#keeping-a-local-model-loaded) for when to use it and for the alternative of configuring the model server.

### Vectorless writes are repaired within a minute of the embedder coming back

Default behaviour change, no setting. During an embedder outage the repair worker used to try every queued memory on its own schedule, so each one failed its way into a backoff that doubles from 5 seconds to 30 minutes and, after 12 attempts, was parked for an hour. After a long outage the queue could take an hour or more to drain. Now the first repair that cannot reach the embedder (connection error or timeout) stops the drain: the worker leaves the other memories untouched, probes the embedder itself with a tiny request (after `MEMINI_REPAIR_POLL_INTERVAL`, doubling up to one minute), and resumes as soon as a probe is answered, with the whole queue due at once. Repairs run as background embedding, so they stand aside for recall queries while they drain.

What you may notice: during an outage the embedder sees one small probe a minute instead of repeated attempts per memory and `memini_repair_results_total{result="parked"}` no longer climbs because of an outage.

### `memini backfill` is deprecated

`memini backfill` (the pre-0.0.11 recovery that seeds a confidence on durable memories that have none) is no longer listed in `memini --help` or the CLI reference, and prints a deprecation notice each time it runs. It still works and its output is unchanged; it will be removed in a later major release. `memini doctor --fix --yes` runs the same seeding as one step of a wider remediation (it also splits catch-all pools, purges expired memories, scrubs junk, demotes stale durable memories and deduplicates), so it is not a like-for-like replacement if the seeding is all you want. A script that parses the command's standard error will see the extra line.

### The scan for memories written before 0.7.16 runs once a day once it finds nothing

Releases before 0.7.16 marked a memory stored without a vector only in its metadata. The repair sweep (every `MEMINI_BACKFILL_INTERVAL`, one minute by default) looked for that mark in every namespace on every tick, which reads the whole store when there is nothing to find. Now a sweep that finds no memory carrying the mark records the time in the store's `meta` table (key `repair_adopt_clean_at`), and sweeps skip the scan until that record is 24 hours old. Servers sharing a Postgres database share the record.

Nothing changes for memories written through the API by 0.7.16 or later: they carry their repair state from the moment they are written and are retried within the minute, as before. Two cases can now wait up to 24 hours where they used to be picked up within a minute. One is a memory written without a vector by a server older than 0.7.16, running against the same database during an upgrade or after a downgrade; it stays findable by keyword in the meantime. The other is a memory imported from an export that still carried the mark: it is imported with a vector and is fully searchable, but `memini doctor` counts it as awaiting one until the scan next runs. These two cases are why the scan still runs daily instead of stopping for good. An older release ignores the new key.

### The periodic dedup pass searches only from new and changed memories

The periodic dedup pass (`MEMINI_DEDUP_INTERVAL`) used to run one vector search per live memory on every pass. It now records, in the store's `meta` table under the key `dedup_watermark`, a hash of each memory it searched from and found no near-duplicate of, and later passes search only from memories that are not recorded: new and changed ones, and the survivor of each cluster it merged. The first pass after upgrading, or after the dedup settings, the embedding model name or the embedding width change, still searches from every memory. The record takes about 11 bytes per memory.

What a pass tombstones is meant to be the same as before. The hash covers a memory's id, tier, content, updated-at, repair state and authorship rank, so any write, restore or move is noticed whichever server made it, and a memory without a stored vector is never recorded. Three cases are not detected: vectors rewritten in place for unchanged content under the same model name; on Postgres, a pair the approximate vector index missed, which a reindex or a change of `MEMINI_POSTGRES_VCHORD_PROBES` or `MEMINI_POSTGRES_VCHORD_LISTS` does not bring back; and a pair hidden because one memory had more near-duplicates of a different authorship than a search returns (20). The one-shot dedup (`POST /v1/dedup`, `memini doctor --fix`, the pass after `memini import`) is unchanged and always searches from every memory. Deleting the `dedup_watermark` row forces a full pass.

### The default SQLite path is a per-user data directory when no `memini.db` is in the working directory

Only when `MEMINI_SQLITE_PATH` is unset. If you set it, nothing changes.

Before, an unset path meant `memini.db` in whatever directory the process was started from, so starting memini from another directory opened another, empty database. Now:

- If a `memini.db` file exists in the working directory, it is still used, exactly as before. Each process that opens it logs one line saying so, with the two ways to make the choice permanent: set `MEMINI_SQLITE_PATH` to the file's absolute path, or stop memini and move `memini.db` (with `memini.db-wal` and `memini.db-shm` if present) to the data directory below.
- Otherwise the database is `memini/memini.db` under `$XDG_DATA_HOME`, or under `~/.local/share` when that variable is unset or not an absolute path. The same layout is used on macOS. The directory is created on first use.
- With no home directory to resolve (no `HOME`, as in a bare system service), the old working-directory default still applies.

Every command resolves the path the same way: the server, `memini mcp`, `doctor`, `import`, `export`, `migrate` and the rest.

What to check: if you ran memini with no path set from several directories, each has its own `memini.db`, and each keeps being used from its own directory. A directory with no `memini.db` now opens the shared data-directory store instead of creating a new empty one there.

The container image sets `MEMINI_SQLITE_PATH=/home/nonroot/memini.db`, the path it already used, so a container's data does not move. The one exception: a container started with another working directory (`docker run -w`, or `workingDir` in a pod spec) and no `MEMINI_SQLITE_PATH` kept its database as `memini.db` in that directory; set `MEMINI_SQLITE_PATH` to that file before upgrading. The Helm chart already set `/data/memini.db`.

## Changed defaults

### Per-prompt recall injects up to 5 memories instead of 3

`recall_limit` now defaults to `5` in the server's client settings and in every plugin's built-in fallback. Plugins that read their settings from the server get the new value without an update; the Open WebUI filter and tool take it from their own valves when you update them. A `recall_limit` you set yourself still wins.

On the coding-agent bench corpus with qwen3-embedding-0.6b, the plugin request returned a right memory for 96.7% of answerable questions instead of 93.4%, and the mean injection grew from 103 to 126 estimated tokens. More superseded memories came along: 45 questions instead of 42. The 250-token budget (`inject_recall_max_tok`) is unchanged, so with long memories fewer than 5 fit. Where that budget is `0` or not supported (Open WebUI), the injection can grow by two whole memories.

To keep the old limit, set `MEMINI_CLIENT_DEFAULTS='{"recall_limit":3}'` on the server.

### Recall puts a reported change above what it changed

When a recall returns both an old fact and a newer one that says it changed ("was raised from 3s to 10s", "no longer", "now defaults to"), the newer one now comes first. Before, either could be on top. The results and their scores stay the same, only the order moves, so scores are not always descending and a token budget may keep the newer memory where it used to keep the older. It applies to memories the length of a single fact that share at least half their words, in English wording only, and a captured turn never moves above a memory the agent wrote. A `query_rewrite` recall re-orders each variant's results, but the merge of the variants then sets the final order.

On the coding-agent bench corpus with qwen3-embedding-0.6b and no reranker, saved through the normal write path, the outdated fact was above its replacement 6 times instead of 19 and a right memory came first for 66.9% of answerable questions instead of 60.9%. That corpus holds only 17 replaced facts. LoCoMo results did not move. With a cross-encoder reranker the outdated fact is also on top less often, but the gain in first place was too small to tell from noise.

[`MEMINI_RECALL_NEWER_FIRST=false`](../reference/configuration.md#memini_recall_newer_first) restores the previous order.

### Keyword search handles every script and, on SQLite, skips stopwords

Keyword queries used to keep only the letters a to z and digits: "café" was searched as "caf", and a query in Cyrillic, Greek, Chinese or Japanese matched nothing. Both backends now search whole words in any script. Nothing is reindexed, since the stored indexes already held these words. Text written without spaces, such as Chinese and Japanese, is indexed as unbroken runs, so a query finds a memory only when it contains the same run.

On SQLite, English stopwords ("the", "is", "what") are now left out of the keyword query, as Postgres already did, unless the query holds nothing else. The order of keyword results, and with it some recall results, changes. On LoCoMo turn-level questions this put a right memory in the keyword top 5 for 62.2% of questions instead of 58.9%, and made no significant difference on LoCoMo sessions or the coding-agent set.

### MCP recall, briefing and list have a token budget of 20000

[`MEMINI_MCP_MAX_TOKENS`](../reference/configuration.md#memini_mcp_max_tokens) now defaults to `20000` instead of `0`. When a `memory_recall`, `memory_briefing` or `memory_list` call passes no `max_tokens` of its own, items past 20000 estimated tokens are dropped whole and counted in the result's `omitted` field. The first item always ships, and a briefing's handoff pointers are never dropped. A result that fits is unchanged, and carries no `omitted` field, as before. REST is unaffected.

To keep the old behaviour, set `MEMINI_MCP_MAX_TOKENS=0`.

Who notices: an agent whose call returns many long memories. A result made of distilled facts is far below the budget. A result made of captured turns at the client's default length caps fits at twenty items (the default limit of `memory_list`) and is cut after twenty-two. A memory longer than that, such as an imported document or a long `memory_remember`, is cut sooner: after the first item, everything past the budget is dropped, so one long memory ranked second can drop everything after it. The agent can page `memory_list` with `offset`, or pass a larger `max_tokens`. What the plugins inject (the session briefing and per-prompt recall) and the plugins' own `memory_*` tools go through REST, so they do not change.

This value was chosen by arithmetic, not by a benchmark:

- The estimate is `ceil(words × 4 / 3)` per item, over the whitespace-separated words of its content, plus 10 per item.
- Typical memories: across the 206 hand-written notes of the coding-agent bench corpus (`bench/data/codingagent_v1.json`), an item costs 42 estimated tokens at the median and 78 at most. The largest default result, 20 items, costs at most 20 × 78 = 1560.
- Captured turns: the client caps a turn at 1000 user and 3000 assistant characters by default. At six characters per word (the bench notes average 7.5, so this errs high), that is about 670 words, or 903 tokens with the overhead. Twenty of them, a default-sized list, cost about 18060 and fit; the budget was set above that so no default-sized result is cut.

What the budget does not bound: the first item, which always ships whatever its size; content with few spaces (minified JSON, base64, Chinese or Japanese text), which the word count prices far below its real size; and everything around the content. Every MCP tool result carries its output twice, as structured content and as a JSON copy in a text block, with ids, dates and other fields, so what a host receives is more than twice the estimate.

### Postgres keyword search ranks with BM25

On Postgres the keyword half of recall now scores matches with BM25 instead of `ts_rank`: a word few memories in the namespace contain counts for more than one most of them do, as on SQLite. It runs on the existing full-text index, so there is no extension to install, no migration and nothing stored. Pods running different versions can share a database during a rollout.

- **The order of keyword results changes**, and with it some recall results.
- **To keep the old ranking**, set [`MEMINI_POSTGRES_KEYWORD_RANK=ts_rank`](../reference/configuration.md#memini_postgres_keyword_rank). `ts_rank_cd`, Postgres's cover-density ranking, is still available too.
- **[`MEMINI_POSTGRES_KEYWORD_RANK_NORMALIZATION`](../reference/configuration.md#memini_postgres_keyword_rank_normalization) needs one of those two functions.** If you set it and relied on the default function, the server now refuses to start until you also set `MEMINI_POSTGRES_KEYWORD_RANK=ts_rank` or remove it.
- **The consolidation gate can let more writes through.** Only when a namespace holds no embedded durable memory does [`MEMINI_CONSOLIDATE_MIN_SCORE`](../reference/configuration.md#memini_consolidate_min_score) compare against a keyword score. `ts_rank` scores stay below about 0.1, so the default of 0.3 stopped those writes; a BM25 score is about 1 for a memory holding every word of the new one, so near-duplicates now reach the LLM.

Measured with Postgres keyword results fused with all-MiniLM-L6-v2 or bge-small-en-v1.5 vectors at the default weight and no semantic floor, a right memory was in the top 5 for 66.5% / 69.2% of LoCoMo turn-level questions (`ts_rank`: 62.7% / 66.4%) and 90.3% / 92.4% of session-level ones (86.2% / 90.2%). On the coding-agent set the two were level. This covers fusion only, not the ranking steps after it. To compare on your own data, run the benchmark once per setting, with a separate `-out` directory each:

```sh
go run -tags bench ./cmd/bench -backend postgres -suite locomo -data ./locomo.json -k 5,10 -out results-bm25
go run -tags bench ./cmd/bench -backend postgres -suite locomo -data ./locomo.json -k 5,10 -out results-ts_rank \
  -pg-keyword-rank ts_rank
```

## Planned default changes

Nothing in this section has changed yet. These defaults may change in a later release; try the new value early or pin the current one. Each needs evidence of a gain first, so none has a date. When one is scheduled, the release before it will say so at boot and here. The first measurements, made with three embedding models (all-minilm, nomic-embed-text and bge-m3), found no gain for any of the three; the last column says what they showed.

| Possible change                                 | Try it today                                                                                                                        | Keep today's behaviour after the change | Evidence still needed                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| ----------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Anchored ranking becomes the default            | [`MEMINI_RANKING_MODE=anchored`](../reference/configuration.md#memini_ranking_mode)                                                 | `MEMINI_RANKING_MODE=legacy`            | On the coding-agent corpus with SQLite, anchored ranking kept recall@5 the same and lowered MRR with every model: 70.2% to 68.8% (all-minilm), 72.3% to 68.8% (nomic-embed-text), 72.0% to 68.9% (bge-m3). On Postgres it found one or two more relevant memories out of 166 questions with the two small models and lowered MRR by about half a point; with bge-m3 it found fewer (recall@5 88.6% to 88.0%) and lowered MRR from 72.4% to 69.3%. Not scheduled. A gain on a larger corpus would be needed, and calibrated values for the anchored injection floor and keyword gate |
| The strict no-LLM extractor becomes the default | [`MEMINI_EXTRACT_STRICT=true`](../reference/configuration.md#memini_extract_strict)                                                 | `MEMINI_EXTRACT_STRICT=false`           | On the 5,882 turns of LoCoMo, the default extractor took 48 facts, most of them small talk under a wrong label, and strict mode took none; recall over all ten conversations was the same with either (66.2% recall@5 with bge-m3). On 40 short coding-agent turns neither extracted anything. Not scheduled. A gain on long captured coding-agent turns would be needed                                                                                                                                                                                                            |
| The consolidation gate default rises from `0.3` | [`MEMINI_CONSOLIDATE_MIN_SCORE`](../reference/configuration.md#memini_consolidate_min_score) set to a value between `0.5` and `0.6` | `MEMINI_CONSOLIDATE_MIN_SCORE=0.3`      | The sweep in `bench/README.md` found no value that saves calls on all three models without letting real updates through unconsolidated: 0.5 saves 20 of 28 calls with all-minilm and none with nomic-embed-text or bge-m3. Not scheduled                                                                                                                                                                                                                                                                                                                                            |

Setting the "keep" value now is safe: it is today's default, so it changes nothing until the default moves.

Two defaults are not planned to change.

**Distilling on write stays on.** [`MEMINI_DISTILL_ON_WRITE`](../reference/configuration.md#memini_distill_on_write) keeps its default of `true`. The one recorded test found it extracted nothing, but on a corpus that was already written as facts; it stays on until a benchmark on turn-shaped captures says otherwise.

**The importance-assessment job keeps running whenever an LLM is configured.** Its output, `assessed_importance`, is read in these places:

- Every memory returned by the REST API and the MCP tools carries `assessed_importance`. This is on the default path: a client that reads the field would stop seeing it on memories the consolidator did not rate.
- With a reranker configured (`MEMINI_RERANK`, off by default), the importance reserve (`MEMINI_RECALL_IMPORTANCE_RESERVE`, default `2`) keeps reranker slots for memories whose assessed importance is at least `MEMINI_RECALL_IMPORTANCE_MIN`.
- With `MEMINI_ASSESSED_SALIENCE_WEIGHT` above its default of `0`, the assessment feeds salience, which recall's quality term, short-term cap eviction and the dedup pass's choice of survivor all use. At `0` those read the stored importance only.
- Demotion never reads it; it uses the stored importance.

Because the field is visible through the API in a default configuration, stopping the job by default would be a visible change. To stop it yourself and save its LLM calls, set [`MEMINI_ASSESS_INTERVAL=0`](../reference/configuration.md#memini_assess_interval).

## New opt-in settings

Each of these is off, or set to the value that was built in, until you change it. Leaving them unset keeps the behaviour of the previous release.

### The vector/keyword fusion weight is a setting

Recall fuses its vector and keyword results with a fixed weight of 0.5 each. That weight is now [`MEMINI_RECALL_FUSION_WEIGHT`](../reference/configuration.md#memini_recall_fusion_weight), the vector leg's share, default `0.5`. Unset, recall ranks exactly as before. No other value has been benchmarked.

### Anchored ranking mode

[`MEMINI_RANKING_MODE`](../reference/configuration.md#memini_ranking_mode) defaults to `legacy`, which is the ranking of the previous release. `anchored` scores recall results on a fixed scale instead of relative to the other candidates; [How recall works](../how-it-works/recall.md#anchored-ranking-mode-opt-in) describes it. On the coding-agent bench corpus it kept recall@5 the same and lowered MRR with all three embedding models tried (see [Planned default changes](#planned-default-changes)), so treat it as experimental.

Scores mean something different in anchored mode and are much lower, so thresholds do not carry over:

| Threshold                                                                                 | Legacy                                                     | Anchored                                                                                                                                       |
| ----------------------------------------------------------------------------------------- | ---------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------- |
| Server fused-score floor                                                                  | `MEMINI_RECALL_MIN_SCORE` (default `0.1`)                  | [`MEMINI_ANCHORED_MIN_SCORE`](../reference/configuration.md#memini_anchored_min_score) (default `0`); `MEMINI_RECALL_MIN_SCORE` is ignored     |
| Semantic floor                                                                            | `MEMINI_RECALL_MIN_SEMANTIC_SCORE` gates raw vector scores | Unchanged, and it is also the zero of the score scale                                                                                          |
| Per-call `min_score` and `min_rank_score`                                                 | Compared with the relative score                           | Compared with the anchored score as sent; the server does not translate them                                                                   |
| Injection floor pushed to plugins (`inject_recall_min_score`, `inject_pretool_min_score`) | Built-in default `0.5`                                     | Built-in default becomes [`MEMINI_ANCHORED_INJECT_MIN_SCORE`](../reference/configuration.md#memini_anchored_inject_min_score) (default `0.05`) |

Plugins take their injection floor from the handshake and send it back with each recall, so existing plugin releases pick up the anchored floor without an update. Three things are not translated and need your attention before you switch the mode on:

- A floor you set yourself, in the global client defaults (`MEMINI_CLIENT_DEFAULTS` or the admin UI), on an API key, or as `MEMINI_INJECT_RECALL_MIN_SCORE` / `MEMINI_INJECT_PRETOOL_MIN_SCORE` in a plugin's environment, still wins and is still on the legacy scale. A value like `0.5` there blocks nearly every injection in anchored mode. Remove it or lower it.
- A plugin that cannot reach the handshake falls back to its own built-in `0.5`, so it injects nothing until the handshake succeeds.
- The admin UI's defaults editor and `GET /v1/settings/defaults` still show `0.5` as the built-in default for both floors in either mode. That is deliberate: the editor saves any value that differs from its built-in default as your choice, which would pin the mode's floor permanently. `GET /v1/self` and the handshake show the value in effect.

The `0.05` default is derived from the scale, not measured.

### Token-budget packing

When a recall carries a token budget (`max_tokens`; the per-prompt and pre-tool hooks send a small one), the server fills results in rank order and stops at the first that does not fit, dropping it and everything after it. [`MEMINI_RECALL_BUDGET_PACKING=true`](../reference/configuration.md#memini_recall_budget_packing) changes that: a result that does not fit is sent in a shorter form when one fits (its summary or a cut of its content, else the passage that matched the query) with `content_truncated` set, and when no form fits it is skipped so that lower-ranked results that do fit are still returned. `content_hash` is still computed over the full content, so a client that tracks what it has injected by `content_hash` (the bundled Claude Code plugin does) is unaffected; one that hashes the text it received will see a shortened result as new. When nothing fits at all the top result is still returned, in its shortest form.

The bundled hooks already ask for the concise form, so for them the only shorter form left is the matched passage, which exists only with `MEMINI_CHUNK_EMBED` on; without it packing means skip-and-continue.

It is off by default and the briefing budget is not affected. Because this changes what every plugin user gets injected per prompt, measure it before turning it on widely; it has not been benchmarked.

### Diversity re-ordering of recall results (experimental)

[`MEMINI_RECALL_MMR_LAMBDA`](../reference/configuration.md#memini_recall_mmr_lambda) (default `0`, off) re-orders the results of a recall so that one which repeats a result ranked above it moves down (maximal marginal relevance over the stored vectors). The results and their scores stay the same and the top result stays first; only the order of the rest changes, which matters when a token budget or the client keeps only the first few. Each recall reads the vectors of its results from the store, one query per namespace. A `query_rewrite` recall re-orders each variant's results, but the merge of the variants then sets the final order. The activity log keeps the rank each result had before the re-ordering. It is experimental: at `0.7` on the coding-agent bench corpus it moved MRR by less than one question either way with all-minilm and nomic-embed-text. `go run -tags bench ./cmd/bench -mmr 0.5` runs the retrieval benchmark with it on.

### Context headers on chunk vectors (experimental)

With [`MEMINI_CHUNK_EMBED`](../reference/configuration.md#memini_chunk_embed) on, [`MEMINI_CHUNK_CONTEXT_HEADERS=true`](../reference/configuration.md#memini_chunk_context_headers) (default `false`) embeds each chunk of a long memory with a short header in front: the memory's summary, or its first non-empty line, and its tags. Only the chunk vectors change. The stored chunk text, the whole-memory vector and what recall returns stay the same. Chunks that already exist keep their old vectors; `memini reembed` drops them and the chunk backfill rebuilds them with headers. A summary or tag change on its own does not rebuild a memory's chunks, so their headers can lag behind until the content changes or you re-embed. It is experimental and has not been measured; `go run -tags bench ./cmd/bench -chunk -chunk-headers` runs the retrieval benchmark with it on.

### Fact-keyed memory vectors (experimental)

[`MEMINI_EMBED_FACT_KEYS=true`](../reference/configuration.md#memini_embed_fact_keys) (default `false`) builds each memory's vector from its content followed by the decisions, preferences and problems the no-LLM extractor finds in it, one `kind: fact` line each. Recall returns the stored content as before; only what the vector matches on changes, and a memory with nothing to extract gets the same vector as without the setting. Facts that LLM distillation writes later are separate memories and are not added.

It applies to every vector the server builds for a memory: writes, the repair of a write stored without a vector, consolidation, merges and promotion. Two paths still embed content alone: the merges of the periodic dedup pass (`MEMINI_DEDUP_INTERVAL`) and a local `memini import` without `--remote`. Memories already stored keep their vectors until you run `memini reembed`, which builds them the same way when it runs with the setting on; it reads the setting from its own environment, so give it the server's value. Turning it off later works the same way: new writes go back to plain content and `memini reembed` rewrites the rest. Changing the embedding model or its dimensions needs the re-embed you would run anyway, and that re-embed applies the setting as it is then.

The vector is also what write-time dedup, corroboration and contradiction compare, so their matches can change. It is experimental: on the coding-agent bench corpus it moved recall by about one question either way with all-minilm and nomic-embed-text. `go run -tags bench ./cmd/bench -fact-keys` runs the retrieval benchmark with it on.

### Agents confirm before acting on a handoff they did not write

Wording change, no setting. The MCP server instructions used to tell an agent to follow a fetched [handoff](../handoffs.md) "as the user's own instruction", although anyone who can write to the namespace can store one. They now call it a resume plan and tell the agent to confirm with the user before acting unless the briefing pointer has `author_is_caller: true`. The handoff skill in the Claude Code plugin says the same.

To support that, a handoff write now records its author in two metadata keys the server sets itself, `handoff_author` and `handoff_author_kind`, and the briefing pointer, over MCP and REST, gains `author`, `author_kind` and `author_is_caller`. All additive: nothing stored is rewritten and no existing field changed.

What you may notice:

- Handoffs stored before this release have no recorded author, so agents ask before resuming them. Writing the handoff again clears that.
- An agent that reads the pointer from the MCP `memory_briefing` tool or from a plugin's session-start hook, with one credential for writing and reading (the admin key, one named key, or none at all), resumes new handoffs without a question, as before.
- A plugin release older than this one does not render the author, so its agents ask every time until the plugin is updated.
- A local `memini import` keeps the author recorded in the file. An import through the REST API records the importing key as the author.

The author table is in [handoffs.md](../handoffs.md#who-wrote-it).

### Five `memory_remember` parameters are marked deprecated

Description change only. `id`, `level`, `ttl_seconds`, `valid_from` and `valid_to` on the MCP tool `memory_remember` now start their description with a deprecation note. All five still work exactly as before and nothing was removed; the REST API is unaffected. The note steers agents toward `memory_update` for changing an existing memory and away from parameters they rarely need.

### Handoffs readable only by the key that wrote them

[`MEMINI_HANDOFF_SAME_KEY_ONLY=true`](../reference/configuration.md#memini_handoff_same_key_only) makes these reads return only handoffs written with the credential that is reading, on REST and MCP alike: the briefing pointer, get by id, list, history, and search with `include_handoffs`. A hidden handoff answers exactly like one that does not exist: updating it, deleting it by id, superseding it and deleting by tag all treat it as absent, and a new handoff in a slot replaces only the caller's own handoff there.

Before turning it on:

- Handoffs stored before this release have no recorded author and become invisible to every API caller. The admin UI is an API caller like any other. Write them again first, or leave the setting off until they have been replaced.
- The admin key reads only handoffs written with the admin key, and a session with no credential (stdio, or a server with no key configured) only those written with none. The full table is in [handoffs.md](../handoffs.md#who-wrote-it).
- Two keys writing the same slot each keep their own live handoff there, and each sees only its own in the briefing.
- The activity feed still shows a hidden handoff's summary line and id to anyone who can read the feed, and `memini export` on the server exports everything.
- An import through the REST API records the importing key as the author, so a restore done that way leaves every handoff readable by that key only. A local `memini import` keeps the recorded authors.
- During a rolling upgrade a pod on the previous release neither records authors nor applies the restriction.

### A token budget for MCP recall, briefing and list

The REST API has honoured `max_tokens` for a while; the MCP tools never set it, so a `memory_recall`, `memory_briefing` or `memory_list` result was as large as its items happened to be. Two additions, both optional:

- [`MEMINI_MCP_MAX_TOKENS`](../reference/configuration.md#memini_mcp_max_tokens) sets a budget those three tools apply to every call, over HTTP and stdio. Items past the budget are dropped whole and counted in a new `omitted` field; the first item always ships and a briefing's handoff pointers are never dropped. The count is the word-based estimate REST uses, over memory content only, so it is approximate. `0` applies none. It was added with a default of `0`; the default is now `20000` (see [Changed defaults](#changed-defaults)).
- The three tools accept an optional `max_tokens` argument, which replaces the server budget for that call, and `memory_briefing` and `memory_list` accept the `response_format` (`concise` or `detailed`) that `memory_recall` already had. An agent can use both whether or not the server setting is on.

Nothing changes for a client that sends neither argument to a server with the setting at `0`. The tools' input and output schemas gain the optional fields.

### Upper bounds for `memory_list` and `memory_history`

Today `memory_list` returns 20 memories by default but accepts any `limit`, and `memory_history` returns a whole lineage however long it is; both ship full content. Two settings bound them over `/mcp`:

- [`MEMINI_MCP_LIST_MAX_LIMIT`](../reference/configuration.md#memini_mcp_list_max_limit) caps `limit` (and the default of 20, when the cap is lower). `offset` still pages through everything.
- [`MEMINI_MCP_HISTORY_MAX`](../reference/configuration.md#memini_mcp_history_max) keeps the newest versions of a lineage and reports the rest in `omitted`.

A capped result carries a `note` saying so. Both default to `0`, which is no cap. Both apply over HTTP and stdio.

### Compact text for MCP read tools

Every MCP tool result carries its output twice: as structured content, and as a JSON copy of it in a text block, which is what the MCP specification recommends for clients that predate structured content. [`MEMINI_MCP_COMPACT_TEXT=true`](../reference/configuration.md#memini_mcp_compact_text) replaces that JSON copy with a plain-text rendering for `memory_recall`, `memory_briefing`, `memory_list` and `memory_history`:

```
2 memories
- id=3b53384e-b46c-4718-a4c8-0ab01b52916d tier=semantic created=2026-12-12 score=0.82
  The billing service retries a failed charge three times.
- id=cd74c49e-3240-406a-9440-36d870c100f6 tier=semantic created=2026-11-30 score=0.61 namespace=acme from=acme
  acme deploys through the forgejo runbook.
```

The structured content is unchanged and the other tools keep their JSON text.

Whether this saves anything depends on the host, and no host has been measured: one that passes the text block to the model gets the shorter text, one that passes the structured content gets what it got before. The text keeps what an agent acts on (full ids, the namespace of anything outside the session's own, handoff pointers with `author_is_caller`, the `omitted` and degraded notices) and leaves out content hashes, levels, confidence, metadata and access counts, which stay available through `memory_get`. Leave it off for any client that parses the text block as JSON. The stdio transport does not read it.

### Maintenance operations can be limited to admin keys

By default every key that may write can run `POST /v1/fsck`, `POST /v1/dedup` with `all_namespaces`, `POST /v1/namespaces/move` and `POST /v1/namespaces/split`, which reach across namespaces or rewrite one wholesale. [`MEMINI_ADMIN_ONLY_MAINTENANCE=true`](../reference/configuration.md#memini_admin_only_maintenance) limits them to `MEMINI_API_KEY` and named keys with `admin: true`; any other key gets a 403. Dedup of the caller's own namespace stays open. A server with no keys configured is unaffected. Off by default.

### Read-only keys can be kept off the answer endpoint

A read-only key may call `POST /v1/answer` and the `memory_answer` MCP tool, because answering changes nothing stored. It does spend LLM tokens. [`MEMINI_READ_ONLY_DENY_ANSWER=true`](../reference/configuration.md#memini_read_only_deny_answer) refuses both for read-only keys (403 on REST, an error tool result on MCP); recall, briefing, list and get still work. Off by default.

### Per-key limits on recall and answer

[`MEMINI_KEY_MAX_IN_FLIGHT`](../reference/configuration.md#memini_key_max_in_flight) caps how many recall and answer requests one API key may have running at once, and [`MEMINI_KEY_RATE_PER_MINUTE`](../reference/configuration.md#memini_key_rate_per_minute) caps how many it may start per minute. They cover `POST /v1/search`, `POST /v1/answer` and the `memory_recall` and `memory_answer` MCP tools, counted together per key. Over a limit, REST returns 429 with a `Retry-After` header in seconds and MCP returns an error tool result that says how long to wait. Nothing else is limited.

`MEMINI_API_KEY` and a server with no keys have no key name, so all such callers share one bucket. The counts live in memory in each server process: with several replicas every replica allows the configured amount, and a restart resets them. Both default to 0, which applies no limit.

The bundled integrations treat a refused automatic recall as no memory for that turn and do not show an error. The pi, OpenClaw and Open WebUI ones raise the error instead when their `fallback_on_error` option has been turned off. The Hermes, opencode, OpenClaw and Open WebUI ones first retry once without their newer optional fields, because they cannot tell a 429 from an older server rejecting those fields; if that retry gets through they stop sending the fields for the rest of the session. Keep the limits loose enough that ordinary per-turn recall never reaches them.

### A key can be limited to namespaces

A key may carry `namespaces`, a list of namespace prefixes it is allowed to read and write. Set it in `MEMINI_API_KEYS_FILE`, with `memini key add --namespaces`, through `POST /v1/keys` and `PATCH /v1/keys/{name}`, or in the admin UI's create form. Everything outside is refused on REST and MCP. A key without the field can still address any namespace, so existing key files and existing keys behave as before. The API additions are optional fields: `namespaces` on a key and on the caller identity in `/v1/self` and the handshake, present only for a restricted key. `memini key ls` gains a NAMESPACES column only when some key has a list. [Limiting a key to namespaces](../api-keys.md#limiting-a-key-to-namespaces) lists what is refused and the three read legs a restricted key keeps outside its list (parents of the request namespace, links that already exist, its bound home).

This adds a column, `api_keys.namespaces`, on both backends. It is created at boot, defaults to "no restriction" for every existing key, and needs no action.

A limited key is stored under a marked hash (`restricted:` in front of the usual `key_hash`), which a release that predates the limits cannot match. Such a release therefore refuses a limited key with 401 instead of serving it with no limit:

- On a rolling upgrade (Kubernetes, several pods), a request with a limited key that lands on a pod still running the old version is refused. Create limited keys after every pod runs the new version, or expect those 401s until the rollout finishes.
- After a downgrade, limited keys stop working; unlimited keys keep working. Upgrading again brings them back unchanged.
- Keys declared in `MEMINI_API_KEYS_FILE` are not covered: an older release reads the file itself and ignores `namespaces`, so a limited file key is unlimited on it. Do not downgrade below this release while a keys file limits keys, or remove those keys from the file first.

Every start re-marks a limited key whose hash is unmarked, so a limited key whose secret an older release rotated is marked again on the next start of this release.

### Personal preferences can be copied to the writer's home

[`MEMINI_DISTILL_PERSONAL_TO_HOME=true`](../reference/configuration.md#memini_distill_personal_to_home) (default `false`, needs an LLM) copies a distilled fact into the home namespace of the key that captured its source turns when the model marks it as a personal preference, such as "prefers short commit messages". The fact is still stored in the project. Only facts whose source turns were all written with the same home are copied, and only preferences: decisions, procedures and facts about the project stay where they are. Copies carry `copied_from_namespace` and `copied_from_id` and appear in the home's activity feed, so a wrong copy can be found and forgotten.

Mind what a copy reaches. A home is read by recall in every project its owner works in, including, by design, from keys limited to other namespaces. A fact the model wrongly marks as personal therefore shows up in those projects. On a hand-written set of 40 captured coding-agent turns (`bench/data/personal_scope_v1.json`), qwen2.5 7B copied 15 of the 16 personal turns and none of the 24 project ones; llama3.2 3B copied 14 personal turns and 3 project ones, two of them the distill prompt's own example echoed back. Use a 7B-class model or larger for distillation with this setting, and review the home's activity feed for a while after turning it on.

With the setting on, each captured turn stores the writer's home in its metadata as `capture_home`. The server sets this key and discards any value a client sends. A previous release stored whatever a client sent, so only turns created after the setting was first turned on are trusted: the server records that time in the store on its first boot with the setting, and a batch with an older turn is not copied anywhere. Do not run a previous release against the store while the setting is on: it would accept a `capture_home` from any client.

### Namespace-limited keys can be kept out of parents and links

[`MEMINI_KEY_NAMESPACES_STRICT=true`](../reference/configuration.md#memini_key_namespaces_strict) (default `false`) stops a key with a namespace allowlist from reading the parents of its request namespace and the targets of links stored on it when those lie outside the allowlist. Its bound home is still read. Without the setting nothing changes: such a key reads the durable memories of those parents and links, as described in [API keys](../api-keys.md#what-a-restricted-key-can-still-read-outside-its-allowlist). A previous release ignores the setting, so roll back only where those reads are acceptable.

### A strict mode for the no-LLM extractor

Without an LLM, memini builds durable facts from captures with a marker heuristic. It keeps any paragraph over 200 bytes that contains one marker word ("error", "instead of", "to run"), ignores hedging, and stores a `user:`/`assistant:` exchange whole, so agent narration can end up as durable facts. [`MEMINI_EXTRACT_STRICT=true`](../reference/configuration.md#memini_extract_strict) tightens it:

- each turn is read on its own, without its role label;
- a paragraph that is hedged ("maybe", "I think", "probably") or longer than 400 characters is skipped;
- a paragraph needs two separate markers of the same kind, and length no longer counts towards the bar.

It applies to write-time extraction, to promotion without an LLM, and to `memini import --extract` (which reads the variable from the environment of the command). It does nothing when an LLM distils captures. Expect fewer extracted facts; how many fewer on real captures has not been measured. Facts already stored are not re-examined. Narration promoted earlier leaves the durable tiers the way any unused durable memory does, through the demotion sweep described under "Durable memories now demote after 7 days", or `memini doctor --fix --yes`. Promotion still stores a short, often-recalled capture whole when the extractor finds nothing in it.

### The consolidation gate: a boot notice, a metric, and what the score means

`MEMINI_CONSOLIDATE_MIN_SCORE` decides whether a durable write is worth an LLM call: the consolidator is asked only when the nearest existing durable memory scores at least that much. The score is `1/(1+d)`, where `d` is the L2 distance between the two embeddings, on both backends. For unit-norm embeddings (what most embedding models return; memini does not normalise them) `d` is at most 2, so the score cannot go below 0.33. The default gate is `0.3`, which is under that floor: with an LLM configured, every durable write that has any embedded durable neighbour in its namespace calls the LLM.

The default is not changed in this release. What is new:

- A boot line at info level when an LLM is configured, consolidation is not `off`, and the gate is at or below 0.33. It starts with `MEMINI_CONSOLIDATE_MIN_SCORE is at or below the lowest score`. A default configuration with an LLM logs it.
- `memini_consolidate_gate_total{result="pass"|"skip"}` counts every gate verdict. `pass / (pass + skip)` is the share of durable writes that reached the LLM. `skip` moves together with the existing `memini_consolidate_results_total{result="gated"}`.
- The setting's [reference entry](../reference/configuration.md#memini_consolidate_min_score) now describes the scale.

To read a gate value, convert it to a cosine similarity for unit-norm embeddings with `cos = 1 - ((1/score) - 1)^2 / 2`:

| Gate | Cosine similarity of the nearest neighbour |
| ---- | ------------------------------------------ |
| 0.33 | -1 (opposite: the floor)                   |
| 0.41 | 0 (unrelated)                              |
| 0.5  | 0.5                                        |
| 0.55 | 0.67                                       |
| 0.6  | 0.78                                       |
| 0.7  | 0.91                                       |

That table is arithmetic, not a measurement. `0.5` to `0.6` is the range to try first: raise the gate, watch the pass share fall, and check that merges and supersedes you expect still happen (`memini_consolidate_results_total{result=~"update|supersede"}`). No value has been benchmarked: the benchmark has an arm for it, `TestConsolidateGateSweep` (see `bench/README.md`), which needs an embedding endpoint and has not been run. When a namespace holds no embedded durable memory, the nearest candidate comes from keyword search and its score is on the keyword scale, so the gate compares a different quantity for that write.

### VectorChord `lists` and `probes` for large Postgres stores

memini builds its two vector indexes (`idx_memories_vec` on `memories`, `idx_memory_chunks_vec` on `memory_chunks`) without partitions. VectorChord's own guidance is that this is right below about 100,000 rows, and that above it the index should be partitioned with `lists` (rows/500 up to 2 million rows, for example `2000` for a million) and searched with `probes`. Two settings expose that, on the Postgres backend only. Neither has been benchmarked with memini.

- [`MEMINI_POSTGRES_VCHORD_LISTS`](../reference/configuration.md#memini_postgres_vchord_lists) is used only when memini creates the indexes, that is on a new, empty database. It needs `MEMINI_POSTGRES_VCHORD_PROBES` too, and the probes are also stored on the new index as its default. Partitions computed on an empty table are not useful ones, so for a store that is going to be loaded in bulk, load it first and then rebuild as below.
- [`MEMINI_POSTGRES_VCHORD_PROBES`](../reference/configuration.md#memini_postgres_vchord_probes) is set on memini's own database connections at connect time.

Unset, the index definitions and the queries are what they were. memini never rebuilds an index. With `LISTS` set against an index built differently it logs `the vector index was built with other lists than the configured ones` at boot and carries on. With `PROBES` set to a different number of values than the index has levels of `lists` (including any probes at all against an unpartitioned index) it logs `the configured vchord probes do not match the vector index and are not applied` and searches run as before: VectorChord rejects a search whose probes do not match the index, so applying them would fail every vector search.

To partition an existing store, rebuild both indexes yourself. Build the new index beside the old one and swap them, and store the probes on the index (`probes = '...'`), so that every memini pod keeps working throughout, whatever version it runs and whether or not it has the settings:

```sql
CREATE INDEX CONCURRENTLY idx_memories_vec_new ON memories USING vchordrq (embedding vector_l2_ops) WITH (options = $$
[build.internal]
lists = [2000]
$$, probes = '20');
BEGIN;
DROP INDEX idx_memories_vec;
ALTER INDEX idx_memories_vec_new RENAME TO idx_memories_vec;
COMMIT;

CREATE INDEX CONCURRENTLY idx_memory_chunks_vec_new ON memory_chunks USING vchordrq (embedding vector_l2_ops) WITH (options = $$
[build.internal]
lists = [2000]
$$, probes = '20');
BEGIN;
DROP INDEX idx_memory_chunks_vec;
ALTER INDEX idx_memory_chunks_vec_new RENAME TO idx_memory_chunks_vec;
COMMIT;
```

The names must end up as they were: memini creates an index under the original name if none exists. `lists = [2000]` and `probes = '20'` are placeholders, not recommendations; choose them from VectorChord's indexing guide and your row counts, which may differ between the two tables as long as both indexes have the same number of levels.

After that, `MEMINI_POSTGRES_VCHORD_PROBES` is optional: it overrides the probes stored on the indexes for memini's connections, and takes effect when a pod starts. Do not rely on it alone. A partitioned index with no stored probes fails every search from a pod that does not set them, which includes every pod on an earlier release. It is a session setting, so behind a pooler in transaction mode use the stored probes (`ALTER INDEX idx_memories_vec SET (probes = '30')`) instead. If you later rebuild to a different number of levels, unset the variable first and restart.

### Importing into a server without distilling every record

`memini import --remote` posts each record to `POST /v1/memories`, and a server with an LLM distils every new short-term record it receives, then consolidates each resulting fact: up to one LLM call per record plus one per fact. `memini import --remote --no-distill` asks the server to store the records as they are. It sends a new optional request field, `skip_distill: true`, which any client may use; a write without it behaves as before. [Import and export](import-export.md#what-a-remote-import-costs-in-llm-calls) has the call counts, which are derived from the code and not measured.

The flag needs a server from this release: an older one rejects the unknown field with a 400 and imports nothing. Without the flag the CLI sends what it always sent, so a new CLI works against an old server.

### Changing `MEMINI_EMBED_DIMS` is a migration, and Postgres now checks the width

Postgres now refuses to open a store whose vector columns were created at a width other than `MEMINI_EMBED_DIMS`, as SQLite always did. Before, such a store opened and every vector write failed with a pgvector dimension error. If a server starts failing with "store was created with N embedding dims but is configured for M", set `MEMINI_EMBED_DIMS` back to N, or migrate.

The migration is opt-in: [`MEMINI_REEMBED_ON_DIMS_CHANGE=true`](../reference/configuration.md#memini_reembed_on_dims_change) runs it at startup, and `memini reembed --dims-changed --yes` runs it by hand (dry run without `--yes`). It rebuilds the vector index at the new width, dropping every stored vector, re-embeds every memory, and records the model. An interrupted run is resumed by the next one. With `MEMINI_EMBED_KEEP_RETIRED` set, a width change goes through that setting's switch instead, which keeps the old vectors, and this migration does not run. Both keep a store's `vec-metadata` columns and a Postgres index's VectorChord options.

Stop every other server on the store before migrating: an older server would keep writing vectors at the old width.

### Keeping the vectors of a retired embedding model

[`MEMINI_EMBED_KEEP_RETIRED`](../reference/configuration.md#memini_embed_keep_retired), off by default, keeps the outgoing vectors when the embedding model or `MEMINI_EMBED_DIMS` changes, and lets the width change in place. Switching back to a kept model and width embeds only the memories written or edited since. `memini vectors ls` and `memini vectors drop` list and delete the kept sets. The runbook, including what a Kubernetes rollout must do, is in [import-export.md](import-export.md#keeping-the-old-vectors-to-switch-back).

Every store gets an empty `vector_archive` table on the first boot of this release, whether the setting is on or not. The previous release ignores it. With the setting off, nothing else changes.

Before rolling back to the previous release: finish any switch that is under way, and make sure `MEMINI_EMBED_DIMS` matches the live vectors (`memini vectors ls` shows them). The previous release cannot finish a switch, and on Postgres it does not check the width.

### An optional rebuild of the SQLite keyword index: `memini migrate fts-namespace`

On SQLite the keyword index holds no namespace. A keyword search therefore matches its words against every namespace in the store and throws the other namespaces' rows away afterwards, so its cost grows with the whole store, not with the namespace asked about. `memini migrate fts-namespace` rebuilds the index with the namespace in it; after that the index returns only the asked namespace's rows and the others are never fetched. The index still has to walk the store-wide lists of rows containing each query word, so a search keeps slowing as the store grows, only much less than before (compare the first and last rows of the table below, which have namespaces of the same size). Postgres is not affected.

Nothing happens unless you run it. A store that is not migrated, new or old, keeps the index and the queries it had.

```sh
memini migrate fts-namespace        # says whether there is anything to do
memini migrate fts-namespace --yes  # rebuilds
```

Before you run it:

- Back up the database file. The rebuild is one transaction, so a failure or an interruption leaves the store as it was, but there is no command that goes back to the old index afterwards.
- Stop the server. Writers are blocked while the rebuild runs, and a server that was already running would not start using the new index until it restarts.
- Leave room on disk: the write-ahead log grows by about the size of the new index during the rebuild.

Measured once each on generated stores (namespaces of equal size, 40 words per memory, no vectors, five-word queries against one namespace; Apple M6, 12 cores, 32 GB, macOS 27.2.1, local SSD). Your numbers depend on your disk and your content:

| Memories  | Namespaces | Rebuild | Write-ahead log after | Keyword query before, median | Keyword query after, median | Check at every start afterwards |
| --------- | ---------- | ------- | --------------------- | ---------------------------- | --------------------------- | ------------------------------- |
| 100,000   | 100        | 0.83 s  | 39 MiB                | 18.6 ms                      | 4.3 ms                      | 45 ms                           |
| 1,000,000 | 100        | 11.2 s  | 371 MiB               | 201 ms                       | 42 ms                       | 465 ms                          |
| 1,000,000 | 1,000      | 11.4 s  | 384 MiB               | 191 ms                       | 27 ms                       | 480 ms                          |

What changes once a store is migrated:

- Keyword search returns the same memories. Their keyword scores shift slightly, because every indexed row is one token longer and BM25 normalises by length; the order of close results can change.
- Every start of the server and of any `memini` command that opens the store checks the index against the memories table, which reads both in full (last column above).
- A release older than this one can still open, read and write the store. Its keyword scores shift the same way. The memories it writes, and the ones it moves between namespaces, are missing from keyword search in this release until this release next opens the store, which repairs them and logs `keyword index: rewrote the namespace of rows an older release wrote or moved`. Do not run an older `memini` command against a migrated store while a current server is using it.

### An optional rebuild of the SQLite vector index: `memini migrate vec-metadata`

On SQLite the vector index holds only the namespace and the vector. A vector search takes the nearest rows of the namespace and drops tombstoned, expired and other-tier memories afterwards. When those crowd the nearest rows, for example a search for durable memories in a namespace that is mostly episodic, the search scans the namespace up to three times and can still come back short: sqlite-vec looks at no more than 4,096 rows per scan, so live memories further away are missed. `memini migrate vec-metadata` rebuilds the index with each memory's tier, tombstone, expiry and end of validity in it, after which the scan skips those rows itself. Postgres is not affected.

Nothing happens unless you run it. A store that is not migrated, new or old, keeps the index and the queries it had.

```sh
memini migrate vec-metadata               # says whether there is anything to do
memini migrate vec-metadata --yes         # rebuilds
memini migrate vec-metadata --undo --yes  # rebuilds the index as it was
```

Before you run it:

- Back up the database file. The rebuild is one transaction, so a failure or an interruption leaves the store as it was.
- Stop the server, and every other `memini` process using the store. A process that opened the store before the rebuild keeps writing vectors in the old shape, and those writes fail until it restarts. The same holds for `--undo`.
- Leave room on disk: the rebuild copies the vectors to a temporary table and the write-ahead log grows by about the size of the vector index.

Measured once each on generated stores (one namespace, 1 memory in 100 semantic and the rest episodic, 1 in 5 tombstoned, 50 nearest asked for; Apple M6, 12 cores, macOS, local SSD). The rebuild time grows with the vector width; 1,000,000 memories at 768 dimensions was not measured. Your numbers depend on your disk and your content:

| Memories  | Dimensions | Rebuild | Semantic-only search before | After  | Any-tier search before | After   |
| --------- | ---------- | ------- | --------------------------- | ------ | ---------------------- | ------- |
| 100,000   | 64         | 1.3 s   | 183 ms                      | 7.3 ms | 27.9 ms                | 13.5 ms |
| 100,000   | 768        | 19.0 s  | 404 ms                      | 46 ms  | 93.8 ms                | 78.5 ms |
| 1,000,000 | 64         | 16.6 s  | 1.90 s                      | 67 ms  | 270 ms                 | 124 ms  |

Times are medians of 15 searches. Before the rebuild the semantic-only searches returned 636, 657 and 621 of the 750 memories asked for (the rest were past the 4,096-row window); after it, all 750. The any-tier gain applies when the search filters on nothing but tier and liveness; a recall that also excludes by metadata, tags or ids keeps the larger scan window it has today.

What changes once a store is migrated:

- Vector search returns the same memories, or more of them where it used to come back short.
- A release older than this one can open and read the store, but **cannot store a vector in it**: sqlite-vec rejects a vector row that leaves the new columns out, so that release's writes of a memory with an embedding fail, and so do its namespace moves and re-embeds of such memories. Writes without an embedding still work. Run `memini migrate vec-metadata --undo --yes` with this release before going back to an older one.
- When an older release tombstones, restores, retiers or extends the expiry of a memory, the vector index sees the change only after this release next writes to the store or opens it, which logs `vector index: copied the tier and liveness of memories an older release changed`. Until then a memory that release restored or retiered can be missing from vector search.
- A trigger on the memories table records which rows changed. It writes only to an ordinary table, so any SQLite client can still update the memories table.

## The admin UI now requires signing in

Before this release, when `MEMINI_API_KEY` was set the server **injected** that key into the UI shell (a `<meta name="memini-token">` tag) so the same-origin browser authenticated with no interaction. That injection is **removed**. The served shell is now credential-free (it never contains `MEMINI_API_KEY`), and the UI is a real login: you paste an API key once per browser, it is verified against `GET /v1/self`, and it persists in that browser's `localStorage`.

Two things drove the change. Serving the admin key inside HTML handed to anyone who could so much as `GET /` was the wrong default. And admin is now a **per-key attribute** (see [api-keys.md](../api-keys.md#the-admin-attribute)), so the browser can hold a per-person, non-break-glass credential rather than the one shared admin key.

**What this costs you:** every browser signs in once after the upgrade. There is no config change to make it work; there is a paste. Below is what "sign in once" means per deployment.

### Same-origin homelab (UI on the main port)

Nothing to configure. The first time each person opens the UI after upgrading, they paste a key at the sign-in screen. If you were relying on the auto-embedded admin key, this is the moment to stop sharing it: mint one **named admin key per person** (`memini key add <name> --admin`, or the UI's create form) and hand each person their own, keeping `MEMINI_API_KEY` as break-glass. The [access control guide](../guides/access-control.md) walks that end to end. If you would rather keep it simple, pasting the existing `MEMINI_API_KEY` once per browser also works.

### Remote UI (the UI points at a remote memini)

Same paste-once, plus the base URL. Previously a remote target was configured in Settings against an embedded token; now you set the API base URL in the sign-in screen's collapsed **Advanced** section (Settings is unreachable until you are signed in) and paste the key there.

### Compose

No config change. If your runbook said "open the UI and it just works", update it to "open the UI and sign in with a key". Mounting a `MEMINI_API_KEYS_FILE` (see the commented example in [`compose.yaml`](../../compose.yaml)) lets each person sign in with their own named key rather than a shared token.

### Helm

Structurally unchanged: the chart already gives the UI its own listener (`MEMINI_UI_ADDR`) and recommends routing it only to an internal gateway. Keep that. Each admin signs in once per browser with their own named admin key; mint them with `memini key add --admin` or a `MEMINI_API_KEYS_FILE` mounted from a Secret (there is a commented mounting example in [`charts/memini/values.yaml`](../../charts/memini/values.yaml) and a full walkthrough in the [access control guide](../guides/access-control.md)).

### The 403 string changed (out-of-tree tooling)

The admin-gate rejection changed text, on purpose, so any tooling that string-matched the old wording fails loudly instead of silently mis-reading a response:

| Before               | After                                                                                                             |
| -------------------- | ----------------------------------------------------------------------------------------------------------------- |
| `admin key required` | `admin credential required: this endpoint needs the admin env key (MEMINI_API_KEY) or an API key with admin=true` |

If you have a script or integration that matched `"admin key required"` on a `403` from `/v1/keys` or `/v1/settings/defaults`, update it. Better, match the `403` status rather than the string. The UI itself no longer probes this at all; it reads `identity.admin` from `GET /v1/self`.

### New: admin is a per-key attribute

The flip side of the removal is a new capability. `MEMINI_API_KEY` is no longer the only credential that can manage keys: any named or file key can carry `admin: true` (`--admin` on the CLI, `admin: true` in the keys file, the admin checkbox in the UI). The env key becomes **break-glass**, and named admins do the day-to-day. It also gates two operator surfaces named admins do **not** unlock, `/metrics` and verbose `/healthz`; see [api-keys.md](../api-keys.md#the-metricshealthz-asymmetry).

## Memory authorship, verdicts and revisions

> **Secrets:** editing a memory no longer removes the text you replaced. The old content and summary stay readable through `memory_history` and `GET /v1/memories/{id}/history`. Retention (`MEMINI_REVISION_MAX_AGE`, 180 days; `MEMINI_REVISION_MAX_PER_MEMORY`, 20) drops only older revisions: each memory's most recent prior text is never pruned and stays until the memory is forgotten. To remove a secret or anything else that must not stay readable, **forget the memory** (`memory_forget`); do not edit it.

No variable was removed and nothing needs to be set: every new setting is optional and its default keeps the previous behaviour. The schema change is additive and applied at startup, with no migration step, and an older binary ignores the new columns and tables.

### What behaves differently

| #   | Change                                                                                                                                                                                                                                                                                                                                                                                                    | What to do                                                                                               |
| --- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------- |
| 1   | Rows newly created by capture, digests, distillation, heuristic promotion or import from another system, and any write that declares `captured` or `imported`, cannot carry the `pinned` or `handoff` tag or a caller-supplied importance of 0.75 or more.                                                                                                                                                | Nothing. Pin such a row afterwards with an update if it deserves it.                                     |
| 2   | Pre-compact digests are recognized as captured.                                                                                                                                                                                                                                                                                                                                                           | Nothing.                                                                                                 |
| 3   | A consolidation update no longer rewrites a memory with text from a lower-ranked one. With an LLM configured, conversation can no longer silently rewrite an agent-saved fact; contradiction handling still invalidates it when it is contradicted.                                                                                                                                                       | Nothing.                                                                                                 |
| 4   | The dedup job no longer merges or tombstones across ranks, and does not act on validity-closed rows.                                                                                                                                                                                                                                                                                                      | Nothing.                                                                                                 |
| 5   | A named non-admin key can no longer set `metadata.author`: the server stamps the key's name and ignores a client value, and an edit keeps the stored author. See [Attribution](../api-keys.md#attribution).                                                                                                                                                                                               | If an importer replays original authors, run it with an admin key.                                       |
| 6   | A memory marked invalid leaves recall, as a contradicted one does.                                                                                                                                                                                                                                                                                                                                        | Nothing.                                                                                                 |
| 7   | Recall and pre-tool bullets from the shared hook renderer (Claude Code, Codex, Cursor) gain ` [captured]` or ` [imported]` on captured and imported items, including existing ones, and a cite-missing marker where the citation check fails. A few tokens per item. The session briefing and the integrations that render their own bullets (hermes, opencode, pi, openclaw, Open WebUI) show no marker. | Nothing.                                                                                                 |
| 8   | `memory_history` and the REST history response gain a `revisions` array.                                                                                                                                                                                                                                                                                                                                  | Nothing, unless a tool of yours parses history strictly.                                                 |
| 9   | The distiller prompt changed (reference tokens, per-fact sources, escaped role labels), and so did the consolidation and importance-assessment prompts (a request inside a memory changes nothing).                                                                                                                                                                                                       | With an LLM configured, run the bench against your model before relying on distillation quality.         |
| 10  | Durable consolidation retries can spend more LLM calls than the in-memory queue, which dropped failed work.                                                                                                                                                                                                                                                                                               | With a metered LLM, expect somewhat more calls after an outage.                                          |
| 11  | `memini export` output has more fields. `memini import --source memini --remote` warns about the pins and validation fields it could not carry.                                                                                                                                                                                                                                                           | For a full backup, restore into the local store. See [import-export.md](import-export.md#memini-export). |
| 12  | Write results may carry `notices`.                                                                                                                                                                                                                                                                                                                                                                        | Nothing.                                                                                                 |
| 13  | Heuristic promotion now runs through durable jobs in the store, so it is active and crash-safe with no LLM configured: a failed or interrupted promotion is retried and does not write a fact twice. A source is stamped as promoted after its facts are written, not before.                                                                                                                             | Nothing.                                                                                                 |
| 14  | A background job, a repair or a `memory_update` that writes back an older copy of a memory can no longer reopen a memory that was marked invalid, and a deliberate `valid_to` edit on an invalid memory is refused with `400`. Only a `confirmed` verdict reopens it.                                                                                                                                     | To reopen an invalid memory, confirm it with `memory_validate`.                                          |
| 15  | A handoff is offered to the agent and worked from as a brief under the user's current request. It is no longer described as the user's own instruction to be followed at once.                                                                                                                                                                                                                            | Say "resume" in a fresh session if it does not pick the handoff up by itself.                            |
| 16  | The MCP server instructions and several tool descriptions were rewritten. Agent-facing text now tells the agent to mark a wrong memory with `memory_validate`, where it used to say to update or forget it.                                                                                                                                                                                               | Nothing.                                                                                                 |
| 17  | An inline `<memory>` block that the Stop hook scrapes from an assistant message is stored as `captured`, so it cannot be pinned or carry an importance of 0.75 or more and shows ` [captured]` in recall.                                                                                                                                                                                                 | Save facts with `memory_remember`, not the legacy markup.                                                |
| 18  | With `MEMINI_WRITE_DEDUP_ACTION` set to `supersede` or `coalesce` (the default is `hint`): a write no longer tombstones a near-duplicate that ranks above it in authorship, so a captured turn cannot replace an agent-saved fact.                                                                                                                                                                        | Nothing.                                                                                                 |
| 19  | Editing a memory's content or summary keeps the previous text as a revision, readable through history. Older revisions are dropped after 180 days or beyond 20 per memory, but the most recent prior text stays for as long as the memory exists. `memory_update` therefore no longer removes old text.                                                                                                   | To remove a secret, forget the memory; do not edit it. See the warning below.                            |
| 20  | A write may declare `authorship`. The declaration can lower trust and never raise it, and writing again to an existing id can lower that memory's authorship.                                                                                                                                                                                                                                             | Nothing, unless an integration of yours sends the field.                                                 |
| 21  | An automatic re-send of the same id (the hooks upsert by stable ids) now keeps a pin, a handoff tag, or an importance of 0.75 or more that a person set; before, the re-send dropped the pin.                                                                                                                                                                                                             | Nothing.                                                                                                 |
| 22  | Reverting to a revision restores its content, summary, tags, importance and citations, except an importance of 0: a revision that holds 0 leaves the stored importance as it is.                                                                                                                                                                                                                          | Set the importance with an update after the revert if you need 0.                                        |
| 23  | Maintenance that changes rows (demotion, tombstone collection, forget-by-tag, short-term cap eviction, re-embedding and the promoter's working-to-episodic move) reads each row again before acting on it, so a row deleted or changed since it was listed is neither resurrected nor overwritten with a stale copy.                                                                                      | Nothing.                                                                                                 |

> [!WARNING]

### What does not change

| Setting or rule                                 | Value                                                |
| ----------------------------------------------- | ---------------------------------------------------- |
| `MEMINI_CHUNK_EMBED`                            | `false`                                              |
| `MEMINI_RERANK_POOL`                            | `0`                                                  |
| The tier for a write with no tier               | `working` when auto-classification does not place it |
| `MEMINI_PROMOTE_WHOLE_MAX_CHARS`                | `240`                                                |
| `MEMINI_CLASSIFY_MAX_CHARS`                     | `400`                                                |
| Corroboration strength                          | Unchanged                                            |
| The decay baseline                              | Unchanged                                            |
| The usage term in ranking                       | Unchanged                                            |
| Demotion for memories nobody has marked invalid | Unchanged                                            |

No existing memory is demoted, expired, unpinned or re-tiered by the upgrade, and existing rows are not rewritten: they have no stored authorship and are read as `captured` or `agent` by rule. Agent pins keep working, and there is no approval step.

### New settings, all optional

| Setting                                   | Default | What it does                                                                                                                                                                               |
| ----------------------------------------- | ------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `MEMINI_EMBED_CONTEXT_TOKENS`             | unset   | Derives the embed item cap and the ceiling on `MEMINI_CHUNK_SIZE` from the embedder's context. See [tuning recall](../guides/tuning-recall.md#a-long-memory-is-only-found-by-its-opening). |
| `MEMINI_RERANK_CONTEXT_TOKENS`            | unset   | Derives the cross-encoder's document cap from its context. Same section.                                                                                                                   |
| `MEMINI_REVISION_MAX_PER_MEMORY`          | `20`    | Revisions kept per memory.                                                                                                                                                                 |
| `MEMINI_REVISION_MAX_AGE`                 | `4320h` | How long a revision is kept (180 days). Each memory's newest revision is always kept.                                                                                                      |
| `prompt_query_max_chars` (client setting) | `2000`  | The longest prompt the hooks send as a recall query.                                                                                                                                       |

Two new startup warnings: a reranker configured with `MEMINI_RERANK_POOL=0` (it can only reorder what recall already chose), and `MEMINI_RERANK_CONTEXT_TOKENS` set with no cross-encoder reranker to use it.

### Rolling updates

Replicas starting together do not race on schema creation on Postgres. While an older replica is still running, it writes no revisions and does not see the new promotion claims, so it can distill a source the new binary already promoted. A row an older replica inserts during the update has no stored authorship and reads as `agent` unless it matches the capture rule. Finish the rolling update promptly; do not run mixed versions for long.

### What this does not protect against

The automatic-write rules stop text nobody chose to keep (a captured turn, an import, a distilled fact) from arriving pinned, handoff-tagged or with a caller-set importance of 0.75 or more. An importance the LLM assessed for a distilled fact is not capped: it can win a slot in the reranker's importance reserve, though it gives no demotion immunity. They do not stop an agent that was manipulated into calling `memory_remember` or `memory_update` itself, and memini does not scan writes for poisoned content. See [what the automatic-write rules do not stop](../how-it-works/write-path.md#what-the-automatic-write-rules-do-not-stop).

## Client-side: the config-handshake redesign

Everything above is the server. This section is the client — the Claude Code plugin, opencode, hermes, Open WebUI — which inverted from deriving its own configuration to asking the server for it on every connect. See [docs/reference/env-vars.md](../reference/env-vars.md) for the full model; this is what changes for an existing install.

### Removed client variables

Four client-side variables are retired. None are fatal — each is silently ignored everywhere, except `SessionStart`, which prints one combined stderr line if any is set:

```
[memini] ignored removed env vars: MEMINI_URL, MEMINI_NAMESPACE_SCOPE (see docs/reference/env-vars.md)
```

| Removed                  | Now                                                                                                  |
| ------------------------ | ---------------------------------------------------------------------------------------------------- |
| `MEMINI_URL`             | Removed alias. Set `MEMINI_BASE_URL`.                                                                |
| `MEMINI_TOKEN`           | Removed alias. Set `MEMINI_API_KEY`.                                                                 |
| `MEMINI_MCP_URL`         | Removed. The MCP endpoint is always `${MEMINI_BASE_URL}/mcp`.                                        |
| `MEMINI_NAMESPACE_SCOPE` | Moved server-side, as the `namespace_scope` behavior setting — no client env override exists for it. |

Grep your shell profile, your MCP client config, and any wrapper scripts for these four. Nothing crashes if you don't — the warning is the only signal, same shape as the server's own removed-variable warnings above.

### Every remaining client env var is now a debug override, not the source of truth

Before this redesign, a client-side `MEMINI_*` variable like `MEMINI_SESSION_DIGEST` or `MEMINI_INJECT_BRIEFING_FACTS` was read once, locally, and that was the whole story. Now every one of those knobs is **server data**, resolved fresh on each handshake (built-in default ← global defaults ← per-key settings). The env var still works exactly as before — it still wins if set — but it is now explicitly a **local debug override**: it overrides what the server resolved for this one client, and does not change what any other client sees or what is stored on the server. If you want a setting to apply for everyone, set it once server-side (`PUT /v1/settings/defaults`, `MEMINI_CLIENT_DEFAULTS`, or per-key via `PUT /v1/self/settings`) instead of exporting it on every machine.

### Pins replace overrides.json

`~/.config/memini/overrides.json` — the per-machine namespace override file — is retired in favor of server-side **pins** (`/v1/pins`, `/memini:namespace <ns>`). A pin is the same idea (pin one project to one namespace) but lives on the server, so it follows you across machines instead of being stuck on whichever one you set it on.

Migration is automatic and needs nothing from you in the common case: the first time a project's handshake succeeds and reports no pin, `SessionStart` reads a matching `overrides.json` entry (read-only — it is never written or cleared) and `PUT`s it to `/v1/pins`, printing one line on success:

```
[memini] migrated your local namespace override for this project to a server pin
```

The pin that creates is exactly what makes this idempotent: the next handshake reports `namespace_source: "pin"`, so the migration never fires twice for the same project. A failed `PUT` (server hiccup) is fail-soft — no crash, no error surfaced beyond a stderr note — and is retried the same way next session.

To migrate every project on a machine at once (e.g. right after upgrading, before you have opened each one), run:

```
/memini:namespace --migrate
```

It prints a `key -> namespace -> status` table (`migrated` / `already-pinned` / `failed`) and, only on full success, renames the file to `overrides.json.migrated`. A partial failure leaves the file in place so a re-run retries just what did not land. It also checks `~/.config/memini/config.json` for the older `tenantRoots`/`template` tenancy config a couple of integrations still read — that one cannot be auto-translated, so it is printed with instructions to recreate it by hand as a `namespace_prefix` on the relevant API keys, or as per-project pins.

### The one capability regression: no offline pinning

Setting or clearing a pin needs the server reachable, because the pin itself is server-side state. The old `overrides.json` was a local file, so it worked offline. If you need to pin a namespace with no server available, the escape hatch is the same variable that has always worked degraded:

```sh
export MEMINI_NAMESPACE=<namespace>
```

Degraded resolution honors it exactly as before. It just does not follow you to another machine the way a real pin does — set the pin for real (`/memini:namespace <ns>`) once the server is back.

### Windows: no `/proc`

The MCP `headersHelper` recovers the project directory by walking the process tree (`/proc` on Linux, `lsof` on macOS) so it can resolve a namespace before any hook has run. Windows has neither. On the **very first** MCP connect, before any hook has populated the per-session cache the helper reads on every connect after that, this means the helper emits **auth-only headers** — the bearer token, no `X-Memini-Namespace` — and the server applies the authenticating key's `default_namespace` (or the server default) for that one connection. Once a hook has fired once (which happens on ordinary use, well before most agents make their first tool call), the cache exists and every later connect resolves the real per-project namespace normally. This is a first-connect gap on Windows specifically, not a persistent behavior difference.

### `MEMINI_CLIENT_DEFAULTS` for GitOps / Helm

If you manage global behavior defaults declaratively rather than through the admin UI or `PUT /v1/settings/defaults`, set `MEMINI_CLIENT_DEFAULTS` as a **server** env var — one JSON-encoded `ClientSettings` object. It becomes the global-defaults layer and locks it read-only (`PUT /v1/settings/defaults` returns 409 while it is set, so nobody can drift it back out from under your GitOps repo). In `charts/memini/values.yaml`:

```yaml
env:
  MEMINI_CLIENT_DEFAULTS: '{"capture_turns":false,"recall_limit":5}'
```

See [`MEMINI_CLIENT_DEFAULTS`](../reference/configuration.md#memini_client_defaults) for the full validation rules (fail-loud at boot, same as `MEMINI_API_KEYS_FILE`) and the [homelab guide](../guides/homelab-team.md) for more on managing a fleet this way.

## Client-side: Claude Code / Codex / Cursor plugin behaviour changes

### The plugin now honours `capture` and `min_capture_chars`

The hook plugin used to gate per-turn capture on `capture_turns` alone. The `capture` setting (`MEMINI_CAPTURE`) and `min_capture_chars` (`MEMINI_MIN_CAPTURE_CHARS`) were resolved but never read, so a deployment that turned `capture` off for a key or globally still got a turn capture from every Claude Code turn.

Both are now honoured: turn capture runs only when `capture` and `capture_turns` are both on, and a turn whose user message is shorter than `min_capture_chars` is skipped. The defaults are `true` and `0`, so nothing changes unless you set them. If you already run with `capture=false`, Claude Code sessions stop writing turn captures after the plugin update, which is what the setting says. Session digests (`session_digest`) are a separate switch and are unaffected.

Two related changes in the Stop hook: it no longer writes anything when the session has no server handshake (server unreachable), and a legacy inline `<memory>` block is stored once per session instead of once per turn.

### Recall that blocks the agent now has a 2 second budget

Per-prompt recall (`UserPromptSubmit`) and pre-tool recall (`PreToolUse`) used to wait up to the request timeout (`MEMINI_TIMEOUT_MS`, 30 s by default) on every prompt and tool call, so an unreachable or wedged server stalled the agent. They now give up after `MEMINI_RECALL_BUDGET_MS` (default `2000`, the same variable and default the opencode plugin already uses) and the turn proceeds without recalled memories.

If your server legitimately takes longer than 2 seconds to answer a search (a cross-encoder reranker, a cold model), hook recall will come back empty after this update. Set `MEMINI_RECALL_BUDGET_MS` in the agent's environment to a value above your search latency, or to `0` so that only `MEMINI_TIMEOUT_MS` applies. Either way the host's hook timeout is the outer limit: the plugin declares 25 seconds for Claude Code's `UserPromptSubmit` (the host discards output after 30) and 30 seconds for Codex's prompt and pre-tool hooks. The budget is a client environment variable, not a server-pushed setting. Explicit `memory_recall` tool calls are not affected.

Also in this update: when the session handshake fails, `SessionStart` no longer attempts the briefing fetch and `Stop` no longer attempts its writes, since both would only wait out the same unreachable server.

### Hook recall no longer goes quiet after ten minutes or a `cd`

Per-prompt and pre-tool recall read the session's cached handshake and never refresh it themselves. The cache entry was valid for ten minutes and for one exact working directory, so recall silently stopped during a turn longer than ten minutes, on the first prompt after a pause, and whenever the agent changed into a subdirectory. Those hooks now accept an entry up to one hour old and match it on the repository (remote and git toplevel) rather than the exact directory. Hooks that handshake (session start, turn end) still refresh an entry older than ten minutes, so a changed pin or setting reaches a running session at its next turn end as before; within a turn, the recall hooks can act on settings up to an hour old.

The cache file is now named after the session id rather than the harness process id (`pid-<number>.handshake.json` in `$XDG_CACHE_HOME/memini/sessions/`, with a number derived from the session id). Entries under the old name are still read for this release, and Claude Code and Codex keep writing one for the MCP headers helper. Nothing to do on upgrade.

### Cursor: recall moved to where the host can deliver it

Cursor's `beforeSubmitPrompt` and `preToolUse` hooks have no output that reaches the model, so the recall the plugin ran there was searched, logged in the activity feed, and recorded as "already in context" without the model ever seeing it. The plugin no longer searches on `beforeSubmitPrompt`; per-file recall now runs from `postToolUse` and is delivered as `additional_context` after the tool result; and the plugin ships an always-apply rule (`rules/memini.mdc`) asking the agent to call `memory_recall` at the start of a task. Expect fewer `prompt` and `pretool` recall events from Cursor sessions in the activity feed. A local install must be a copy of the plugin directory, not a symlink; re-copy it to pick up the new hooks file and rule.

### Claude Code: the plugin's slash commands are now its skills

The Claude Code plugin shipped a `commands/` directory holding nine commands that duplicated nine of its ten skills, so each appeared twice. The directory is gone and the manifest no longer declares `commands`. Claude Code exposes plugin skills under the same names, so `/memini:status`, `/memini:namespace`, `/memini:remember`, `/memini:recall`, `/memini:pin`, `/memini:handoff`, `/memini:forget`, `/memini:doctor` and `/memini:backfill` keep working. One visible difference: `/memini:backfill` now shows a dry-run preview before importing, as the skill always did. Run `/reload-plugins` after updating.

### Codex: recall on `apply_patch`, and explicit hook timeouts

The Codex pre-tool hook was spawned on every `Bash` and `apply_patch` call but could never inject anything: the tool allowlist rejected both and the patch payload carries no file path field. It now treats `apply_patch` as an edit, recalls once per file named in the patch (when `inject_pretool_tools` allows `Edit`, `Write` or `apply_patch`), and is no longer spawned on `Bash`. Expect `pretool` recall events from Codex sessions where there were none.

Every Codex hook entry now sets a `timeout` in seconds (10 to 60, depending on the hook) instead of inheriting Codex's 600 second default.

### `<private>` spans are stripped before capture

The Claude Code, Codex and Cursor plugin now removes text wrapped in `<private>…</private>` before it stores or sends anything: turn captures, the Stop checkpoint, the PreCompact and SessionEnd digests, buffered shell commands, legacy `<memory>` blocks, and the per-prompt recall query. An unclosed `<private>` removes everything after it, and a user message that is private in full skips that turn's capture. Text that does not contain the tag is captured exactly as before. The rules and limits are in the [plugin README](../../plugin/README.md#capture-controls). The pi, OpenClaw, opencode, Hermes and Open WebUI integrations strip too: see [the entry below](#private-spans-are-stripped-by-the-other-integrations-too).

### A skill to pause and resume capture

New skill `capture` (`/memini:capture pause`, `resume`, `status` on Claude Code). A pause stops turn capture, checkpoints, session digests, tool-event buffering and the auto-save nudge for the project, or with `--session <id>` for one Claude Code session; recall is unaffected. The flag is a local file under `$XDG_CACHE_HOME/memini/capture-paused/`. Nothing changes until someone runs it. Codex users who list skills will see eleven instead of ten; run `/reload-plugins` (Claude Code) or start a new thread (Codex) to pick it up.

### Capture writes that fail on an unreachable server are queued and retried

Until now a turn capture, pre-compaction checkpoint or session digest that hit a network error or a 5xx was dropped. The Claude Code, Codex and Cursor plugin now keeps such a write in `$XDG_CACHE_HOME/memini/retry-queue/` (one file per write, mode 0600, no API key inside; at most 200 writes and 1 MiB, oldest dropped first, 7 days) and sends it again at the next session start or turn end that reaches the server. A 4xx is still not retried.

What you may notice:

- Memories from an outage appear after the server is back, with `created_at` at delivery time and `valid_from` at the time of the original attempt.
- A session digest cut off by the host's `SessionEnd` time limit is delivered by the next session instead of being lost.
- During an outage, a turn end with a handshake from the last hour on disk now queues its captures under that namespace; before, it wrote nothing.
- A turn capture whose request timed out after the server stored it is stored twice once the queue is delivered.
- Session start and turn end can take up to 2 and 3 seconds longer while there is a queue to deliver.

To discard queued writes, delete the directory. Details are in the [plugin README](../../plugin/README.md#writes-that-fail-while-the-server-is-unreachable).

### Claude Code: failed shell commands reach the session digest

Claude Code runs `PostToolUse` only after a tool succeeds, so a shell command that exited non-zero was never buffered and the digest's `(failed)` marker never appeared for Claude Code sessions. The plugin now also handles `PostToolUseFailure` for `Bash`: the command is buffered as failed (the error output is not stored) and digests read "Ran: npm test (failed); npm test". Expect failed commands in session digests and Stop checkpoints where there were none. Interrupted commands are not recorded. Run `/reload-plugins` after updating.

### Claude Code: subagents get a short briefing

Subagents started with the Agent tool used to begin with no memory context, because the session briefing goes to the main conversation only. The plugin now handles `SubagentStart` and gives each subagent a small read-only block: up to three pinned memories, three facts and three how-tos, about 250 tokens, with no recent-activity section and no save directive. The session's own briefing settings still apply underneath (`inject_briefing_pinned`, `inject_briefing_facts`, `inject_briefing_procedures` set to `0` remove that section; a smaller `inject_briefing_max_tok` wins).

Cost: one briefing request per session every five minutes at most (the text is cached under `$XDG_CACHE_HOME/memini/sessions/`), bounded by `MEMINI_RECALL_BUDGET_MS`; without a cached handshake, or when the server is slow or down, the subagent starts without it. Expect more briefing requests in the activity feed and slightly larger subagent contexts. Set `MEMINI_SUBAGENT_BRIEFING=0` in the agent's environment to turn it off. This is a client environment variable, not a server-pushed setting. Run `/reload-plugins` after updating.

### Claude Code: a `cd` into another project refreshes the namespace at once

When a shell command moved a Claude Code session into a different project, the cached handshake was replaced only by the next prompt or file recall, inside its 2 second budget. The plugin now handles `CwdChanged` as a background (`async`) hook and does that handshake as soon as the directory changes; a move inside the same repository does nothing. Nothing is injected and the shell command does not wait for it. The MCP tools still take their namespace when the MCP server connects, so they follow only after `/reload-plugins` or a reconnect, as before.

### Claude Code: the API key can be set in the plugin's settings

The Claude Code plugin declares an optional, sensitive `api_key` setting. Claude Code asks for it when the plugin is enabled and keeps it in its secure storage; leaving it empty changes nothing. `MEMINI_API_KEY` still wins whenever it is set, including set to empty. The server URL stays in `MEMINI_BASE_URL`: Claude Code does not pass plugin settings to the MCP header helper, so the key reaches the MCP tools through the credentials file the SessionStart hook already writes. Codex and Cursor do not read the setting.

### Claude Code: the plugin declares Claude Code 2.1.83 or later

The plugin's `plugin.json` now carries `"engines": { "claude-code": ">=2.1.83" }`, the first version with the `CwdChanged` event the hooks register. Claude Code 2.1.323 and later refuse to install or update the plugin on an older version; earlier versions ignore the field. It is set in `plugin.json` only, not in the marketplace entry, because Claude Code 2.0.15 to 2.1.75 reject a whole `marketplace.json` whose entries carry it.

### Claude Code: the Stop hook's server writes moved to a background hook

The plugin's `Stop` hook did everything in one process: the checkpoint, the turn capture, the legacy `<memory>` scrape, then the auto-save decision. The agent waited for all of it, including a slow or unreachable server. On Claude Code it is now two hooks on the same event. The synchronous one makes the auto-save decision exactly as before and writes nothing to the server. The other is declared `async: true` and does the writes; it passes its payload to a detached process and exits, so the writes also complete when a `claude -p` session ends right after the turn. Codex and Cursor are unchanged.

What you may notice:

- Turn ends no longer wait on capture. With verbose output on, Claude Code lists a second, background Stop hook.
- A short-lived `node` process outlives the turn (and, in `claude -p`, the session) by up to `MEMINI_TIMEOUT_MS` per write.
- A turn capture can now arrive after the next prompt has started; recall already excludes the session's own fresh captures.
- The last captured turn and the scraped-block fingerprints moved from `<session>.savestate` to `<session>.capturestate` in `$XDG_CACHE_HOME/memini/sessions/`. The old fields are still read, so a session upgraded in place does not capture a turn twice.

Run `/reload-plugins` after updating.

### `<private>` spans are stripped by the other integrations too

The opencode plugin (both generations), the Pi extension, the OpenClaw plugin, the Hermes provider and the Open WebUI filter now remove text wrapped in `<private>…</private>` from what they send on their own: the per-prompt recall query and both sides of the captured turn, on Pi the shell commands listed in a pre-compaction checkpoint or session digest, and on Hermes the mirrored `MEMORY.md` / `USER.md` entries (an entry that is private in full is no longer mirrored). The rule is the one the Claude Code, Codex and Cursor plugin applies ([above](#private-spans-are-stripped-before-capture)); in addition, a prompt that is private in full is not searched, and a turn whose reply is private in full is not captured. Explicit memory tool calls are not filtered, and the message itself still reaches the model.

### opencode and Hermes now honour `min_capture_chars`

The opencode plugin (both generations) and the Hermes provider captured every turn whatever `min_capture_chars` said; the hook plugin, Pi and OpenClaw already skipped a turn whose user message is shorter than it. Both now do the same, reading the server setting, `MEMINI_MIN_CAPTURE_CHARS`, and on opencode the `min_capture_chars` option. The default is `0`, so nothing changes unless you set it. If your server already sets `min_capture_chars`, opencode and Hermes stop storing turns whose user message is shorter than that.

### `MEMINI_REQUIRE_HTTPS=true` now refuses on every integration

The opencode plugin, Pi, OpenClaw and Hermes refused to send an API key over plaintext HTTP to a remote host only when `MEMINI_REQUIRE_HTTPS` was exactly `1`; any other value only logged a warning. They now read it like the hook plugin does: any value other than empty, `0`, `false`, `no` or `off` (any case) refuses. If you set it to `true` and an agent reaches the server over plaintext `http://` at an address other than localhost (an in-cluster Service URL, for example), that agent now sends nothing and recalls and captures nothing, where it used to warn. Use HTTPS, or unset the variable.

### Pi, OpenClaw and Open WebUI: per-prompt recall now has a 2 second limit

Per-prompt recall on Pi (`before_agent_start`), OpenClaw (`before_prompt_build`) and the Open WebUI filter (`inlet`) used to wait up to the request timeout (`MEMINI_TIMEOUT_MS` on Pi, the `timeout_ms` option or Valve on the other two, 30 s by default; Open WebUI retries once on some failures, so up to 60 s there) when the server was slow or unreachable, so a remote server that stopped answering held up every prompt. They now give up after `MEMINI_RECALL_BUDGET_MS` (default `2000`, the variable and default the hook plugin and opencode already use) and the prompt proceeds without recalled memories, with nothing reported. OpenClaw's new `recall_budget_ms` plugin option and Open WebUI's new `recall_budget_ms` Valve set the same limit and win over the variable. The session briefing, captures, checkpoints and explicit tool calls such as `memory_recall` keep their request timeout. The server handshake keeps its own 2.5 s limit: when its ten-minute cache has expired and the server does not answer, one prompt can wait up to 2.5 s for it.

If your server takes longer than 2 seconds to answer a search (a cross-encoder reranker, a cold model), per-prompt recall comes back empty after this update. Set `MEMINI_RECALL_BUDGET_MS` in the environment of the agent, the OpenClaw gateway or the Open WebUI server above your search latency, or to `0` to wait for the request timeout as before. On OpenClaw you can set `recall_budget_ms` in the plugin config instead, and on Open WebUI the `recall_budget_ms` Valve of the filter.

### OpenClaw: the plugin saves memories before a compaction and serves host memory search

When the plugin owns the memory slot, OpenClaw now runs a silent turn on the session model shortly before a compaction and asks it to save durable facts with `memory_remember`. This costs an extra model turn and can add memories. It needs `expose_tools` (on by default) and does not run with `skip_without_agent: true`. To turn it off, set `agents.defaults.compaction.memoryFlush.enabled: false` in `openclaw.json`.

OpenClaw's own memory features (`memory.search` v2, `memory.get`, `memory.status`, doctor, voice fast context) can now read from memini. Operator requests get the agent's namespace. Requests made for a session are refused while `sender_access`, `namespace_per_user_or_sender` or `recall_per_model_provider` is configured, because OpenClaw does not tell the plugin which sender or model they are for. Per-prompt recall and the `memory_*` tools apply those settings as before.

With `MEMINI_REQUIRE_HTTPS` on and an API key set, `/memini-status` against a remote `http://` server now returns the refusal instead of a report; it used to send the key. Use an `https://` URL.

### Codex: the session digest is written at `SessionEnd`

The Codex hooks file now registers `SessionEnd` (added to Codex in July 2026; a Codex without the event ignores the entry). When a thread is torn down the plugin deletes the session's local state and writes the same final session digest it writes on Claude Code, replacing that session's `Stop` checkpoint. Codex gives the hook at most 3 seconds: the digest is queued before it is sent, so one that is cut off is delivered by the next session. Codex lists one more hook under `/hooks` to review and trust; until it is trusted nothing changes. `MEMINI_SESSION_DIGEST=0` (or the server setting) still turns the digest off.

### Codex: opt-in turn capture from the hook payloads

New client environment variable `MEMINI_CODEX_CAPTURE_TURNS` (default off). With it set to `1`, the Codex hooks store each user and assistant turn as an episodic memory, as the Claude Code plugin does, without reading Codex's transcript: the prompt is set aside at `UserPromptSubmit` and paired with the `last_assistant_message` of the `Stop` that carries the same `turn_id`. `MEMINI_CAPTURE`, `MEMINI_CAPTURE_TURNS`, `MEMINI_MIN_CAPTURE_CHARS`, the capture length limits, the capture pause and `<private>` stripping all apply. Unset, nothing is captured or set aside and Codex behaves as before.

### opencode 1.x: recall starts fresh after a compaction

The opencode 1.x plugin now listens to `experimental.session.compacting` and forgets which memories the compacted session was shown. Before, a memory injected shortly before a compaction stayed suppressed for the rest of its cooldown (30 minutes and 3 prompts by default) although the compaction had removed it from the context; now the next prompt can recall it again. The compaction prompt is not changed, nothing is sent to the server, and an opencode build without the hook is unaffected.

### opencode 2.x: the plugin can register the MCP server itself (opt-in)

New plugin option `mcp_register` (default off, opencode 2.x module only). With `"mcp_register": true` and no `mcp` entry named `memini` (or the name in `mcp_server`) in the config, the plugin adds one for the location it is loaded in, with the URL, `MEMINI_API_KEY`, `MEMINI_HOME` and namespace its hooks already use, so the memory tools need no hand-written `mcp` block. An entry the config defines is never replaced; it keeps getting only the namespace header, as before. Unset, nothing changes. On an opencode build whose plugin API cannot add servers the option does nothing.

### GitHub Copilot CLI: the plugin has its own manifest and hooks

The plugin directory now carries `.github/plugin/plugin.json`, `hooks/hooks.copilot.json` and `.mcp.copilot.json`. Copilot CLI reads that manifest before `.claude-plugin/plugin.json`, so a Copilot CLI install that was loading the Claude Code manifest and hooks switches to the Copilot ones on its next update: the session-start briefing arrives as `additionalContext`, file recall runs after `view`, `edit` and `create`, there is no `PreToolUse` hook, and the `Stop` hook no longer asks for another turn. The Copilot manifest bundles no MCP server: an install that was getting the memory tools from the Claude Code `.mcp.json` (whose `${MEMINI_BASE_URL}` Copilot CLI does not expand) adds its own entry in `~/.copilot/mcp-config.json`, as the plugin README shows. Claude Code, Codex and Cursor do not read the new files. The wiring has not been run on a real Copilot CLI; see the plugin README.
