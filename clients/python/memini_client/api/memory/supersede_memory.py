from http import HTTPStatus
from typing import Any, cast
from urllib.parse import quote

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.supersede_memory_response_400 import SupersedeMemoryResponse400
from ...models.supersede_memory_response_404 import SupersedeMemoryResponse404
from ...models.supersede_request import SupersedeRequest
from ...types import UNSET, Response, Unset


def _get_kwargs(
    id: str,
    *,
    body: SupersedeRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/memories/{id}/supersede".format(
            id=quote(str(id), safe=""),
        ),
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Any | SupersedeMemoryResponse400 | SupersedeMemoryResponse404 | None:
    if response.status_code == 204:
        response_204 = cast(Any, None)
        return response_204

    if response.status_code == 400:
        response_400 = SupersedeMemoryResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 404:
        response_404 = SupersedeMemoryResponse404.from_dict(response.json())

        return response_404

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[Any | SupersedeMemoryResponse400 | SupersedeMemoryResponse404]:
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
    body: SupersedeRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Any | SupersedeMemoryResponse400 | SupersedeMemoryResponse404]:
    """Tombstone a memory, recording it was replaced by `by`.

     Stamps `superseded_by` and `valid_to` on the target. The row stays in the store for audit/time-
    travel and is hard-deleted by the maintenance sweeper after `TombstoneTTL`.

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (SupersedeRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Any | SupersedeMemoryResponse400 | SupersedeMemoryResponse404]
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
    body: SupersedeRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Any | SupersedeMemoryResponse400 | SupersedeMemoryResponse404 | None:
    """Tombstone a memory, recording it was replaced by `by`.

     Stamps `superseded_by` and `valid_to` on the target. The row stays in the store for audit/time-
    travel and is hard-deleted by the maintenance sweeper after `TombstoneTTL`.

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (SupersedeRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Any | SupersedeMemoryResponse400 | SupersedeMemoryResponse404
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
    body: SupersedeRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Any | SupersedeMemoryResponse400 | SupersedeMemoryResponse404]:
    """Tombstone a memory, recording it was replaced by `by`.

     Stamps `superseded_by` and `valid_to` on the target. The row stays in the store for audit/time-
    travel and is hard-deleted by the maintenance sweeper after `TombstoneTTL`.

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (SupersedeRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Any | SupersedeMemoryResponse400 | SupersedeMemoryResponse404]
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
    body: SupersedeRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Any | SupersedeMemoryResponse400 | SupersedeMemoryResponse404 | None:
    """Tombstone a memory, recording it was replaced by `by`.

     Stamps `superseded_by` and `valid_to` on the target. The row stays in the store for audit/time-
    travel and is hard-deleted by the maintenance sweeper after `TombstoneTTL`.

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (SupersedeRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Any | SupersedeMemoryResponse400 | SupersedeMemoryResponse404
    """

    return (
        await asyncio_detailed(
            id=id,
            client=client,
            body=body,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
