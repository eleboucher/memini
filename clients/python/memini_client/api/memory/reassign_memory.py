from http import HTTPStatus
from typing import Any
from urllib.parse import quote

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.reassign_memory_body import ReassignMemoryBody
from ...models.reassign_memory_response_200 import ReassignMemoryResponse200
from ...models.reassign_memory_response_400 import ReassignMemoryResponse400
from ...models.reassign_memory_response_404 import ReassignMemoryResponse404
from ...models.reassign_memory_response_500 import ReassignMemoryResponse500
from ...types import UNSET, Response, Unset


def _get_kwargs(
    id: str,
    *,
    body: ReassignMemoryBody,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/memories/{id}/reassign".format(
            id=quote(str(id), safe=""),
        ),
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> (
    ReassignMemoryResponse200 | ReassignMemoryResponse400 | ReassignMemoryResponse404 | ReassignMemoryResponse500 | None
):
    if response.status_code == 200:
        response_200 = ReassignMemoryResponse200.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = ReassignMemoryResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 404:
        response_404 = ReassignMemoryResponse404.from_dict(response.json())

        return response_404

    if response.status_code == 500:
        response_500 = ReassignMemoryResponse500.from_dict(response.json())

        return response_500

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[
    ReassignMemoryResponse200 | ReassignMemoryResponse400 | ReassignMemoryResponse404 | ReassignMemoryResponse500
]:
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
    body: ReassignMemoryBody,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[
    ReassignMemoryResponse200 | ReassignMemoryResponse400 | ReassignMemoryResponse404 | ReassignMemoryResponse500
]:
    """Move a single memory to a different namespace

     Relocates one memory to the target namespace. The memory must exist in the request namespace (via
    the X-Memini-Namespace header); otherwise 404. The target is normalized (surrounding
    whitespace/slashes trimmed, duplicate separators collapsed) and rejected with 400 when it contains
    "*" or equals the request namespace. Backed by Store.Reassign.

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (ReassignMemoryBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ReassignMemoryResponse200 | ReassignMemoryResponse400 | ReassignMemoryResponse404 | ReassignMemoryResponse500]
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
    body: ReassignMemoryBody,
    x_memini_namespace: str | Unset = UNSET,
) -> (
    ReassignMemoryResponse200 | ReassignMemoryResponse400 | ReassignMemoryResponse404 | ReassignMemoryResponse500 | None
):
    """Move a single memory to a different namespace

     Relocates one memory to the target namespace. The memory must exist in the request namespace (via
    the X-Memini-Namespace header); otherwise 404. The target is normalized (surrounding
    whitespace/slashes trimmed, duplicate separators collapsed) and rejected with 400 when it contains
    "*" or equals the request namespace. Backed by Store.Reassign.

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (ReassignMemoryBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ReassignMemoryResponse200 | ReassignMemoryResponse400 | ReassignMemoryResponse404 | ReassignMemoryResponse500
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
    body: ReassignMemoryBody,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[
    ReassignMemoryResponse200 | ReassignMemoryResponse400 | ReassignMemoryResponse404 | ReassignMemoryResponse500
]:
    """Move a single memory to a different namespace

     Relocates one memory to the target namespace. The memory must exist in the request namespace (via
    the X-Memini-Namespace header); otherwise 404. The target is normalized (surrounding
    whitespace/slashes trimmed, duplicate separators collapsed) and rejected with 400 when it contains
    "*" or equals the request namespace. Backed by Store.Reassign.

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (ReassignMemoryBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ReassignMemoryResponse200 | ReassignMemoryResponse400 | ReassignMemoryResponse404 | ReassignMemoryResponse500]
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
    body: ReassignMemoryBody,
    x_memini_namespace: str | Unset = UNSET,
) -> (
    ReassignMemoryResponse200 | ReassignMemoryResponse400 | ReassignMemoryResponse404 | ReassignMemoryResponse500 | None
):
    """Move a single memory to a different namespace

     Relocates one memory to the target namespace. The memory must exist in the request namespace (via
    the X-Memini-Namespace header); otherwise 404. The target is normalized (surrounding
    whitespace/slashes trimmed, duplicate separators collapsed) and rejected with 400 when it contains
    "*" or equals the request namespace. Backed by Store.Reassign.

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (ReassignMemoryBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ReassignMemoryResponse200 | ReassignMemoryResponse400 | ReassignMemoryResponse404 | ReassignMemoryResponse500
    """

    return (
        await asyncio_detailed(
            id=id,
            client=client,
            body=body,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
