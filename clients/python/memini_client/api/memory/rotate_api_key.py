from http import HTTPStatus
from typing import Any
from urllib.parse import quote

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.api_key_with_secret import ApiKeyWithSecret
from ...models.rotate_api_key_response_403 import RotateApiKeyResponse403
from ...models.rotate_api_key_response_404 import RotateApiKeyResponse404
from ...models.rotate_api_key_response_409 import RotateApiKeyResponse409
from ...models.rotate_api_key_response_501 import RotateApiKeyResponse501
from ...types import Response


def _get_kwargs(
    name: str,
) -> dict[str, Any]:

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/keys/{name}/rotate".format(
            name=quote(str(name), safe=""),
        ),
    }

    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> (
    ApiKeyWithSecret
    | RotateApiKeyResponse403
    | RotateApiKeyResponse404
    | RotateApiKeyResponse409
    | RotateApiKeyResponse501
    | None
):
    if response.status_code == 200:
        response_200 = ApiKeyWithSecret.from_dict(response.json())

        return response_200

    if response.status_code == 403:
        response_403 = RotateApiKeyResponse403.from_dict(response.json())

        return response_403

    if response.status_code == 404:
        response_404 = RotateApiKeyResponse404.from_dict(response.json())

        return response_404

    if response.status_code == 409:
        response_409 = RotateApiKeyResponse409.from_dict(response.json())

        return response_409

    if response.status_code == 501:
        response_501 = RotateApiKeyResponse501.from_dict(response.json())

        return response_501

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[
    ApiKeyWithSecret
    | RotateApiKeyResponse403
    | RotateApiKeyResponse404
    | RotateApiKeyResponse409
    | RotateApiKeyResponse501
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
    ApiKeyWithSecret
    | RotateApiKeyResponse403
    | RotateApiKeyResponse404
    | RotateApiKeyResponse409
    | RotateApiKeyResponse501
]:
    """Rotate an API key's secret, returning the new secret exactly once

     Admin-gated, see listApiKeys. Generates a fresh secret (the one canonical generator,
    apiauth.GenerateSecret); the old secret stops authenticating immediately. Preserves the key's
    created_at, home/default namespace bindings, disabled state, and admin capability unchanged. A named
    admin key MAY rotate itself — unlike self-demote, self-disable, and self-delete, rotation is a
    credential refresh handed back to the prover of the old secret, not a capability loss. 404 if no
    such key exists; 409 for a MEMINI_API_KEYS_FILE-sourced key.

    Args:
        name (str):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ApiKeyWithSecret | RotateApiKeyResponse403 | RotateApiKeyResponse404 | RotateApiKeyResponse409 | RotateApiKeyResponse501]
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
) -> (
    ApiKeyWithSecret
    | RotateApiKeyResponse403
    | RotateApiKeyResponse404
    | RotateApiKeyResponse409
    | RotateApiKeyResponse501
    | None
):
    """Rotate an API key's secret, returning the new secret exactly once

     Admin-gated, see listApiKeys. Generates a fresh secret (the one canonical generator,
    apiauth.GenerateSecret); the old secret stops authenticating immediately. Preserves the key's
    created_at, home/default namespace bindings, disabled state, and admin capability unchanged. A named
    admin key MAY rotate itself — unlike self-demote, self-disable, and self-delete, rotation is a
    credential refresh handed back to the prover of the old secret, not a capability loss. 404 if no
    such key exists; 409 for a MEMINI_API_KEYS_FILE-sourced key.

    Args:
        name (str):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ApiKeyWithSecret | RotateApiKeyResponse403 | RotateApiKeyResponse404 | RotateApiKeyResponse409 | RotateApiKeyResponse501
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
    ApiKeyWithSecret
    | RotateApiKeyResponse403
    | RotateApiKeyResponse404
    | RotateApiKeyResponse409
    | RotateApiKeyResponse501
]:
    """Rotate an API key's secret, returning the new secret exactly once

     Admin-gated, see listApiKeys. Generates a fresh secret (the one canonical generator,
    apiauth.GenerateSecret); the old secret stops authenticating immediately. Preserves the key's
    created_at, home/default namespace bindings, disabled state, and admin capability unchanged. A named
    admin key MAY rotate itself — unlike self-demote, self-disable, and self-delete, rotation is a
    credential refresh handed back to the prover of the old secret, not a capability loss. 404 if no
    such key exists; 409 for a MEMINI_API_KEYS_FILE-sourced key.

    Args:
        name (str):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ApiKeyWithSecret | RotateApiKeyResponse403 | RotateApiKeyResponse404 | RotateApiKeyResponse409 | RotateApiKeyResponse501]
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
) -> (
    ApiKeyWithSecret
    | RotateApiKeyResponse403
    | RotateApiKeyResponse404
    | RotateApiKeyResponse409
    | RotateApiKeyResponse501
    | None
):
    """Rotate an API key's secret, returning the new secret exactly once

     Admin-gated, see listApiKeys. Generates a fresh secret (the one canonical generator,
    apiauth.GenerateSecret); the old secret stops authenticating immediately. Preserves the key's
    created_at, home/default namespace bindings, disabled state, and admin capability unchanged. A named
    admin key MAY rotate itself — unlike self-demote, self-disable, and self-delete, rotation is a
    credential refresh handed back to the prover of the old secret, not a capability loss. 404 if no
    such key exists; 409 for a MEMINI_API_KEYS_FILE-sourced key.

    Args:
        name (str):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ApiKeyWithSecret | RotateApiKeyResponse403 | RotateApiKeyResponse404 | RotateApiKeyResponse409 | RotateApiKeyResponse501
    """

    return (
        await asyncio_detailed(
            name=name,
            client=client,
        )
    ).parsed
