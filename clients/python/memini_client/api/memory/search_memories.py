from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.search_memories_response_400 import SearchMemoriesResponse400
from ...models.search_request import SearchRequest
from ...models.search_response import SearchResponse
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    body: SearchRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/search",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> SearchMemoriesResponse400 | SearchResponse | None:
    if response.status_code == 200:
        response_200 = SearchResponse.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = SearchMemoriesResponse400.from_dict(response.json())

        return response_400

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[SearchMemoriesResponse400 | SearchResponse]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: SearchRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[SearchMemoriesResponse400 | SearchResponse]:
    """Recall memories via hybrid (vector + keyword) search

    Args:
        x_memini_namespace (str | Unset):
        body (SearchRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[SearchMemoriesResponse400 | SearchResponse]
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
    body: SearchRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> SearchMemoriesResponse400 | SearchResponse | None:
    """Recall memories via hybrid (vector + keyword) search

    Args:
        x_memini_namespace (str | Unset):
        body (SearchRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        SearchMemoriesResponse400 | SearchResponse
    """

    return sync_detailed(
        client=client,
        body=body,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: SearchRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[SearchMemoriesResponse400 | SearchResponse]:
    """Recall memories via hybrid (vector + keyword) search

    Args:
        x_memini_namespace (str | Unset):
        body (SearchRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[SearchMemoriesResponse400 | SearchResponse]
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
    body: SearchRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> SearchMemoriesResponse400 | SearchResponse | None:
    """Recall memories via hybrid (vector + keyword) search

    Args:
        x_memini_namespace (str | Unset):
        body (SearchRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        SearchMemoriesResponse400 | SearchResponse
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
