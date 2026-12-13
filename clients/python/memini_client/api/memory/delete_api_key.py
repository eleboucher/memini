from http import HTTPStatus
from typing import Any, cast
from urllib.parse import quote

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.delete_api_key_response_403 import DeleteApiKeyResponse403
from ...models.delete_api_key_response_404 import DeleteApiKeyResponse404
from ...models.delete_api_key_response_409 import DeleteApiKeyResponse409
from ...models.delete_api_key_response_501 import DeleteApiKeyResponse501
from ...types import Response


def _get_kwargs(
    name: str,
) -> dict[str, Any]:

    _kwargs: dict[str, Any] = {
        "method": "delete",
        "url": "/v1/keys/{name}".format(
            name=quote(str(name), safe=""),
        ),
    }

    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Any | DeleteApiKeyResponse403 | DeleteApiKeyResponse404 | DeleteApiKeyResponse409 | DeleteApiKeyResponse501 | None:
    if response.status_code == 204:
        response_204 = cast(Any, None)
        return response_204

    if response.status_code == 403:
        response_403 = DeleteApiKeyResponse403.from_dict(response.json())

        return response_403

    if response.status_code == 404:
        response_404 = DeleteApiKeyResponse404.from_dict(response.json())

        return response_404

    if response.status_code == 409:
        response_409 = DeleteApiKeyResponse409.from_dict(response.json())

        return response_409

    if response.status_code == 501:
        response_501 = DeleteApiKeyResponse501.from_dict(response.json())

        return response_501

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[
    Any | DeleteApiKeyResponse403 | DeleteApiKeyResponse404 | DeleteApiKeyResponse409 | DeleteApiKeyResponse501
]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    name: str,
    *,
    client: AuthenticatedClient | Client,
) -> Response[
    Any | DeleteApiKeyResponse403 | DeleteApiKeyResponse404 | DeleteApiKeyResponse409 | DeleteApiKeyResponse501
]:
    """Delete an API key

     Admin-gated, see listApiKeys. 404 if no such key exists; 409 for a MEMINI_API_KEYS_FILE-sourced key
    (remove it from the file instead), or when a named admin key targets ITSELF (self-delete) — a break-
    glass guard, use the admin env key or another admin key instead.

    Args:
        name (str):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Any | DeleteApiKeyResponse403 | DeleteApiKeyResponse404 | DeleteApiKeyResponse409 | DeleteApiKeyResponse501]
    """

    kwargs = _get_kwargs(
        name=name,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    name: str,
    *,
    client: AuthenticatedClient | Client,
) -> Any | DeleteApiKeyResponse403 | DeleteApiKeyResponse404 | DeleteApiKeyResponse409 | DeleteApiKeyResponse501 | None:
    """Delete an API key

     Admin-gated, see listApiKeys. 404 if no such key exists; 409 for a MEMINI_API_KEYS_FILE-sourced key
    (remove it from the file instead), or when a named admin key targets ITSELF (self-delete) — a break-
    glass guard, use the admin env key or another admin key instead.

    Args:
        name (str):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Any | DeleteApiKeyResponse403 | DeleteApiKeyResponse404 | DeleteApiKeyResponse409 | DeleteApiKeyResponse501
    """

    return sync_detailed(
        name=name,
        client=client,
    ).parsed


async def asyncio_detailed(
    name: str,
    *,
    client: AuthenticatedClient | Client,
) -> Response[
    Any | DeleteApiKeyResponse403 | DeleteApiKeyResponse404 | DeleteApiKeyResponse409 | DeleteApiKeyResponse501
]:
    """Delete an API key

     Admin-gated, see listApiKeys. 404 if no such key exists; 409 for a MEMINI_API_KEYS_FILE-sourced key
    (remove it from the file instead), or when a named admin key targets ITSELF (self-delete) — a break-
    glass guard, use the admin env key or another admin key instead.

    Args:
        name (str):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Any | DeleteApiKeyResponse403 | DeleteApiKeyResponse404 | DeleteApiKeyResponse409 | DeleteApiKeyResponse501]
    """

    kwargs = _get_kwargs(
        name=name,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    name: str,
    *,
    client: AuthenticatedClient | Client,
) -> Any | DeleteApiKeyResponse403 | DeleteApiKeyResponse404 | DeleteApiKeyResponse409 | DeleteApiKeyResponse501 | None:
    """Delete an API key

     Admin-gated, see listApiKeys. 404 if no such key exists; 409 for a MEMINI_API_KEYS_FILE-sourced key
    (remove it from the file instead), or when a named admin key targets ITSELF (self-delete) — a break-
    glass guard, use the admin env key or another admin key instead.

    Args:
        name (str):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Any | DeleteApiKeyResponse403 | DeleteApiKeyResponse404 | DeleteApiKeyResponse409 | DeleteApiKeyResponse501
    """

    return (
        await asyncio_detailed(
            name=name,
            client=client,
        )
    ).parsed
