from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.get_read_set_response_400 import GetReadSetResponse400
from ...models.get_read_set_response_500 import GetReadSetResponse500
from ...models.read_set_response import ReadSetResponse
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
        "url": "/v1/namespaces/readset",
    }

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> GetReadSetResponse400 | GetReadSetResponse500 | ReadSetResponse | None:
    if response.status_code == 200:
        response_200 = ReadSetResponse.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = GetReadSetResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 500:
        response_500 = GetReadSetResponse500.from_dict(response.json())

        return response_500

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[GetReadSetResponse400 | GetReadSetResponse500 | ReadSetResponse]:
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
) -> Response[GetReadSetResponse400 | GetReadSetResponse500 | ReadSetResponse]:
    """Resolve the structural read set for the request namespace

     Introspection endpoint: which namespaces a recall/briefing on the request namespace would draw from
    by default, and why (origin) — independent of any one request's tier filter. Header-scoped like
    `/v1/namespaces/briefing` (no path param): the namespace comes from X-Memini-Namespace, and
    X-Memini-Home, when set, contributes the home leg.

    Args:
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[GetReadSetResponse400 | GetReadSetResponse500 | ReadSetResponse]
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
) -> GetReadSetResponse400 | GetReadSetResponse500 | ReadSetResponse | None:
    """Resolve the structural read set for the request namespace

     Introspection endpoint: which namespaces a recall/briefing on the request namespace would draw from
    by default, and why (origin) — independent of any one request's tier filter. Header-scoped like
    `/v1/namespaces/briefing` (no path param): the namespace comes from X-Memini-Namespace, and
    X-Memini-Home, when set, contributes the home leg.

    Args:
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        GetReadSetResponse400 | GetReadSetResponse500 | ReadSetResponse
    """

    return sync_detailed(
        client=client,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[GetReadSetResponse400 | GetReadSetResponse500 | ReadSetResponse]:
    """Resolve the structural read set for the request namespace

     Introspection endpoint: which namespaces a recall/briefing on the request namespace would draw from
    by default, and why (origin) — independent of any one request's tier filter. Header-scoped like
    `/v1/namespaces/briefing` (no path param): the namespace comes from X-Memini-Namespace, and
    X-Memini-Home, when set, contributes the home leg.

    Args:
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[GetReadSetResponse400 | GetReadSetResponse500 | ReadSetResponse]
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
) -> GetReadSetResponse400 | GetReadSetResponse500 | ReadSetResponse | None:
    """Resolve the structural read set for the request namespace

     Introspection endpoint: which namespaces a recall/briefing on the request namespace would draw from
    by default, and why (origin) — independent of any one request's tier filter. Header-scoped like
    `/v1/namespaces/briefing` (no path param): the namespace comes from X-Memini-Namespace, and
    X-Memini-Home, when set, contributes the home leg.

    Args:
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        GetReadSetResponse400 | GetReadSetResponse500 | ReadSetResponse
    """

    return (
        await asyncio_detailed(
            client=client,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
