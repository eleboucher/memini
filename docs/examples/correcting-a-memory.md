# Correcting a memory

One fact about a queue backend in the `acme/phoenix` namespace, taken through the tools for fixing what memory says: it is saved with a citation to the code that backs it, edited, reverted, marked invalid, confirmed again, edited once more and reverted to the confirmed text. No LLM is needed for anything on this page; every step is a plain REST call. Each request carries `X-Memini-Namespace: acme/phoenix` (and `Authorization: Bearer $MEMINI_API_KEY` if auth is on). Responses are trimmed to the fields the pinning test asserts; ids and timestamps are illustrative. The MCP tools `memory_update`, `memory_history`, `memory_revert` and `memory_validate` do the same things.

## 1. Save a fact with a citation

```sh
curl -s localhost:8080/v1/memories \
  -H 'X-Memini-Namespace: acme/phoenix' \
  -H 'Content-Type: application/json' \
  -d '{
    "content": "The queue backend is Postgres with SKIP LOCKED, not Redis.",
    "tier": "semantic",
    "citations": [{
      "path": "internal/queue/queue.go",
      "line_start": 41, "line_end": 58,
      "symbol": "Claim",
      "quote": "FOR UPDATE SKIP LOCKED"
    }]
  }'
```

```json
201 Created
{
  "id": "3f9c2a71",                    // illustrative
  "content": "The queue backend is Postgres with SKIP LOCKED, not Redis.",
  "authorship": "agent",
  "citations": [
    {
      "path": "internal/queue/queue.go",
      "line_start": 41,
      "line_end": 58,
      "symbol": "Claim",
      "quote": "FOR UPDATE SKIP LOCKED"
    }
  ]
}
```

A direct save is `agent` authorship: someone chose to write it. The citation records where the fact can be checked. Its path is repository-relative, so a path that climbs out of the repository, such as `../etc/passwd`, is refused with a 400. There is no `validation` or `validated_at` key yet: nobody has judged this fact.

## 2. Edit it, and see the revision

```sh
curl -s -X PATCH localhost:8080/v1/memories/3f9c2a71 \
  -H 'X-Memini-Namespace: acme/phoenix' \
  -H 'Content-Type: application/json' \
  -d '{ "content": "The queue backend is Postgres with SKIP LOCKED, not Redis. Decided 2026-03." }'

curl -s localhost:8080/v1/memories/3f9c2a71/history \
  -H 'X-Memini-Namespace: acme/phoenix'
```

```json
{
  "revisions": [
    {
      "seq": 1,
      "content": "The queue backend is Postgres with SKIP LOCKED, not Redis.",
      "cause": "update"
    }
  ]
}
```

The edit returns 200 with the new text. The old text was not thrown away: it is revision 1, with the cause of the change. `revisions` is newest first.

## 3. Revert the edit

```sh
curl -s localhost:8080/v1/memories/3f9c2a71/revert \
  -H 'X-Memini-Namespace: acme/phoenix' \
  -H 'Content-Type: application/json' \
  -d '{ "revision": 1 }'
```

```json
200 OK
{
  "id": "3f9c2a71",
  "content": "The queue backend is Postgres with SKIP LOCKED, not Redis."
}
```

`GET /v1/memories/3f9c2a71` now returns the original text, and the history has grown rather than shrunk:

```json
{
  "revisions": [
    {
      "seq": 2,
      "content": "The queue backend is Postgres with SKIP LOCKED, not Redis. Decided 2026-03.",
      "cause": "revert"
    },
    {
      "seq": 1,
      "content": "The queue backend is Postgres with SKIP LOCKED, not Redis.",
      "cause": "update"
    }
  ]
}
```

The text the revert replaced is revision 2, so the revert can itself be reverted. An unknown revision number, or an unknown id, is a 404.

## 4. Mark it invalid

Say the team later moves the queue elsewhere. The fact is no longer true, but what was believed, and when, is still worth keeping:

```sh
curl -s localhost:8080/v1/memories/3f9c2a71/validate \
  -H 'X-Memini-Namespace: acme/phoenix' \
  -H 'Content-Type: application/json' \
  -d '{ "verdict": "invalid", "reason": "outdated" }'
```

