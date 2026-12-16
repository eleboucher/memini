# Import, export, and store maintenance

Getting memories in, getting them out, and the handful of one-shot commands for
fixing a store afterwards.

All of these except `memini import --remote` open the configured store
**directly** (`MEMINI_SQLITE_PATH` or `MEMINI_POSTGRES_DSN`), not through a
running server. With the SQLite backend that means a single writer: stop the
server first, or accept that it will contend with you.

## `memini import`

Bulk-loads an export from another memory system, or memini's own, into the local
store or a remote server. Reads stdin when the path is `-` or omitted.

```sh
memini import --source agentmemory ./agentmemory-export.json
```

### Sources

| `--source`           | What it reads                                     |
| -------------------- | ------------------------------------------------- |
| `memini` (default)   | memini's own portable JSON, from `memini export`. |
| `agentmemory`        | `rohitg00/agentmemory` export bundle.             |
| `mem0`               | `mem0ai/mem0` `get_all` / export output.          |
| `mnemory`            | `cognisrun/mnemory` export output.                |
| `claude-code`        | Your Claude Code session transcripts.             |
| `claude-code-memory` | One Claude Code auto-memory directory.            |
| `chatgpt`            | `conversations.json` from a ChatGPT data export.  |
| `claude`             | `conversations.json` from a Claude data export.   |

Each source's fields map onto memini's tiers (agentmemory `workflow` becomes
procedural, mem0 facts become semantic, and so on) and onto a namespace
(`project` / `user_id`). Records whose source carries no recognized tier default
to **episodic**, with a 30-day TTL, so a bulk import of unknown quality ages out
unless recall reinforces it, rather than living forever as durable fact.

The `claude-code` source reconstructs verbatim user/assistant exchanges from
`~/.claude/projects/<project>/<session>.jsonl`, skipping tool-result noise,
sidechains, and slash-command wrappers. It takes a single transcript, a project
directory, or all projects. IDs are deterministic, so re-importing is idempotent.

```sh
memini import --source claude-code ~/.claude/projects
```

The `chatgpt` and `claude` sources read the `conversations.json` inside the
archive each product sends when you export your account data. Unzip the archive
and pass that one file. Each answered user/assistant exchange becomes one
episodic memory, as with `claude-code`; system messages, tool calls and their
output, reasoning, images and attachments are left out. A ChatGPT conversation
is stored as a tree (editing a prompt or regenerating a reply adds a branch):
only the branch you last saw is imported. IDs are built from the conversation id
and the exchange's position, so importing a newer export of the same account
adds only what is new. Neither vendor publishes a schema for these files; the
importer reads the fields the public open-source converters agree on and skips
what it does not recognise. The other files in the archives (projects, saved
memories, user details) are not read. A large ChatGPT export may split its
conversations over several numbered files; import each one in turn. If you
edit a prompt or regenerate a reply in a conversation that was already imported,
the changed exchange keeps its ID and is skipped as a duplicate.

```sh
memini import --source chatgpt --namespace personal ./conversations.json
memini import --source claude  --namespace personal --extract ./conversations.json
```

The `claude-code-memory` source reads the notes Claude Code keeps for one
project, by default in `~/.claude/projects/<project>/memory/`. Each topic file
becomes one durable (semantic) memory, stored as written; the `MEMORY.md` index
is skipped because it only points at the topic files. Importing again skips
unchanged files; an edited file imports as a new memory beside the old one.

```sh
memini import --source claude-code-memory --namespace my-project \
  ~/.claude/projects/<project>/memory
```

None of these three sources carries a namespace, so `--namespace` (or
`--merge-into`) is required. Preview with `--dry-run` first.

A local import embeds each record, so it needs `MEMINI_EMBED_BASE_URL`. To
import into a server running in keyword-only mode, send the records to it with
`--remote http://localhost:8080`; they get their vectors when an embeddings
endpoint is added.

#### Restore versus import

