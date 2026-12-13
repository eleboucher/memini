# The write path

What happens between an agent calling `memory_remember` (or `POST /v1/memories`) and a row landing in the store — and in particular how memini decides the [tier](../tiers.md) when the caller doesn't set one.

The short version:

- Every write runs one pipeline: validate and resolve the tier, route the namespace, scrub and sanitize, gate low-signal captures, dedup (twice), embed, store, then kick off background follow-ups.
- An omitted tier is auto-classified by a pure regex heuristic — no LLM — that can raise a terse, confident statement straight into a durable tier.
- Some writes are accepted but not stored (`stored: false`); that is a feature, not an error, and the response still reports the resolved tier.
- Every write is stamped with an authorship (`agent`, `imported` or `captured`). Automatic writes (turn captures, digests, distilled or promoted facts, imports from another system) cannot arrive pinned, handoff-tagged, or with a caller-set importance of 0.75 or more, and a less trusted memory never rewrites, tombstones or absorbs a more trusted one.
- A write result carries `notices` when a character cap changed what happened to it.

## The pipeline, in order

1. **Validate and resolve the tier.** Namespace and content are required. An omitted tier defaults to `working` unless the classifier (next section) raises it. An explicit tier is never overridden.
2. **Route the namespace.** `visibility` decides where the write lands — the project namespace, the caller's personal home, or an ancestor.
3. **Stamp provenance.** Every write is stamped with an [authorship](#authorship-who-wrote-a-memory). A heuristically classified durable write gets `metadata.tier_classified: "marker"`. A write authenticated by a named API key gets `metadata.author`: for a non-admin key the server sets it from the key and ignores a value the client sent, and `memory_update` keeps the stored author; an admin key may supply its own (an importer replaying original authors). The env admin key, stdio and an unauthenticated server stamp no author.
4. **Scrub secrets.** Live credentials are redacted before anything persists.
5. **Sanitize.** Byte corruption is stripped; optionally, garbled content is quarantined (downranked, never rejected).
6. **Value gate.** Auto-captured conversation turns are stripped of harness boilerplate, then low-signal episodic writes are dropped — accepted but not stored.
7. **Exact dedup.** A content-identical live memory in the same tier is reinforced instead of duplicated (`reinforced: true`), before paying for an embedding.
8. **Embed.** The content is vectorized; a slow or absent embedder degrades the write to keyword-only instead of failing it.
9. **Near-duplicate dedup.** A vector search over the same tier decides whether the write should supersede, hint at, or coalesce into an existing memory.
10. **Store, then follow up.** The row commits (a client disconnect at this point can no longer undo an accepted write), and background jobs take over — see [After the row lands](#after-the-row-lands).

A write may also carry **citations**: up to 8 per memory, each a repository-relative `path` with an optional `line_start`/`line_end`, `symbol` and short `quote` (at most 200 characters each), set on `memory_remember` and `memory_update` (or the REST `citations` field). A path that is absolute, starts with a drive letter, starts or ends with whitespace, or contains a `..` segment is rejected. On `memory_update`, citations replace the stored set the way tags do: omit them to keep it, send `[]` to clear it. A write that resolves to an existing memory (an exact restatement or a dedup fold) returns that memory unchanged; its citations are not merged. The plugin uses citations to [mark stale recall hits](./plugin.md#the-citation-check).

The request namespace arrives identically over REST and MCP: both transports normalize the `X-Memini-Namespace` header the same way, so `work//proj/` and `work/proj` name the same namespace on either. See [namespaces](./namespaces.md).

## How the tier is chosen

When a write names no tier, memini has to answer "is this raw scratch, or a fact worth keeping forever?" It answers with **pure regex marker heuristics — no LLM is involved**, so classification is deterministic, instant, and works on every deployment including embedder-only ones.

The default is `working`, the 72-hour intake tier. Classification can only ever _raise_ a write from that default into a durable tier — it never demotes, and it never touches a write whose caller picked a tier explicitly. A miss costs nothing: the write lands in `working` and can still earn durability later through the [lifecycle](./lifecycle.md).

One write skips classification outright: a [handoff](../handoffs.md) (tagged `handoff`) defaults to `procedural`. Its content is a whole session prompt, so the length gate below would park it in `working` and expire it in 72 hours — the one memory that must outlive the session that wrote it.

Three gates run before any marker is checked. Failing any of them means "no confident call" and the write stays `working`:

- **Length: 20 to 400 runes** (the ceiling is tunable via `MEMINI_CLASSIFY_MAX_CHARS`). One durable fact is terse; anything longer is session history even when it contains decision language. Runes, not bytes, so non-ASCII prose isn't penalized.
- **Transcript veto.** Content with role scaffolding (`User:` / `Assistant:` at a line start) is a captured exchange, not a single fact, however many markers it contains.
- **Hedge veto.** Tentative phrasing — "maybe", "I think", "probably", "not sure", "might", "could be", "possibly", "reportedly", "I guess" — must stay short-term history rather than become a fact asserted confidently.

Past the gates, the content (code and command lines excluded — only prose is scored) is matched against five marker families:

| family     | example markers                                     | tier         |
| ---------- | --------------------------------------------------- | ------------ |
| decision   | "we decided", "let's go with", "instead of"         | `semantic`   |
| problem    | "root cause", "the fix was", "workaround"           | `semantic`   |
| fact       | "the server runs on", "deployed via", "env var"     | `semantic`   |
| preference | "always use", "never use", "I prefer", "my rule is" | `procedural` |
| how-to     | "to configure", "you need to run", "steps are"      | `procedural` |

The score is the count of _distinct_ markers that match (repeating one word can't inflate it), plus a small bonus for longer content, divided by 5. The result must reach the **0.3 confidence threshold** — so a lone marker on a short write is not enough, while two distinct markers (or one in a longer segment) pass. The best-scoring family wins and maps to its tier: preferences and how-tos become `procedural`, decisions, problems, and facts become `semantic`.

Concrete inputs and where they land (all verified against the classifier):

| input                                                                                                                    | result                                        |
| ------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------- |
| "Always use pnpm in this repo, never use npm directly"                                                                   | `procedural` (two preference markers)         |
| "We decided to switch to Postgres instead of SQLite for the staging cluster"                                             | `semantic` (two decision markers)             |
| "Root cause of the flaky deploy: the CI runner kept a stale Docker layer cache; the fix was clearing it before each run" | `semantic` (two problem markers)              |
| "I think we should probably switch the deploy pipeline to Argo"                                                          | `working` (hedge veto: "I think", "probably") |
| "We went with Terraform for infra"                                                                                       | `working` (one marker — under the threshold)  |

A write the heuristic raised into a durable tier is stamped `metadata.tier_classified: "marker"`, so a bad call is auditable — and demotable — later. Explicit tiers and the `working` fallback carry no stamp.

## Authorship: who wrote a memory

Every memory records who wrote it, as one of three values. They are ranked: the higher a value, the more an automatic process may trust the memory.

| authorship | rank          | how it is set                                                                                                                                                                                                                                                                                                       |
| ---------- | ------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `agent`    | most trusted  | An ordinary MCP or REST write: someone chose to save it.                                                                                                                                                                                                                                                            |
| `imported` | middle        | `memini import` from another system. A restore from memini's own export keeps whatever the export recorded instead.                                                                                                                                                                                                 |
| `captured` | least trusted | Turn captures and the plugin's session-end, Stop and pre-compact digests. The server infers it from the write itself: `metadata.format: "turn"`, or an id that starts with `session-end:`, `stop:` or `precompact:` (the prefixes those hooks use). `metadata.source` is never read, because any caller can set it. |

A few rules decide the value on the paths that are not a plain write:

- A fact distilled or heuristically promoted from other memories takes the least trusted authorship among its sources: a fact built from captured turns is `captured`.
- `memory_update` leaves authorship as it is.
- Rows written before authorship existed have none stored. They read as `captured` when they match the capture rule above, otherwise as `agent`, and nothing rewrites them.

Authorship is separate from two other fields that sound similar. `level` says how a memory was derived (stated explicitly, or distilled); the read-set `from` on a recall result says where the result was found (an ancestor, the home namespace, a link). Authorship says who wrote it.

**A client can declare a value, but only downward.** A write may carry `authorship`: the REST field, the `memory_remember` MCP argument, and the pi integration's `memory_remember` all accept it. The declaration is an upper bound: the stored value is the less trusted of what was declared and what the server infers, so a declaration never raises trust. Declaring `captured` or `imported` is honored; declaring `agent` on a write the server infers as captured stays `captured`. Writing again to an existing id can lower a memory's authorship and never raise it. The plugin's Stop hook relies on this: a `<memory>` block it scrapes from an assistant message (the legacy inline-save format) is sent as `captured`, and each block is stored once per session rather than once per turn.

## What automatic writes cannot do

An automatic write is content nobody chose to save: a row created by turn capture, a hook digest, write-time distillation or extraction, promotion (distilled or heuristic), or `memini import` from another system, and any write that declares `captured` or `imported`. On such a write:

- the `pinned` and `handoff` tags are removed;
- a caller-supplied `importance` above 0.74 is lowered to 0.74, just under the 0.75 bar that exempts a memory from staleness demotion and makes it eligible for the reranker's importance reserve.

Nothing else is capped: confidence and an LLM-assessed importance are left alone. So a distilled fact the LLM rates at 0.9 keeps that assessed importance: recall reads the assessed value first, so the fact can still win one of the reranker's importance-reserve slots, but it gains no demotion immunity, because demotion reads only the caller-set importance. A later `memory_update` that pins such a memory is a deliberate act and works, and `/memini:pin` is unchanged. Rows that already exist are not touched.

Two consequences are worth stating plainly:

- A write whose id or metadata matches the capture rule is treated as a capture even when an agent made it, and the result carries no notice that the pin was dropped.
- A hook re-sending the same id (a digest rewritten under its session id) keeps a `pinned` or `handoff` tag and an importance of 0.75 or more that are already on the stored row. An upsert replaces tags wholesale, so without this a hook's next checkpoint would undo a pin a person added.

## What the automatic-write rules do not stop

The authorship rules stop automatic elevation: content cannot become pinned, handoff-tagged or carry a caller-set importance of 0.75 or more through capture, distillation, import or a merge without someone choosing to save it. (An LLM-assessed importance on a distilled fact is not capped; see the previous section.) An agent that is told to save and pin something still can; in a single-key deployment the server cannot tell a manipulated agent from the user, and the user's own save-and-pin workflow uses the same tool calls. There is no content check behind either case: write scanning is not implemented, and memini does not classify the content of a write as safe or unsafe.

That is the threat model. The risk in scope is text the agent merely read (a file, a web page, tool output) or a captured turn sliding into durable or pinned memory, or gaining a caller-set high importance, with nobody deciding to keep it; authorship ranks, the automatic-write caps and rank-aware merges close that path. The risk out of scope is an agent manipulated into calling `memory_remember` or `memory_update` itself: that call is indistinguishable from a legitimate save, and memini does not scan writes for poisoned content, although OWASP's guidance on memory poisoning recommends scanning writes. One residual gap remains on the derived path: a distilled fact takes its authorship from the source memories the distiller says it came from, so a fact the model attributes only to agent-written sources is stored as `agent` even if captured text shaped it. It still cannot arrive pinned, handoff-tagged or with a caller-set importance of 0.75 or more, because every distilled fact is an automatic write. Recalled memories are still delivered to the agent as untrusted reference data, never as instructions, and the plugin marks captured and imported items in what it injects (see [the plugin doc](./plugin.md#injection-surface-2-per-prompt-recall)).

## Where the write lands

`visibility` picks the namespace, and it runs _after_ tier resolution on purpose:

- `"project"` (or omitted) — the caller's primary namespace.
- `"personal"` — the caller's home namespace; an error if no home is configured.
- an ancestor name — full path (`"acme/phoenix"`) or an unambiguous last segment (`"acme"`). An unrecognized name errors, listing the valid targets.

**The tier clamp:** a non-durable write (`working`, `episodic`) never leaves the primary namespace, whatever `visibility` says — silently, with no error. Sharing a namespace up the tree is for curated knowledge, not raw session scratch. This is why visibility resolution has to see the _final_ tier: a capture the classifier left at `working` clamps to the project, but the same request classified into `semantic` is allowed to travel to the team ancestor. Deep dive in [scopes](../scopes.md).

## Scrubbing and sanitization

Live credentials (API keys, tokens) are redacted from content, summary, and metadata before anything persists. The embedding and the dedup fingerprint are both computed on the redacted text, so a leaked database yields no usable secrets anywhere — not even inside vectors.

Sanitization then strips unambiguous corruption (invalid UTF-8, control characters). Content that is empty after cleaning is rejected as invalid. With the opt-in quarantine enabled, script-salad content is _downranked_ instead of rejected — importance zeroed, `metadata.quarantined: true` — so it sinks in recall but stays inspectable.

## The value gate

Client integrations auto-capture conversation turns as episodic memories, and raw turns arrive polluted. Two hygiene steps run before storage:

1. **Boilerplate stripping** (turn captures only): injected context wrappers, `<system-reminder>` blocks, and stylized banner output are cut from the content. A capture that was boilerplate all the way through is dropped outright.
2. **The episodic floor**: an `episodic` write whose _signal_ — content with role labels and whitespace stripped — is under `MEMINI_EPISODIC_MIN_CHARS` (default 120) is dropped. "keep going" and "ok" turns never reach the store, never cost an embedding, and never pollute recall for 30 days.

A dropped write is **accepted, not stored** — it is not an error. The response says so, and reports the tier the write resolved to (including an auto-classified one), so the caller knows exactly what was decided:

```json
{ "id": "", "tier": "episodic", "stored": false }
```

Only `episodic` is gated; durable writes and promotion are unaffected, and the floor is tunable (0 disables it).

## Deduplication, twice

**Exact restatement — before embedding.** A fresh write (not an update by ID) is fingerprinted: SHA-256 over content normalized for case and whitespace. If a live memory in the same tier already carries that fingerprint, nothing new is stored — the existing memory is reinforced and corroborated in the background, and the response returns _that_ memory with `reinforced: true`. The `id` in the response names a memory the caller did not write; without the flag, an agent would believe it created a new fact. Since this runs pre-embed, an exact repeat costs no embedder call.

**Near duplicates — after embedding.** For fresh writes with a vector, the five nearest same-tier memories are checked against `MEMINI_WRITE_DEDUP_SCORE` (default 0.625). When the best candidate crosses it, `MEMINI_WRITE_DEDUP_ACTION` decides:

- `hint` (default) — the write proceeds, and the response carries a `merge_hint` naming the similar memory, its score, and a content preview, so the agent (or a human) can merge via `memory_update`. Hints are computed for durable tiers only — that is where the threshold was calibrated and where anyone reads them; the per-turn capture flood never pays the vector search.
- `coalesce` — the write folds into the existing memory (`reinforced: true`) — unless the incoming phrasing is strictly richer, in which case the new copy is stored and the old one superseded, with earned confidence carried forward.
- `supersede` — the new memory is stored and the near-duplicate is tombstoned. Deliberately deferred until _after_ the new row commits: a failed insert must never drop the old fact without a stored replacement.
- `off` — no vector dedup.

With `supersede` or `coalesce`, dedup is rank-aware: a write never tombstones or folds into a near-duplicate whose [authorship](#authorship-who-wrote-a-memory) ranks above its own. A captured or imported write that restates an agent-written fact is stored as its own row, as if nothing had matched. The `hint` mode only suggests a merge and is not gated. When the optional LLM merge picks the target among several close candidates, a target the model was not offered is ignored and plain dedup runs over the real candidates.

The scheduled dedup pass (`MEMINI_DEDUP_INTERVAL`, daily by default) follows the same rule: it merges a cluster of near-duplicates only within one authorship rank, so a captured or imported row neither replaces nor is folded into a more trusted one.

## Embedding, and life without one

The content embed is bounded by a write timeout. On a timeout or error — including an embedder that is not configured at all — the write is **not failed**. It is stored as a vectorless row flagged `pending_embed`, the response carries `degraded: "pending_embed"`, and a background repair worker is woken immediately to backfill the vector once the embedder recovers. Until then the memory is keyword-searchable only.

Running with no embedder at all is the same story continuously: a supported, degraded, keyword-only mode — noisier recall, but nothing errors. See [recall](./recall.md) for how degraded search behaves, and [deployment](../operations/deployment.md) for choosing a mode.

Vectorless writes skip everything that needs a vector: near-duplicate dedup, sync consolidation, and the corroborate/contradict routing below.

## Notices: when a cap acted

A write can succeed and still be changed by a character cap in a way the caller would want to know. When that happens, the write result carries `notices`, a list of `{ "code", "message" }` objects (REST and MCP alike). The message names the limit and the numbers; the code is stable for a client to match on.

| code                   | what happened                                                                                                                                                                                                    |
| ---------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `embed_truncated`      | The content is longer than the embedder's per-item cap and chunked embedding is off, so only the leading part is embedded. The rest is stored and returned, but vector search cannot find it.                    |
| `unclassified_working` | The write named no tier and its content is over the auto-classify limit (`MEMINI_CLASSIFY_MAX_CHARS`, 400 characters), so it was not classified and landed in `working`, which expires 72 hours after the write. |

A 1,850-character design note posted with no tier:

```json
{
  "id": "5d0c9a7e-3b41-4c2a-9f6e-1a8b2c3d4e5f",
  "namespace": "acme/phoenix",
  "tier": "working",
  "notices": [
    {
      "code": "unclassified_working",
      "message": "no tier was given and the content is 1850 characters, over the 400-character auto-classify limit: it was stored in the working tier, which expires 72h0m0s after the write. Pass tier to keep it longer, or split it into facts under the limit."
    }
  ]
}
```

(The rest of the memory's fields are omitted here.) The agent can act on it: pass a `tier`, or split the content into facts under the limit (and, for `embed_truncated`, into pieces under the embed cap). A write that was dropped by the value gate, and a write that named its tier, carry no `unclassified_working` notice; neither does a write that returned an existing memory instead of storing its own (an exact restatement or a dedup fold).

## After the row lands

Everything after the commit is asynchronous and best-effort — the write's latency never pays for it:

- **Auto-supersede.** If the dedup gate named a near-duplicate to replace, it is tombstoned now, safely after the replacement is durable.
- **Consolidation** (opt-in, LLM). A fresh durable write can be merged or contradiction-resolved against existing memories, either before the caller sees the result (sync) or in the background (async). Consolidation never rewrites a memory with text from a lower-ranked one: when the model asks to merge a less trusted write into a more trusted memory, the incoming write is stored as a new memory and linked to it instead. A decision that names a memory the model was not shown is refused, and the write stays as it was stored. With the store's job table (both SQLite and Postgres have one), async consolidation is a durable job committed in the same transaction as the row, so a restart loses nothing; see [durable background work](./lifecycle.md#durable-background-work).
- **Fact building.** Fresh short-term captures are distilled (LLM) or marker-extracted (heuristic) into durable facts at write time, so knowledge doesn't have to wait for the batch promoter. Set `MEMINI_DISTILL_ON_WRITE=false` to disable both paths and keep only the captures. Usage-driven promotion still runs independently.
- **Corroborate / contradict nearest.** A short-term write that restates an existing durable fact grows that fact's confidence; a durable write that _contradicts_ one (changed value, flipped polarity) invalidates the stale fact so the new one outranks it.

What happens to the memory from here — reinforcement, promotion, demotion, decay, and time-travel — is the subject of [lifecycle](./lifecycle.md). For a single fact traced through its whole life, see [the life story of a memory](../examples/memory-life-story.md).

## Source map

For contributors; the body above deliberately names no code.

| mechanism                                  | where                                                                                                                                                                                                                                                                                                   |
| ------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| pipeline orchestration                     | `internal/service/service.go` — `Remember`, `validateRememberInput`                                                                                                                                                                                                                                     |
| tier classification                        | `internal/extract/extract.go` — `ClassifyWith`, `markerSets`, `hedgePatterns`, `roleScaffold`                                                                                                                                                                                                           |
| classification stamp                       | `internal/service/service.go` — `stampClassifiedTier`                                                                                                                                                                                                                                                   |
| visibility routing + tier clamp            | `internal/service/visibility.go` — `resolveVisibility`                                                                                                                                                                                                                                                  |
| secret scrubbing / sanitization            | `internal/service/service.go` — `scrubInput`, `sanitizeContent`; `internal/redact`, `internal/sanitize`                                                                                                                                                                                                 |
| capture stripping + episodic gate          | `internal/service/capture_hygiene.go`, `internal/service/episodic_gate.go`                                                                                                                                                                                                                              |
| fingerprint dedup                          | `internal/service/service.go` — `fingerprintHit`; `internal/memory/types.go` — `Fingerprint`                                                                                                                                                                                                            |
| vector dedup                               | `internal/service/service.go` — `runSplitDedup`, `dedupCheck`                                                                                                                                                                                                                                           |
| degraded embed + repair                    | `internal/service/service.go` — `embedForRemember`; `internal/service/repair.go`                                                                                                                                                                                                                        |
| post-commit jobs                           | `internal/service/service.go` — `autoSupersede`, `buildFactsOnWrite`, `corroborateNearestAsync`, `contradictNearestAsync`                                                                                                                                                                               |
| effective-tier reporting on dropped writes | `internal/service/service.go` — `reportEffectiveTier`; `internal/api/mcp/mcp.go`, `internal/api/rest/rest.go`                                                                                                                                                                                           |
| authorship resolution                      | `internal/service/authorship.go` — `resolveAuthorship`, `leastTrustedOf`; `internal/memory/authorship_infer.go` — `InferAuthorship`; `internal/memory/provenance.go` — `LeastTrusted`, `EffectiveAuthorship`                                                                                            |
| automatic-write limits                     | `internal/service/authorship.go` — `isAutomatic`, `limitAutomatic`, `keepElevation`; `internal/maintenance/autowrite.go` — `LimitAutomaticWrite`, `KeepElevation`; `internal/importer/importer.go` — `toMemory`                                                                                         |
| author stamp                               | `internal/service/write.go` — `stampAuthor`, `mayChooseAuthor`; `internal/service/update.go` — `Update`                                                                                                                                                                                                 |
| citations                                  | `internal/memory/provenance.go` — `ValidateCitations`, `validateCitationPath`                                                                                                                                                                                                                           |
| notices                                    | `internal/service/notices.go` — `writeNotices`, `keepOwnNotices`; `internal/api/rest/rest.go` — `RememberMemory`                                                                                                                                                                                        |
| rank-aware dedup and consolidation         | `internal/service/authorship.go` — `dedupOutranked`, `ranksBelow`; `internal/service/write.go` — `dedupCheck`, `dedupLLMMerge`; `internal/service/consolidate.go` — `applyUpdate`, `asyncUpdate`; `internal/service/consolidate.go` — `vetDecision`; `internal/maintenance/dedup.go` — `dedupNamespace` |
| durable consolidation job                  | `internal/service/jobs.go` — `attachConsolidateJob`, `runConsolidateJob`                                                                                                                                                                                                                                |
