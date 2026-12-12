from http import HTTPStatus
from typing import Any
from urllib.parse import quote

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.get_memory_response_404 import GetMemoryResponse404
from ...models.get_memory_response_409 import GetMemoryResponse409
from ...models.memory import Memory
from ...types import UNSET, Response, Unset


def _get_kwargs(
    id: str,
    *,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "get",
        "url": "/v1/memories/{id}".format(
            id=quote(str(id), safe=""),
        ),
    }

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> GetMemoryResponse404 | GetMemoryResponse409 | Memory | None:
    if response.status_code == 200:
        response_200 = Memory.from_dict(response.json())

        return response_200

    if response.status_code == 404:
        response_404 = GetMemoryResponse404.from_dict(response.json())

        return response_404

    if response.status_code == 409:
        response_409 = GetMemoryResponse409.from_dict(response.json())

        return response_409

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[GetMemoryResponse404 | GetMemoryResponse409 | Memory]:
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
    x_memini_namespace: str | Unset = UNSET,
) -> Response[GetMemoryResponse404 | GetMemoryResponse409 | Memory]:
    """Fetch a memory by ID (or unique id prefix)

     The id may be a prefix of at least 8 hex chars instead of the full id: an exact match always wins;
    otherwise a prefix matching exactly one memory in the request namespace resolves to it, no match is
    a 404, and more than one match is a 409 whose error lists the colliding full ids (retry with a
    longer prefix). Prefixes shorter than 8 hex chars are never resolved (404, same as any unknown id).
    GET and POST .../validate only — other mutations (PATCH/DELETE/supersede) require the verbatim full
    id.

    Args:
        id (str):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[GetMemoryResponse404 | GetMemoryResponse409 | Memory]
    """

    kwargs = _get_kwargs(
        id=id,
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
    x_memini_namespace: str | Unset = UNSET,
) -> GetMemoryResponse404 | GetMemoryResponse409 | Memory | None:
    """Fetch a memory by ID (or unique id prefix)

     The id may be a prefix of at least 8 hex chars instead of the full id: an exact match always wins;
    otherwise a prefix matching exactly one memory in the request namespace resolves to it, no match is
    a 404, and more than one match is a 409 whose error lists the colliding full ids (retry with a
    longer prefix). Prefixes shorter than 8 hex chars are never resolved (404, same as any unknown id).
    GET and POST .../validate only — other mutations (PATCH/DELETE/supersede) require the verbatim full
    id.

    Args:
        id (str):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        GetMemoryResponse404 | GetMemoryResponse409 | Memory
    """

    return sync_detailed(
        id=id,
        client=client,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    id: str,
    *,
    client: AuthenticatedClient | Client,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[GetMemoryResponse404 | GetMemoryResponse409 | Memory]:
    """Fetch a memory by ID (or unique id prefix)

     The id may be a prefix of at least 8 hex chars instead of the full id: an exact match always wins;
    otherwise a prefix matching exactly one memory in the request namespace resolves to it, no match is
    a 404, and more than one match is a 409 whose error lists the colliding full ids (retry with a
    longer prefix). Prefixes shorter than 8 hex chars are never resolved (404, same as any unknown id).
    GET and POST .../validate only — other mutations (PATCH/DELETE/supersede) require the verbatim full
    id.

    Args:
        id (str):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[GetMemoryResponse404 | GetMemoryResponse409 | Memory]
    """

    kwargs = _get_kwargs(
        id=id,
        x_memini_namespace=x_memini_namespace,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    id: str,
    *,
    client: AuthenticatedClient | Client,
    x_memini_namespace: str | Unset = UNSET,
) -> GetMemoryResponse404 | GetMemoryResponse409 | Memory | None:
    """Fetch a memory by ID (or unique id prefix)

     The id may be a prefix of at least 8 hex chars instead of the full id: an exact match always wins;
    otherwise a prefix matching exactly one memory in the request namespace resolves to it, no match is
    a 404, and more than one match is a 409 whose error lists the colliding full ids (retry with a
    longer prefix). Prefixes shorter than 8 hex chars are never resolved (404, same as any unknown id).
    GET and POST .../validate only — other mutations (PATCH/DELETE/supersede) require the verbatim full
    id.

    Args:
        id (str):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        GetMemoryResponse404 | GetMemoryResponse409 | Memory
    """

    return (
        await asyncio_detailed(
            id=id,
            client=client,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
