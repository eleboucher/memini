from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.delete_namespace_response import DeleteNamespaceResponse
from ...models.delete_namespace_response_400 import DeleteNamespaceResponse400
from ...models.delete_namespace_response_500 import DeleteNamespaceResponse500
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "delete",
        "url": "/v1/namespaces",
    }

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> DeleteNamespaceResponse | DeleteNamespaceResponse400 | DeleteNamespaceResponse500 | None:
    if response.status_code == 200:
        response_200 = DeleteNamespaceResponse.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = DeleteNamespaceResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 500:
        response_500 = DeleteNamespaceResponse500.from_dict(response.json())

        return response_500

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[DeleteNamespaceResponse | DeleteNamespaceResponse400 | DeleteNamespaceResponse500]:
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
) -> Response[DeleteNamespaceResponse | DeleteNamespaceResponse400 | DeleteNamespaceResponse500]:
    """Delete every memory in the request namespace

     Deletes all memories in the namespace given by the X-Memini-Namespace header. The namespace comes
    from the header (not the URL path), so a hierarchical name like "work/memini" needs no path encoding
    and works through any proxy.

    Args:
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[DeleteNamespaceResponse | DeleteNamespaceResponse400 | DeleteNamespaceResponse500]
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
) -> DeleteNamespaceResponse | DeleteNamespaceResponse400 | DeleteNamespaceResponse500 | None:
    """Delete every memory in the request namespace

     Deletes all memories in the namespace given by the X-Memini-Namespace header. The namespace comes
    from the header (not the URL path), so a hierarchical name like "work/memini" needs no path encoding
    and works through any proxy.

    Args:
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        DeleteNamespaceResponse | DeleteNamespaceResponse400 | DeleteNamespaceResponse500
    """

    return sync_detailed(
        client=client,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[DeleteNamespaceResponse | DeleteNamespaceResponse400 | DeleteNamespaceResponse500]:
    """Delete every memory in the request namespace

     Deletes all memories in the namespace given by the X-Memini-Namespace header. The namespace comes
    from the header (not the URL path), so a hierarchical name like "work/memini" needs no path encoding
    and works through any proxy.

    Args:
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[DeleteNamespaceResponse | DeleteNamespaceResponse400 | DeleteNamespaceResponse500]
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
) -> DeleteNamespaceResponse | DeleteNamespaceResponse400 | DeleteNamespaceResponse500 | None:
    """Delete every memory in the request namespace

     Deletes all memories in the namespace given by the X-Memini-Namespace header. The namespace comes
    from the header (not the URL path), so a hierarchical name like "work/memini" needs no path encoding
    and works through any proxy.

    Args:
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        DeleteNamespaceResponse | DeleteNamespaceResponse400 | DeleteNamespaceResponse500
    """

    return (
        await asyncio_detailed(
            client=client,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
