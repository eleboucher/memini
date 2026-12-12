from http import HTTPStatus
from typing import Any
from urllib.parse import quote

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.memory import Memory
from ...models.validate_memory_response_400 import ValidateMemoryResponse400
from ...models.validate_memory_response_404 import ValidateMemoryResponse404
from ...models.validate_memory_response_409 import ValidateMemoryResponse409
from ...models.validate_request import ValidateRequest
from ...types import UNSET, Response, Unset


def _get_kwargs(
    id: str,
    *,
    body: ValidateRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/memories/{id}/validate".format(
            id=quote(str(id), safe=""),
        ),
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Memory | ValidateMemoryResponse400 | ValidateMemoryResponse404 | ValidateMemoryResponse409 | None:
    if response.status_code == 200:
        response_200 = Memory.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = ValidateMemoryResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 404:
        response_404 = ValidateMemoryResponse404.from_dict(response.json())

        return response_404

    if response.status_code == 409:
        response_409 = ValidateMemoryResponse409.from_dict(response.json())

        return response_409

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[Memory | ValidateMemoryResponse400 | ValidateMemoryResponse404 | ValidateMemoryResponse409]:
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
    body: ValidateRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Memory | ValidateMemoryResponse400 | ValidateMemoryResponse404 | ValidateMemoryResponse409]:
    """Confirm or invalidate a memory

     Records a verdict on a memory. `confirmed` stamps it as verified now and reopens it if a verdict or
    a contradiction had closed it; `invalid` closes its validity so recall stops returning it, without
    deleting it. The id may be a unique prefix of at least 8 hex chars, resolved as on GET
    /v1/memories/{id}: no match is a 404 and more than one match is a 409 listing the colliding full
    ids.

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (ValidateRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Memory | ValidateMemoryResponse400 | ValidateMemoryResponse404 | ValidateMemoryResponse409]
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
    body: ValidateRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Memory | ValidateMemoryResponse400 | ValidateMemoryResponse404 | ValidateMemoryResponse409 | None:
    """Confirm or invalidate a memory

     Records a verdict on a memory. `confirmed` stamps it as verified now and reopens it if a verdict or
    a contradiction had closed it; `invalid` closes its validity so recall stops returning it, without
    deleting it. The id may be a unique prefix of at least 8 hex chars, resolved as on GET
    /v1/memories/{id}: no match is a 404 and more than one match is a 409 listing the colliding full
    ids.

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (ValidateRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Memory | ValidateMemoryResponse400 | ValidateMemoryResponse404 | ValidateMemoryResponse409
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
    body: ValidateRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Memory | ValidateMemoryResponse400 | ValidateMemoryResponse404 | ValidateMemoryResponse409]:
    """Confirm or invalidate a memory

     Records a verdict on a memory. `confirmed` stamps it as verified now and reopens it if a verdict or
    a contradiction had closed it; `invalid` closes its validity so recall stops returning it, without
    deleting it. The id may be a unique prefix of at least 8 hex chars, resolved as on GET
    /v1/memories/{id}: no match is a 404 and more than one match is a 409 listing the colliding full
    ids.

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (ValidateRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Memory | ValidateMemoryResponse400 | ValidateMemoryResponse404 | ValidateMemoryResponse409]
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
    body: ValidateRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Memory | ValidateMemoryResponse400 | ValidateMemoryResponse404 | ValidateMemoryResponse409 | None:
    """Confirm or invalidate a memory

     Records a verdict on a memory. `confirmed` stamps it as verified now and reopens it if a verdict or
    a contradiction had closed it; `invalid` closes its validity so recall stops returning it, without
    deleting it. The id may be a unique prefix of at least 8 hex chars, resolved as on GET
    /v1/memories/{id}: no match is a 404 and more than one match is a 409 listing the colliding full
    ids.

    Args:
        id (str):
        x_memini_namespace (str | Unset):
        body (ValidateRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Memory | ValidateMemoryResponse400 | ValidateMemoryResponse404 | ValidateMemoryResponse409
    """

    return (
        await asyncio_detailed(
            id=id,
            client=client,
            body=body,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