```json
200 OK
{
  "id": "3f9c2a71",
  "validation": "invalid",
  "valid_to": "2026-04-02T09:15:00Z"   // illustrative
}
```

An `invalid` verdict needs a reason, and only two are accepted: `refuted` (it was never true) or `outdated` (it was true and stopped being). A missing reason, any other reason (`"because"`), or a reason on a `confirmed` verdict is a 400, and the stored verdict is left as it was.

The memory's validity window is closed (`valid_to`), and a search for `queue backend Postgres` no longer returns it. It is not deleted: `GET /v1/memories/3f9c2a71` still returns it, with `validation: "invalid"`. See [verdicts](../how-it-works/recall.md#verdicts-confirmed-and-invalid).

## 5. Confirm it again

The move is called off, so the fact holds after all:

```sh
curl -s localhost:8080/v1/memories/3f9c2a71/validate \
  -H 'X-Memini-Namespace: acme/phoenix' \
  -H 'Content-Type: application/json' \
  -d '{ "verdict": "confirmed" }'
```

```json
200 OK
{
  "id": "3f9c2a71",
  "validation": "confirmed",
  "validated_at": "2026-04-09T14:02:00Z" // illustrative
}
```

A confirmation reopens the memory: `valid_to` is gone, `validated_at` records when it was confirmed, and the search for `queue backend Postgres` returns it again.

## 6. Edit again: the confirmation no longer shows

```sh
curl -s -X PATCH localhost:8080/v1/memories/3f9c2a71 \
  -H 'X-Memini-Namespace: acme/phoenix' \
  -H 'Content-Type: application/json' \
  -d '{ "content": "The queue backend is Postgres with SKIP LOCKED. Redis was dropped in 2026-03." }'
```

`GET /v1/memories/3f9c2a71`:

```json
{
  "id": "3f9c2a71",
  "content": "The queue backend is Postgres with SKIP LOCKED. Redis was dropped in 2026-03.",
  "validation": "confirmed"
}
```

The verdict is still `confirmed`, but `validated_at` is absent: what was confirmed was the earlier text, not this one. The history now has three revisions, the newest holding the text that was confirmed:

```json
{
  "revisions": [
    {
      "seq": 3,
      "content": "The queue backend is Postgres with SKIP LOCKED, not Redis.",
      "cause": "update"
    }
    // seq 2 and seq 1 as before
  ]
}
```

## 7. Revert to the confirmed text: the confirmation shows again

```sh
curl -s localhost:8080/v1/memories/3f9c2a71/revert \
  -H 'X-Memini-Namespace: acme/phoenix' \
  -H 'Content-Type: application/json' \
  -d '{ "revision": 3 }'
```

```json
200 OK
{
  "id": "3f9c2a71",
  "content": "The queue backend is Postgres with SKIP LOCKED, not Redis.",
  "validation": "confirmed",
  "validated_at": "2026-04-09T14:02:00Z" // the same time as in stage 5
}
```

A revert neither restores nor clears the stored verdict. The confirmation date shows exactly when the stored confirmation matches the current text, so it was hidden after the revert in stage 3 (no one had confirmed anything yet) and shows again here, unchanged, because this is the text that was confirmed. See [revisions](../how-it-works/lifecycle.md#revisions-what-a-memory-used-to-say).

## What to take from this

- An invalid memory is kept, not deleted. It drops out of recall and its validity window closes, but it can still be read, and a confirmation brings it back.
- A revert is itself a revision. Nothing is lost by reverting, and a revert can be undone the same way.
- A confirmation belongs to the text that was confirmed. It disappears when the text changes and comes back if that text does.
- An edit does not erase the old text. Retention drops only older revisions; the most recent replaced text stays in the revisions until the memory is forgotten, so removing a secret means forgetting the memory, not editing it.

## Validated by

- `TestExampleCorrectingAMemory` in `internal/api/rest/example_correcting_memory_test.go`: every stage above, plus a revert of the first revert and the refusals for a citation path containing `..`, a missing or unknown reason, a reason on a confirmation, an unknown id and an unknown revision.
