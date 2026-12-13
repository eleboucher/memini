# Generated REST clients

Two clients are generated from `api/openapi.yaml`. Neither is published to a package registry; use them from a checkout.

| Language   | Where                                                                                    | Generator                                                                   | Regenerate               | Drift check                    |
| ---------- | ---------------------------------------------------------------------------------------- | --------------------------------------------------------------------------- | ------------------------ | ------------------------------ |
| TypeScript | `packages/memini-client/src/api.gen.ts`, exported as `paths`, `components`, `operations` | `openapi-typescript`, the version pinned in `ui/pnpm-lock.yaml`             | `mise run gen-api`       | `mise run gen-api-check`       |
| Python     | `clients/python` (package `memini_client`)                                               | `openapi-python-client` 0.30.0, formatted by ruff 0.17.7, both run by `uvx` | `mise run gen-py-client` | `mise run gen-py-client-check` |

Both describe the server built from the same commit. A field added to the spec appears in both after regeneration; the pre-commit hook runs both drift checks when `api/openapi.yaml` changes.

## TypeScript

The TypeScript output is types only: no runtime code, so the bundled plugin client (`plugin/scripts/_client.gen.mjs`) is unchanged by it. Import them from `@memini/client`:

```ts
import type { components } from "@memini/client";

type Memory = components["schemas"]["Memory"];
```

`HandshakeResult` in the same package stays hand-written. The spec describes the current server, where for example `identity.read_only` is required; the client must also accept an older server that omits it, so the hand-written type keeps such fields optional. A test in `packages/memini-client/test/handshake.test.ts` fails to compile if the spec's `HandshakeResponse` ever stops fitting `HandshakeResult`.

## Python

The generated package needs Python 3.11 or later and depends on `httpx2` and `attrs`. Install it from a checkout:

```sh
pip install ./clients/python
```

Every endpoint is a module under `memini_client.api` with `sync`, `sync_detailed`, `asyncio` and `asyncio_detailed` functions; the `X-Memini-Namespace` header is the keyword argument `x_memini_namespace`. The generated `clients/python/README.md` covers the rest of the client's options.

### A worked adapter

This is the recall and capture path of the Open WebUI filter (`integrations/openwebui/filter/memini_memory.py`) written against the generated client: `recall` is the filter's `POST /v1/search` on inlet, `capture` its `POST /v1/memories` on outlet, with the same header and the same fields set; the generated model also sends its defaulted fields (see below).

```python
from memini_client import AuthenticatedClient, Client
from memini_client.api.memory import remember_memory, search_memories
from memini_client.models import (
    RememberRequest,
    RememberRequestMetadata,
    ScoredMemory,
    SearchRequest,
    SearchRequestExcludeMetadata,
    SearchResponse,
)


def make_client(base_url: str, api_key: str, timeout_s: float) -> Client | AuthenticatedClient:
    if api_key:
        return AuthenticatedClient(base_url=base_url, token=api_key, timeout=timeout_s)
    return Client(base_url=base_url, timeout=timeout_s)


async def recall(
    client: Client | AuthenticatedClient, namespace: str, query: str, limit: int, chat_id: str = ""
) -> list[ScoredMemory]:
    """POST /v1/search, skipping memories captured from this chat."""
    body = SearchRequest(query=query, limit=limit)
    if chat_id:
        body.exclude_metadata = SearchRequestExcludeMetadata.from_dict({"chat_id": chat_id})
    res = await search_memories.asyncio(client=client, body=body, x_memini_namespace=namespace)
    return res.results if isinstance(res, SearchResponse) else []


async def capture(
    client: Client | AuthenticatedClient, namespace: str, user_text: str, assistant_text: str, chat_id: str
) -> bool:
    """POST /v1/memories with one finished turn."""
    body = RememberRequest(
        content=f"{user_text}\n\n{assistant_text}",
        tags=["openwebui"],
        metadata=RememberRequestMetadata.from_dict({"source": "openwebui", "chat_id": chat_id, "format": "turn"}),
    )
    res = await remember_memory.asyncio_detailed(client=client, body=body, x_memini_namespace=namespace)
    return res.status_code < 400
```

Run against a server built from this commit, `capture` stored the turn and `recall` returned a stored memory. As with the filter, a captured turn is left out of recall unless the request sets `include_fresh_turns`.

### Why the shipped Python integrations do not use it

The Hermes provider and the Open WebUI filter and tools keep their hand-written HTTP calls:

- **Packaging.** The Hermes plugin uses only the standard library (`urllib`), and the release mirrors only its plugin directory to a standalone repository that Hermes installs as is. The Open WebUI filter and tools are single files pasted into Open WebUI. Neither has a place for the generated package or its `httpx2` and `attrs` dependencies, so the port would add an install step rather than remove code.
- **Older servers.** A generated model sends every field that has a default. `SearchRequest(query=..., limit=...)` puts nine more fields on the wire (`reinforce`, `include_handoffs`, `include_fresh_turns`, `query_rewrite`, `include_expired`, `include_superseded`, `scope`, `response_format`, `max_tokens`), where the filter sends only `query`, `limit` and its exclusions. The server rejects a body field it does not know with 400, so a client generated from a newer spec fails against a server that predates any of those fields. The integrations must keep working with the previous server release, and they already carry their own fallbacks for older servers (the filter retries a search without `exclude_ids`, for example).

The adapter above is therefore for new code that targets a server at least as new as the spec it was generated from.
