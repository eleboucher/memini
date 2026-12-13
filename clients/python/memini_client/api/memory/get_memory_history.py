from http import HTTPStatus
from typing import Any
from urllib.parse import quote

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.get_memory_history_response_404 import GetMemoryHistoryResponse404
from ...models.list_response import ListResponse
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
        "url": "/v1/memories/{id}/history".format(
            id=quote(str(id), safe=""),
        ),
    }

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> GetMemoryHistoryResponse404 | ListResponse | None:
    if response.status_code == 200:
        response_200 = ListResponse.from_dict(response.json())

        return response_200

    if response.status_code == 404:
        response_404 = GetMemoryHistoryResponse404.from_dict(response.json())

        return response_404

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[GetMemoryHistoryResponse404 | ListResponse]:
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
) -> Response[GetMemoryHistoryResponse404 | ListResponse]:
    """The full version chain (supersession lineage) of a memory

     Returns every version linked to this memory by supersession, oldest first: the memories it
    superseded and the ones that superseded it, including tombstoned rows. Useful for auditing how a
    fact evolved.

    Args:
        id (str):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[GetMemoryHistoryResponse404 | ListResponse]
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
) -> GetMemoryHistoryResponse404 | ListResponse | None:
    """The full version chain (supersession lineage) of a memory

     Returns every version linked to this memory by supersession, oldest first: the memories it
    superseded and the ones that superseded it, including tombstoned rows. Useful for auditing how a
    fact evolved.

    Args:
        id (str):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        GetMemoryHistoryResponse404 | ListResponse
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
) -> Response[GetMemoryHistoryResponse404 | ListResponse]:
    """The full version chain (supersession lineage) of a memory

     Returns every version linked to this memory by supersession, oldest first: the memories it
    superseded and the ones that superseded it, including tombstoned rows. Useful for auditing how a
    fact evolved.

    Args:
        id (str):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[GetMemoryHistoryResponse404 | ListResponse]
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
) -> GetMemoryHistoryResponse404 | ListResponse | None:
    """The full version chain (supersession lineage) of a memory

     Returns every version linked to this memory by supersession, oldest first: the memories it
    superseded and the ones that superseded it, including tombstoned rows. Useful for auditing how a
    fact evolved.

    Args:
        id (str):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        GetMemoryHistoryResponse404 | ListResponse
    """

    return (
        await asyncio_detailed(
            id=id,
            client=client,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
