from http import HTTPStatus
from typing import Any
from urllib.parse import quote

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.memory import Memory
from ...models.update_memory_request import UpdateMemoryRequest
from ...models.update_memory_response_400 import UpdateMemoryResponse400
from ...models.update_memory_response_404 import UpdateMemoryResponse404
from ...models.update_memory_response_500 import UpdateMemoryResponse500
from ...types import UNSET, Response, Unset


def _get_kwargs(
    id: str,
    *,
    body: UpdateMemoryRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "patch",
        "url": "/v1/memories/{id}".format(
            id=quote(str(id), safe=""),
        ),
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Memory | UpdateMemoryResponse400 | UpdateMemoryResponse404 | UpdateMemoryResponse500 | None:
    if response.status_code == 200:
        response_200 = Memory.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = UpdateMemoryResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 404:
        response_404 = UpdateMemoryResponse404.from_dict(response.json())

        return response_404

    if response.status_code == 500:
        response_500 = UpdateMemoryResponse500.from_dict(response.json())

        return response_500

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[Memory | UpdateMemoryResponse400 | UpdateMemoryResponse404 | UpdateMemoryResponse500]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    id: str,
    *,
    client: AuthenticatedClient | Client,
    body: UpdateMemoryRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Memory | UpdateMemoryResponse400 | UpdateMemoryResponse404 | UpdateMemoryResponse500]:
    """Update a memory in place

     Changes only the fields present in the body; anything omitted carries over from the stored record.
    metadata merges into the existing metadata key-by-key and an explicit null deletes that key — POST
    /v1/memories with an id replaces metadata wholesale instead.

    The write-time lifecycle still runs (validation, secret redaction, content sanitization), so this is
    not a bare field write. Content is re-embedded only when it actually changes, so a tags- or
    metadata-only update costs no embedder call.

    The previous text is kept as a revision (GET /v1/memories/{id}/history), so an update does not
    remove a secret: removing a secret means forgetting the memory, not editing it (DELETE
    /v1/memories/{id}).

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (UpdateMemoryRequest): A partial edit: every property is optional and anything
            omitted keeps its stored value. Sending an explicit value writes it, so summary: "" clears
            the summary rather than being ignored.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Memory | UpdateMemoryResponse400 | UpdateMemoryResponse404 | UpdateMemoryResponse500]
    """

    kwargs = _get_kwargs(
        id=id,
        body=body,
        x_memini_namespace=x_memini_namespace,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    id: str,
    *,
    client: AuthenticatedClient | Client,
    body: UpdateMemoryRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Memory | UpdateMemoryResponse400 | UpdateMemoryResponse404 | UpdateMemoryResponse500 | None:
    """Update a memory in place

     Changes only the fields present in the body; anything omitted carries over from the stored record.
    metadata merges into the existing metadata key-by-key and an explicit null deletes that key — POST
    /v1/memories with an id replaces metadata wholesale instead.

    The write-time lifecycle still runs (validation, secret redaction, content sanitization), so this is
    not a bare field write. Content is re-embedded only when it actually changes, so a tags- or
    metadata-only update costs no embedder call.

    The previous text is kept as a revision (GET /v1/memories/{id}/history), so an update does not
    remove a secret: removing a secret means forgetting the memory, not editing it (DELETE
    /v1/memories/{id}).

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (UpdateMemoryRequest): A partial edit: every property is optional and anything
            omitted keeps its stored value. Sending an explicit value writes it, so summary: "" clears
            the summary rather than being ignored.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Memory | UpdateMemoryResponse400 | UpdateMemoryResponse404 | UpdateMemoryResponse500
    """

    return sync_detailed(
        id=id,
        client=client,
        body=body,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    id: str,
    *,
    client: AuthenticatedClient | Client,
    body: UpdateMemoryRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Memory | UpdateMemoryResponse400 | UpdateMemoryResponse404 | UpdateMemoryResponse500]:
    """Update a memory in place

     Changes only the fields present in the body; anything omitted carries over from the stored record.
    metadata merges into the existing metadata key-by-key and an explicit null deletes that key — POST
    /v1/memories with an id replaces metadata wholesale instead.

    The write-time lifecycle still runs (validation, secret redaction, content sanitization), so this is
    not a bare field write. Content is re-embedded only when it actually changes, so a tags- or
    metadata-only update costs no embedder call.

    The previous text is kept as a revision (GET /v1/memories/{id}/history), so an update does not
    remove a secret: removing a secret means forgetting the memory, not editing it (DELETE
    /v1/memories/{id}).

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (UpdateMemoryRequest): A partial edit: every property is optional and anything
            omitted keeps its stored value. Sending an explicit value writes it, so summary: "" clears
            the summary rather than being ignored.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Memory | UpdateMemoryResponse400 | UpdateMemoryResponse404 | UpdateMemoryResponse500]
    """

    kwargs = _get_kwargs(
        id=id,
        body=body,
        x_memini_namespace=x_memini_namespace,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    id: str,
    *,
    client: AuthenticatedClient | Client,
    body: UpdateMemoryRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Memory | UpdateMemoryResponse400 | UpdateMemoryResponse404 | UpdateMemoryResponse500 | None:
    """Update a memory in place

     Changes only the fields present in the body; anything omitted carries over from the stored record.
    metadata merges into the existing metadata key-by-key and an explicit null deletes that key — POST
    /v1/memories with an id replaces metadata wholesale instead.

    The write-time lifecycle still runs (validation, secret redaction, content sanitization), so this is
    not a bare field write. Content is re-embedded only when it actually changes, so a tags- or
    metadata-only update costs no embedder call.

    The previous text is kept as a revision (GET /v1/memories/{id}/history), so an update does not
    remove a secret: removing a secret means forgetting the memory, not editing it (DELETE
    /v1/memories/{id}).

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (UpdateMemoryRequest): A partial edit: every property is optional and anything
            omitted keeps its stored value. Sending an explicit value writes it, so summary: "" clears
            the summary rather than being ignored.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Memory | UpdateMemoryResponse400 | UpdateMemoryResponse404 | UpdateMemoryResponse500
    """

    return (
        await asyncio_detailed(
            id=id,
            client=client,
            body=body,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
