from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.get_stats_response_500 import GetStatsResponse500
from ...models.stats import Stats
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    all_namespaces: bool | Unset = False,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    params: dict[str, Any] = {}

    params["all_namespaces"] = all_namespaces

    params = {k: v for k, v in params.items() if v is not UNSET and v is not None}

    _kwargs: dict[str, Any] = {
        "method": "get",
        "url": "/v1/stats",
        "params": params,
    }

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> GetStatsResponse500 | Stats | None:
    if response.status_code == 200:
        response_200 = Stats.from_dict(response.json())

        return response_200

    if response.status_code == 500:
        response_500 = GetStatsResponse500.from_dict(response.json())

        return response_500

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[GetStatsResponse500 | Stats]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    all_namespaces: bool | Unset = False,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[GetStatsResponse500 | Stats]:
    """Per-namespace overview (counts by tier, accesses, importance)

    Args:
        all_namespaces (bool | Unset):  Default: False.
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[GetStatsResponse500 | Stats]
    """

    kwargs = _get_kwargs(
        all_namespaces=all_namespaces,
        x_memini_namespace=x_memini_namespace,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
    all_namespaces: bool | Unset = False,
    x_memini_namespace: str | Unset = UNSET,
) -> GetStatsResponse500 | Stats | None:
    """Per-namespace overview (counts by tier, accesses, importance)

    Args:
        all_namespaces (bool | Unset):  Default: False.
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        GetStatsResponse500 | Stats
    """

    return sync_detailed(
        client=client,
        all_namespaces=all_namespaces,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    all_namespaces: bool | Unset = False,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[GetStatsResponse500 | Stats]:
    """Per-namespace overview (counts by tier, accesses, importance)

    Args:
        all_namespaces (bool | Unset):  Default: False.
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[GetStatsResponse500 | Stats]
    """

    kwargs = _get_kwargs(
        all_namespaces=all_namespaces,
        x_memini_namespace=x_memini_namespace,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    all_namespaces: bool | Unset = False,
    x_memini_namespace: str | Unset = UNSET,
) -> GetStatsResponse500 | Stats | None:
    """Per-namespace overview (counts by tier, accesses, importance)

    Args:
        all_namespaces (bool | Unset):  Default: False.
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        GetStatsResponse500 | Stats
    """

    return (
        await asyncio_detailed(
            client=client,
            all_namespaces=all_namespaces,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
