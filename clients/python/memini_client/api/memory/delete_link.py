from http import HTTPStatus
from typing import Any, cast

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.delete_link_body import DeleteLinkBody
from ...models.delete_link_response_400 import DeleteLinkResponse400
from ...models.delete_link_response_404 import DeleteLinkResponse404
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    body: DeleteLinkBody | Unset = UNSET,
    dst: str | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    params: dict[str, Any] = {}

    params["dst"] = dst

    params = {k: v for k, v in params.items() if v is not UNSET and v is not None}

    _kwargs: dict[str, Any] = {
        "method": "delete",
        "url": "/v1/links",
        "params": params,
    }

    if not isinstance(body, Unset):
        _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Any | DeleteLinkResponse400 | DeleteLinkResponse404 | None:
    if response.status_code == 204:
        response_204 = cast(Any, None)
        return response_204

    if response.status_code == 400:
        response_400 = DeleteLinkResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 404:
        response_404 = DeleteLinkResponse404.from_dict(response.json())

        return response_404

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[Any | DeleteLinkResponse400 | DeleteLinkResponse404]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: DeleteLinkBody | Unset = UNSET,
    dst: str | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Any | DeleteLinkResponse400 | DeleteLinkResponse404]:
    """Delete a namespace link

    Args:
        dst (str | Unset):
        x_memini_namespace (str | Unset):
        body (DeleteLinkBody | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Any | DeleteLinkResponse400 | DeleteLinkResponse404]
    """

    kwargs = _get_kwargs(
        body=body,
        dst=dst,
        x_memini_namespace=x_memini_namespace,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
    body: DeleteLinkBody | Unset = UNSET,
    dst: str | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> Any | DeleteLinkResponse400 | DeleteLinkResponse404 | None:
    """Delete a namespace link

    Args:
        dst (str | Unset):
        x_memini_namespace (str | Unset):
        body (DeleteLinkBody | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Any | DeleteLinkResponse400 | DeleteLinkResponse404
    """

    return sync_detailed(
        client=client,
        body=body,
        dst=dst,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: DeleteLinkBody | Unset = UNSET,
    dst: str | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Any | DeleteLinkResponse400 | DeleteLinkResponse404]:
    """Delete a namespace link

    Args:
        dst (str | Unset):
        x_memini_namespace (str | Unset):
        body (DeleteLinkBody | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Any | DeleteLinkResponse400 | DeleteLinkResponse404]
    """

    kwargs = _get_kwargs(
        body=body,
        dst=dst,
        x_memini_namespace=x_memini_namespace,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    body: DeleteLinkBody | Unset = UNSET,
    dst: str | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> Any | DeleteLinkResponse400 | DeleteLinkResponse404 | None:
    """Delete a namespace link

    Args:
        dst (str | Unset):
        x_memini_namespace (str | Unset):
        body (DeleteLinkBody | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Any | DeleteLinkResponse400 | DeleteLinkResponse404
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
            dst=dst,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
