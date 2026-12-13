from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.renamespace_report import RenamespaceReport
from ...models.split_namespace_body import SplitNamespaceBody
from ...models.split_namespace_response_400 import SplitNamespaceResponse400
from ...models.split_namespace_response_500 import SplitNamespaceResponse500
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    body: SplitNamespaceBody,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/namespaces/split",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> RenamespaceReport | SplitNamespaceResponse400 | SplitNamespaceResponse500 | None:
    if response.status_code == 200:
        response_200 = RenamespaceReport.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = SplitNamespaceResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 500:
        response_500 = SplitNamespaceResponse500.from_dict(response.json())

        return response_500

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[RenamespaceReport | SplitNamespaceResponse400 | SplitNamespaceResponse500]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: SplitNamespaceBody,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[RenamespaceReport | SplitNamespaceResponse400 | SplitNamespaceResponse500]:
    """Split the request namespace by metadata keys

     Regroups the request namespace (X-Memini-Namespace header) by metadata, moving each record to the
    namespace named by the first of the given keys it carries. Supports dry-run. Backed by the same
    Split operation as `memini namespace split`.

    Args:
        x_memini_namespace (str | Unset):
        body (SplitNamespaceBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[RenamespaceReport | SplitNamespaceResponse400 | SplitNamespaceResponse500]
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
    body: SplitNamespaceBody,
    x_memini_namespace: str | Unset = UNSET,
) -> RenamespaceReport | SplitNamespaceResponse400 | SplitNamespaceResponse500 | None:
    """Split the request namespace by metadata keys

     Regroups the request namespace (X-Memini-Namespace header) by metadata, moving each record to the
    namespace named by the first of the given keys it carries. Supports dry-run. Backed by the same
    Split operation as `memini namespace split`.

    Args:
        x_memini_namespace (str | Unset):
        body (SplitNamespaceBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        RenamespaceReport | SplitNamespaceResponse400 | SplitNamespaceResponse500
    """

    return sync_detailed(
        client=client,
        body=body,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: SplitNamespaceBody,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[RenamespaceReport | SplitNamespaceResponse400 | SplitNamespaceResponse500]:
    """Split the request namespace by metadata keys

     Regroups the request namespace (X-Memini-Namespace header) by metadata, moving each record to the
    namespace named by the first of the given keys it carries. Supports dry-run. Backed by the same
    Split operation as `memini namespace split`.

    Args:
        x_memini_namespace (str | Unset):
        body (SplitNamespaceBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[RenamespaceReport | SplitNamespaceResponse400 | SplitNamespaceResponse500]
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
    body: SplitNamespaceBody,
    x_memini_namespace: str | Unset = UNSET,
) -> RenamespaceReport | SplitNamespaceResponse400 | SplitNamespaceResponse500 | None:
    """Split the request namespace by metadata keys

     Regroups the request namespace (X-Memini-Namespace header) by metadata, moving each record to the
    namespace named by the first of the given keys it carries. Supports dry-run. Backed by the same
    Split operation as `memini namespace split`.

    Args:
        x_memini_namespace (str | Unset):
        body (SplitNamespaceBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        RenamespaceReport | SplitNamespaceResponse400 | SplitNamespaceResponse500
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
