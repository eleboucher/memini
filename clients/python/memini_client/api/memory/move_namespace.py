from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.move_namespace_body import MoveNamespaceBody
from ...models.move_namespace_response_400 import MoveNamespaceResponse400
from ...models.move_namespace_response_500 import MoveNamespaceResponse500
from ...models.renamespace_report import RenamespaceReport
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    body: MoveNamespaceBody,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/namespaces/move",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> MoveNamespaceResponse400 | MoveNamespaceResponse500 | RenamespaceReport | None:
    if response.status_code == 200:
        response_200 = RenamespaceReport.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = MoveNamespaceResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 500:
        response_500 = MoveNamespaceResponse500.from_dict(response.json())

        return response_500

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[MoveNamespaceResponse400 | MoveNamespaceResponse500 | RenamespaceReport]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: MoveNamespaceBody,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[MoveNamespaceResponse400 | MoveNamespaceResponse500 | RenamespaceReport]:
    """Relocate every memory in the request namespace to another namespace

     Moves all memories (including superseded and expired) from the request namespace (X-Memini-Namespace
    header) to the target namespace. The target is normalized (surrounding whitespace/slashes trimmed,
    duplicate separators collapsed) and rejected with 400 when it contains "*" or equals the source.
    Supports dry-run. Backed by the same Move operation as `memini namespace move`.

    Args:
        x_memini_namespace (str | Unset):
        body (MoveNamespaceBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[MoveNamespaceResponse400 | MoveNamespaceResponse500 | RenamespaceReport]
    """

    kwargs = _get_kwargs(
        body=body,
        x_memini_namespace=x_memini_namespace,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
    body: MoveNamespaceBody,
    x_memini_namespace: str | Unset = UNSET,
) -> MoveNamespaceResponse400 | MoveNamespaceResponse500 | RenamespaceReport | None:
    """Relocate every memory in the request namespace to another namespace

     Moves all memories (including superseded and expired) from the request namespace (X-Memini-Namespace
    header) to the target namespace. The target is normalized (surrounding whitespace/slashes trimmed,
    duplicate separators collapsed) and rejected with 400 when it contains "*" or equals the source.
    Supports dry-run. Backed by the same Move operation as `memini namespace move`.

    Args:
        x_memini_namespace (str | Unset):
        body (MoveNamespaceBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        MoveNamespaceResponse400 | MoveNamespaceResponse500 | RenamespaceReport
    """

    return sync_detailed(
        client=client,
        body=body,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: MoveNamespaceBody,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[MoveNamespaceResponse400 | MoveNamespaceResponse500 | RenamespaceReport]:
    """Relocate every memory in the request namespace to another namespace

     Moves all memories (including superseded and expired) from the request namespace (X-Memini-Namespace
    header) to the target namespace. The target is normalized (surrounding whitespace/slashes trimmed,
    duplicate separators collapsed) and rejected with 400 when it contains "*" or equals the source.
    Supports dry-run. Backed by the same Move operation as `memini namespace move`.

    Args:
        x_memini_namespace (str | Unset):
        body (MoveNamespaceBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[MoveNamespaceResponse400 | MoveNamespaceResponse500 | RenamespaceReport]
    """

    kwargs = _get_kwargs(
        body=body,
        x_memini_namespace=x_memini_namespace,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    body: MoveNamespaceBody,
    x_memini_namespace: str | Unset = UNSET,
) -> MoveNamespaceResponse400 | MoveNamespaceResponse500 | RenamespaceReport | None:
    """Relocate every memory in the request namespace to another namespace

     Moves all memories (including superseded and expired) from the request namespace (X-Memini-Namespace
    header) to the target namespace. The target is normalized (surrounding whitespace/slashes trimmed,
    duplicate separators collapsed) and rejected with 400 when it contains "*" or equals the source.
    Supports dry-run. Backed by the same Move operation as `memini namespace move`.

    Args:
        x_memini_namespace (str | Unset):
        body (MoveNamespaceBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        MoveNamespaceResponse400 | MoveNamespaceResponse500 | RenamespaceReport
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