An import from another system (every source except `memini`) writes each record
with authorship `imported` and applies the automatic-write rules: a record
cannot keep a `pinned` or `handoff` tag, and an importance of 0.75 or more from
the source is capped below 0.75. Those rules keep a bulk import from taking over
every session briefing. See
[the write path](../how-it-works/write-path.md#what-the-automatic-write-rules-do-not-stop).

`memini import --source memini` is a **restore**. Into the local store it keeps
what the export recorded: authorship (including an empty one, for a row written
before authorship existed), confidence, citations, validation state and validity
window (`valid_from`, `valid_to`), and the record's tags and importance as they
were. An `invalid` record from an export that carried no `valid_to` is closed at
its `validated_at` (else its `updated_at`), so it stays out of recall. An
`authorship` or `validation` value this version does not know is restored
empty. It applies none of those rules.

### Quality gates

Bulk exports are mostly junk. Two flags drop weak records before they are
written.

| Flag               | Default   | Effect                                                                                |
| ------------------ | --------- | ------------------------------------------------------------------------------------- |
| `--min-length`     | `20`      | Skip records whose trimmed content is shorter than this many bytes. `0` turns it off. |
| `--min-importance` | `0` (off) | Skip records below this importance.                                                   |

`--min-length` is **on by default at 20 bytes**. It drops stubs like "ok" without
you asking.

`--min-importance` is a trap on most sources: a source that carries no importance
reports `0`, so any positive threshold drops every record from it. Use it only
when your export carries real importance scores.

```sh
memini import --source mem0 --min-length 40 --min-importance 0.3 ./export.json
```

### Targeting a running server

`--remote` posts over REST instead of touching the local store, which is how you
import into a server you cannot stop (or a Postgres deployment you would rather
not reach into).

```sh
memini import --source mem0 --remote https://memini.example.com \
  --token "$MEMINI_API_KEY" --namespace acme/phoenix ./mem0-export.json
```

`--token` defaults to `MEMINI_API_KEY`. Over `--remote` the server sets its own
timestamps, so the source's created-at is preserved in
`metadata.imported_created_at` instead.

#### What a remote import costs in LLM calls

A local import writes straight to the store and makes no LLM call. A remote
import goes through `POST /v1/memories`, so the server treats every record as a
fresh write. If the server has an LLM configured and
`MEMINI_DISTILL_ON_WRITE` is on (the default), that means distillation. These
counts are read off the code, not measured.

For an import of N records, of which S are short-term (`working` or `episodic`,
for example every exchange of a `claude-code` import) and the rest durable:

| LLM calls                            | Default                                                                                                                                                                                                                                                                  | With `--no-distill` |
| ------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------- |
| Distillation of short-term records   | One per record without `metadata.session_id`: up to S. Records that carry one (`claude-code` does) are batched per namespace and session, about one call per `MEMINI_DISTILL_BATCH_TOKENS` of text (1024 tokens, roughly 4 KB) and at least one per session.             | 0                   |
| Consolidation of the distilled facts | Up to one per fact the distiller returns. Each fact is a new durable write, and at the default `MEMINI_CONSOLIDATE_MIN_SCORE` every such write with a neighbour asks the LLM. How many facts a capture yields is the model's choice.                                     | 0                   |
| The imported records themselves      | 0. They are written by id, and writes by id skip consolidation.                                                                                                                                                                                                          | 0                   |
| Importance assessment, later         | 0 at the default `--importance 0.25`. With `--importance 0`, durable records whose source carried no importance get the tier default and are rated by the hourly sweep, `MEMINI_ASSESS_BATCH` (20) per call and at most `MEMINI_ASSESS_MAX_PER_RUN` (200) rows per pass. | Same                |

So the default costs between S/batch and S distillation calls plus one
consolidation call per resulting fact, and `--no-distill` costs none. Either
way the server embeds each record once, and nothing is distilled twice: a
re-import finds the records by their ids and updates them.

`--no-distill` sends `skip_distill: true` with each record, which also skips
the marker extractor on a server without an LLM. The records are still
promoted later if they are recalled often (`MEMINI_PROMOTE_MIN_ACCESS`), and
that does use the LLM. To get durable facts out of imported conversations
without any LLM, combine it with `--extract`, which runs the marker extractor
on your machine. A server from before this flag rejects the request with
`400 invalid JSON body: json: unknown field "skip_distill"`; nothing is
imported in that case.

> [!NOTE]
> A remote restore (`--source memini --remote`) sends each record's recorded
> authorship and confidence through `POST /v1/memories`, and nothing else from
> the new fields: that route takes no validation state and no citations. The
> server applies its automatic-write rules to a row whose authorship is
> `captured` or `imported`, so such a row loses a `pinned` or `handoff` tag and
> an importance of 0.75 or more. When anything was lost, the import ends with a
> line such as:
>
> ```
> warning: this remote restore could not carry 1 pin(s) or high-importance value(s) and 1 validation or citation record(s). The server applies its automatic-write rules to captured and imported rows. Restore into the local store to keep them.
> ```
>
> The import itself still succeeds. For a full backup, restore into the local
> store (stop the server, or point `MEMINI_SQLITE_PATH` or `MEMINI_POSTGRES_DSN`
> at the target) rather than over `--remote`.

### The rest of the flags

| Flag                 | Default           | Effect                                                                                                                                                                   |
| -------------------- | ----------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `--dry-run`          | off               | Parse and report where records would land. Writes nothing. Use it first.                                                                                                 |
| `--namespace`        | resolved default  | Namespace for records whose source carried none. A fallback, not an override.                                                                                            |
| `--merge-into`       | (none)            | Force _every_ record into one namespace, discarding source namespaces. The original is kept in metadata so `memini namespace split` can undo it. Prompts unless `--yes`. |
| `--importance`       | `0.25`            | Importance for records whose source carried none, so bulk imports rank below curated memories.                                                                           |
| `--confidence`       | (low import seed) | Seed confidence for durable imported facts. Below the default they must earn trust on recall.                                                                            |
| `--no-dedup`         | off               | Skip both the write-time exact-content skip and the post-import vector-cluster pass.                                                                                     |
| `--dedup-similarity` | `0.85`            | Threshold for the post-import dedup pass.                                                                                                                                |
| `--batch`            | backend default   | Records per batch.                                                                                                                                                       |
| `--extract`          | off               | Also distil decisions, preferences, and problems out of conversations into durable semantic memories. No LLM required.                                                   |
| `--no-distill`       | off               | With `--remote`: the server stores the records without building facts from them at write time. See the cost table above. No effect on a local import.                    |

Empty records are skipped, and a per-record failure does not abort the run.

Every import stamps its records with a tag: `import:<source>:<date>`. That is
your undo handle, see [`memini forget`](#memini-forget).

## `memini export`

Writes memini's portable JSON. It round-trips: `memini export` then
`memini import` into a fresh store is the supported backup and migration path
(and one way to move a store to a different embedding width — the in-place
dimensionality migration is documented below).

```sh
memini export --all-namespaces -o backup.json
memini export --namespace acme/phoenix --tier semantic --tier procedural --pretty
```

| Flag                   | Effect                                                      |
| ---------------------- | ----------------------------------------------------------- |
| `--namespace`          | Export one namespace. Defaults to the resolved default.     |
| `--all-namespaces`     | Export every namespace. Each record keeps its own.          |
| `--tier`               | Restrict to these tiers. Repeatable.                        |
| `--tag`                | Only memories carrying _every_ listed tag. Repeatable, AND. |
| `--meta`               | Restrict by metadata. Repeatable.                           |
| `--include-expired`    | Include memories past their TTL.                            |
| `--include-superseded` | Include contradiction-tombstoned memories.                  |
| `-o`, `--output`       | Write to a file instead of stdout.                          |
| `--pretty`             | Indent the JSON.                                            |

By default expired and superseded memories are left out, which is what you want
for a migration and not what you want for a forensic dump. For a true full copy,
pass `--all-namespaces --include-expired --include-superseded`.

### What a record holds

Each entry in the document's `memories` array has these fields (empty ones are
left out, except `importance`, which is always present). The last eight are new in this version.

| Field            | Holds                                                                                                                                                                     |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `id`             | The memory's id.                                                                                                                                                          |
| `namespace`      | Its namespace.                                                                                                                                                            |
| `tier`           | `working`, `episodic`, `semantic` or `procedural`.                                                                                                                        |
| `content`        | The text.                                                                                                                                                                 |
| `summary`        | The summary, when one was set.                                                                                                                                            |
| `tags`           | Tags, including `pinned` and `handoff`.                                                                                                                                   |
| `metadata`       | Free-form metadata, including `author`.                                                                                                                                   |
| `importance`     | 0 to 1.                                                                                                                                                                   |
| `created_at`     | Creation time.                                                                                                                                                            |
| `updated_at`     | Last update time.                                                                                                                                                         |
| `expires_at`     | Expiry, for a memory with a TTL.                                                                                                                                          |
| `valid_from`     | **New.** When the fact became true, when one was recorded.                                                                                                                |
| `valid_to`       | **New.** When the fact stopped being true: set on a superseded, contradicted or invalidated memory, which recall leaves out.                                              |
| `authorship`     | **New.** The stored authorship (`agent`, `imported` or `captured`). Empty for a row written before this version, which is read by rule instead.                           |
| `confidence`     | **New.** The stored confidence.                                                                                                                                           |
| `citations`      | **New.** The file paths (and optional line ranges) the memory cites.                                                                                                      |
| `validation`     | **New.** The last verdict: `confirmed` or `invalid`.                                                                                                                      |
| `validated_at`   | **New.** When that verdict was given.                                                                                                                                     |
| `validated_hash` | **New.** A hash of the normalized text the verdict was given on, so an edit that changes the wording hides a confirmation (a change of only case or whitespace keeps it). |

The document also has a top-level `links` array for namespace links. An export
file from an older version has none of the new fields and still imports; with
`--source memini` its rows keep their tags and importance.

## `memini reembed`

### Why the server refuses to start

Vectors from different embedding models are not comparable. A same-dimension
model swap would not error anywhere: it would just quietly return worse results
forever.

So memini records which model produced a store's vectors, and **refuses to boot**
when `MEMINI_EMBED_MODEL` later disagrees:

```
store was created with embedding model "bge-small-en-v1.5" but is configured for
"text-embedding-3-small"; vectors from different models are not comparable, so
recall would silently degrade.
```

You have three ways out, and the error names all three:

1. Put `MEMINI_EMBED_MODEL` back to what the data was built with.
2. Run `memini reembed` to rewrite every vector under the new model.
3. Set `MEMINI_REEMBED_ON_MODEL_CHANGE=true` to have the server do that
   automatically at startup.

Option 3 is off by default for a reason: it hits the embeddings endpoint once per
memory and blocks startup while it does. On a large store that is a long outage,
in a Kubernetes deployment it is a failing readiness probe. Prefer option 2.

### Migrating a model

```sh
# dry-run: how many memories would be re-embedded
MEMINI_EMBED_MODEL=new-model memini reembed

# apply
MEMINI_EMBED_MODEL=new-model memini reembed --yes
```

Dry-run is the default; `--yes` applies. `--namespace` limits the run to one
namespace, `--batch` sets memories per request.

`reembed` deliberately bypasses the boot guard (it is the command that exists to
resolve it). The store's recorded model is updated **only after every vector has
been rewritten**, so an interrupted run leaves the guard pointing at the old
model and you can simply re-run.

### Keeping the old vectors to switch back

With [`MEMINI_EMBED_KEEP_RETIRED=true`](../reference/configuration.md#memini_embed_keep_retired),
a change of model or of `MEMINI_EMBED_DIMS` keeps the outgoing vectors instead
of overwriting them. Switching back to a kept model and width then restores its
vectors for every memory whose content has not changed since, and embeds only
the memories written or edited in between. Use it to roll back a model change
that recalls worse, or to compare two models on the same store.

The switch runs with `memini reembed --yes`, or at startup when
`MEMINI_REEMBED_ON_MODEL_CHANGE` is also set. Without either, the server refuses
to start, as it does for a plain model change. The dry run says which sets it
would keep and switch to. `--namespace` is refused, because a switch covers
every namespace.

```sh
memini vectors ls                       # the live set and the kept ones
memini vectors drop --model old --dims 768
```

What to know before turning it on:

- **Disk.** Each kept set takes about as much room as the live vectors. Drop
  the ones you no longer need.
- **Deleted memories.** A kept set still holds the vectors of memories forgotten
  after it was kept, until the set is dropped. They are never restored, because
  their memory is gone, but drop the set if those vectors must not stay on disk.
- **Chunk vectors** of long memories are not kept. The chunk backfill rebuilds
  them under the new model.
- **Stop every other server first.** Several replicas on one Postgres database,
  or a Kubernetes rolling update, leave old servers running while a new one
  switches. After a width change their writes fail; after a model change they
  write vectors of the old model into the new set. Scale to one replica or use
  the `Recreate` update strategy for the deploy that changes the model or width,
  then scale back. Two new replicas starting together are safe: one switches,
  the other waits for it.
- **An interrupted switch** (the embedder fails, the pod is killed) leaves the
  store marked as switching, and the server refuses to start without
  `MEMINI_REEMBED_ON_MODEL_CHANGE` or `memini reembed --yes`. Run either again
  with the new model to finish, or with the old one to go back. The old vectors
  were kept before anything was changed.
- **The previous release** reads a store with kept sets as usual. It must not
  be started mid-switch or after a width change it was not configured for.
- **Postgres with VectorChord `lists` set:** the vector indexes are rebuilt
  empty when the width changes. Rebuild them once the switch is done (see
  [VectorChord `lists` and `probes`](upgrading.md#vectorchord-lists-and-probes-for-large-postgres-stores)).
- **`MEMINI_REEMBED_ON_DIMS_CHANGE` and `--dims-changed` are not needed** with
  this setting: the switch above changes the width itself, and the migration
  below, which drops the old vectors, does not run while it is set.

### Dimensionality changes are a migration

`reembed` keeps the store's width unless you tell it the width changed. Changing
dimensions (say 1536 to 1024) is a migration, not a rename: pass
`--dims-changed` (or set `MEMINI_REEMBED_ON_DIMS_CHANGE=true`) and the command
rebuilds the vector index at the new width — dropping every stored vector,
which are not comparable across widths — then re-embeds every memory:

```sh
MEMINI_EMBED_DIMS=1024 memini reembed --dims-changed        # dry-run report
MEMINI_EMBED_DIMS=1024 memini reembed --dims-changed --yes  # apply
```

The migration is resumable: the schema rebuild records an in-progress marker,
so an interrupted run is finished by the next `--yes` run (or by a server start
with `MEMINI_REEMBED_ON_DIMS_CHANGE=true`) instead of leaving the store
half-migrated. A migration covers every namespace — `--namespace` cannot limit
it, because the vector index is store-wide.

After the migration, recall over document vectors works immediately; chunk
vectors for long memories (`MEMINI_CHUNK_EMBED`) are rebuilt by the server's
chunk-backfill worker on `MEMINI_BACKFILL_INTERVAL` rather than during the
migration.

Re-embedding on SQLite needs a temporary directory. The SQLite driver puts
temporary files in this directory. If you do not set `TMPDIR`, the program
uses `/tmp`. If you set `TMPDIR`, the program uses that directory.

If the program cannot write to this directory, the re-embedding fails.
sqlite-vec shows this failure only as `SQLITE_ERROR`. This error does not
name the cause.

memini checks the directory before it runs a transaction. This check runs on
both re-embedding paths: the `memini reembed` command and the startup
migration. If the check fails, memini prints an error message and exits with
code 1. The message names the directory. The store does not change.

To fix this, set `TMPDIR` to a directory that the program can write to. Or,
give the program write permission to the directory. Then run the command
again.

The export/import path remains for moving a store between machines or
backends:

```sh
memini export --all-namespaces -o all.json
# create a new store with the new MEMINI_EMBED_DIMS, then:
memini import all.json
```

## `memini backfill`

Recovery for stores that predate the confidence field (pre-0.0.11). It walks
every namespace and seeds a confidence on durable (semantic and procedural)
memories that have none, so they enter the decay and demotion lifecycle instead
of sitting outside it forever.

```sh
memini backfill        # preview
memini backfill --yes  # apply
```

Dry-run by default. Idempotent: memories that already have a confidence are
skipped, and it reports how many of each.

You need this only if the store is old. On a store created after 0.0.11 it
reports zero seeded.

The command is deprecated: it is not listed in `memini --help`, prints a
notice when it runs, and will be removed in a later major release. It still
works. `memini doctor --fix --yes` runs the same seeding, but as one step of a
wider remediation that also splits catch-all pools, purges expired memories,
scrubs junk, demotes stale durable memories and deduplicates.

## `memini forget`

Bulk-deletes every memory in a namespace carrying an exact tag. Its reason to
exist is undoing a bad import, which is why `memini import` tags everything it
writes.

```sh
memini forget --tag import:mem0:2026-06-12
memini forget --tag import:mem0:2026-06-12 --namespace acme/phoenix
```

`--tag` is required. `--namespace` defaults to the resolved default namespace.

There is no dry-run and no confirmation prompt: it deletes. Check what you are
about to remove first:

```sh
memini export --tag import:mem0:2026-06-12 --pretty
```
