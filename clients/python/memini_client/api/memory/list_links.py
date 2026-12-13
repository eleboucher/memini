from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.list_links_response_500 import ListLinksResponse500
from ...models.namespace_links_response import NamespaceLinksResponse
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "get",
        "url": "/v1/links",
    }

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> ListLinksResponse500 | NamespaceLinksResponse | None:
    if response.status_code == 200:
        response_200 = NamespaceLinksResponse.from_dict(response.json())

        return response_200

    if response.status_code == 500:
        response_500 = ListLinksResponse500.from_dict(response.json())

        return response_500

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[ListLinksResponse500 | NamespaceLinksResponse]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[ListLinksResponse500 | NamespaceLinksResponse]:
    """List outgoing namespace links from the request namespace

    Args:
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ListLinksResponse500 | NamespaceLinksResponse]
    """

    kwargs = _get_kwargs(
        x_memini_namespace=x_memini_namespace,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
    x_memini_namespace: str | Unset = UNSET,
) -> ListLinksResponse500 | NamespaceLinksResponse | None:
    """List outgoing namespace links from the request namespace

    Args:
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ListLinksResponse500 | NamespaceLinksResponse
    """

    return sync_detailed(
        client=client,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[ListLinksResponse500 | NamespaceLinksResponse]:
    """List outgoing namespace links from the request namespace

    Args:
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ListLinksResponse500 | NamespaceLinksResponse]
    """

    kwargs = _get_kwargs(
        x_memini_namespace=x_memini_namespace,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    x_memini_namespace: str | Unset = UNSET,
) -> ListLinksResponse500 | NamespaceLinksResponse | None:
    """List outgoing namespace links from the request namespace

    Args:
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ListLinksResponse500 | NamespaceLinksResponse
    """

    return (
        await asyncio_detailed(
            client=client,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
