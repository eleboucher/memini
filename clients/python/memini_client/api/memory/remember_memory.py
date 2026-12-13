from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.memory import Memory
from ...models.remember_memory_response_200 import RememberMemoryResponse200
from ...models.remember_memory_response_400 import RememberMemoryResponse400
from ...models.remember_memory_response_401 import RememberMemoryResponse401
from ...models.remember_request import RememberRequest
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    body: RememberRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/memories",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Memory | RememberMemoryResponse200 | RememberMemoryResponse400 | RememberMemoryResponse401 | None:
    if response.status_code == 200:
        response_200 = RememberMemoryResponse200.from_dict(response.json())

        return response_200

    if response.status_code == 201:
        response_201 = Memory.from_dict(response.json())

        return response_201

    if response.status_code == 400:
        response_400 = RememberMemoryResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 401:
        response_401 = RememberMemoryResponse401.from_dict(response.json())

        return response_401

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[Memory | RememberMemoryResponse200 | RememberMemoryResponse400 | RememberMemoryResponse401]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: RememberRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Memory | RememberMemoryResponse200 | RememberMemoryResponse400 | RememberMemoryResponse401]:
    """Remember (store) a memory

    Args:
        x_memini_namespace (str | Unset):
        body (RememberRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Memory | RememberMemoryResponse200 | RememberMemoryResponse400 | RememberMemoryResponse401]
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
    body: RememberRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Memory | RememberMemoryResponse200 | RememberMemoryResponse400 | RememberMemoryResponse401 | None:
    """Remember (store) a memory

    Args:
        x_memini_namespace (str | Unset):
        body (RememberRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Memory | RememberMemoryResponse200 | RememberMemoryResponse400 | RememberMemoryResponse401
    """

    return sync_detailed(
        client=client,
        body=body,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: RememberRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Memory | RememberMemoryResponse200 | RememberMemoryResponse400 | RememberMemoryResponse401]:
    """Remember (store) a memory

    Args:
        x_memini_namespace (str | Unset):
        body (RememberRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Memory | RememberMemoryResponse200 | RememberMemoryResponse400 | RememberMemoryResponse401]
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
    body: RememberRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Memory | RememberMemoryResponse200 | RememberMemoryResponse400 | RememberMemoryResponse401 | None:
    """Remember (store) a memory

    Args:
        x_memini_namespace (str | Unset):
        body (RememberRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Memory | RememberMemoryResponse200 | RememberMemoryResponse400 | RememberMemoryResponse401
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
