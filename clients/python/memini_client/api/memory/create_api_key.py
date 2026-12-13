from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.api_key_with_secret import ApiKeyWithSecret
from ...models.create_api_key_request import CreateApiKeyRequest
from ...models.create_api_key_response_400 import CreateApiKeyResponse400
from ...models.create_api_key_response_403 import CreateApiKeyResponse403
from ...models.create_api_key_response_409 import CreateApiKeyResponse409
from ...models.create_api_key_response_501 import CreateApiKeyResponse501
from ...types import Response


def _get_kwargs(
    *,
    body: CreateApiKeyRequest,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/keys",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> (
    ApiKeyWithSecret
    | CreateApiKeyResponse400
    | CreateApiKeyResponse403
    | CreateApiKeyResponse409
    | CreateApiKeyResponse501
    | None
):
    if response.status_code == 201:
        response_201 = ApiKeyWithSecret.from_dict(response.json())

        return response_201

    if response.status_code == 400:
        response_400 = CreateApiKeyResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 403:
        response_403 = CreateApiKeyResponse403.from_dict(response.json())

        return response_403

    if response.status_code == 409:
        response_409 = CreateApiKeyResponse409.from_dict(response.json())

        return response_409

    if response.status_code == 501:
        response_501 = CreateApiKeyResponse501.from_dict(response.json())

        return response_501

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[
    ApiKeyWithSecret
    | CreateApiKeyResponse400
    | CreateApiKeyResponse403
    | CreateApiKeyResponse409
    | CreateApiKeyResponse501
]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: CreateApiKeyRequest,
) -> Response[
    ApiKeyWithSecret
    | CreateApiKeyResponse400
    | CreateApiKeyResponse403
    | CreateApiKeyResponse409
    | CreateApiKeyResponse501
]:
    """Create a new API key, returning its secret exactly once

     Admin-gated, see listApiKeys. This is the UI-first bootstrap path: with no admin key configured and
    no keys yet (auth disabled), create the first key here and auth is enforced immediately afterward —
    no TTL lag (see apiauth.Config.Invalidate). 409 if the name is already taken, whether by a table key
    or a MEMINI_API_KEYS_FILE entry. home/default_namespace are normalized and validated exactly like
    `memini key add`.

    Args:
        body (CreateApiKeyRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ApiKeyWithSecret | CreateApiKeyResponse400 | CreateApiKeyResponse403 | CreateApiKeyResponse409 | CreateApiKeyResponse501]
    """

    kwargs = _get_kwargs(
        body=body,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
    body: CreateApiKeyRequest,
) -> (
    ApiKeyWithSecret
    | CreateApiKeyResponse400
    | CreateApiKeyResponse403
    | CreateApiKeyResponse409
    | CreateApiKeyResponse501
    | None
):
    """Create a new API key, returning its secret exactly once

     Admin-gated, see listApiKeys. This is the UI-first bootstrap path: with no admin key configured and
    no keys yet (auth disabled), create the first key here and auth is enforced immediately afterward —
    no TTL lag (see apiauth.Config.Invalidate). 409 if the name is already taken, whether by a table key
    or a MEMINI_API_KEYS_FILE entry. home/default_namespace are normalized and validated exactly like
    `memini key add`.

    Args:
        body (CreateApiKeyRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ApiKeyWithSecret | CreateApiKeyResponse400 | CreateApiKeyResponse403 | CreateApiKeyResponse409 | CreateApiKeyResponse501
    """

    return sync_detailed(
        client=client,
        body=body,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: CreateApiKeyRequest,
) -> Response[
    ApiKeyWithSecret
    | CreateApiKeyResponse400
    | CreateApiKeyResponse403
    | CreateApiKeyResponse409
    | CreateApiKeyResponse501
]:
    """Create a new API key, returning its secret exactly once

     Admin-gated, see listApiKeys. This is the UI-first bootstrap path: with no admin key configured and
    no keys yet (auth disabled), create the first key here and auth is enforced immediately afterward —
    no TTL lag (see apiauth.Config.Invalidate). 409 if the name is already taken, whether by a table key
    or a MEMINI_API_KEYS_FILE entry. home/default_namespace are normalized and validated exactly like
    `memini key add`.

    Args:
        body (CreateApiKeyRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ApiKeyWithSecret | CreateApiKeyResponse400 | CreateApiKeyResponse403 | CreateApiKeyResponse409 | CreateApiKeyResponse501]
    """

    kwargs = _get_kwargs(
        body=body,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    body: CreateApiKeyRequest,
) -> (
    ApiKeyWithSecret
    | CreateApiKeyResponse400
    | CreateApiKeyResponse403
    | CreateApiKeyResponse409
    | CreateApiKeyResponse501
    | None
):
    """Create a new API key, returning its secret exactly once

     Admin-gated, see listApiKeys. This is the UI-first bootstrap path: with no admin key configured and
    no keys yet (auth disabled), create the first key here and auth is enforced immediately afterward —
    no TTL lag (see apiauth.Config.Invalidate). 409 if the name is already taken, whether by a table key
    or a MEMINI_API_KEYS_FILE entry. home/default_namespace are normalized and validated exactly like
    `memini key add`.

    Args:
        body (CreateApiKeyRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ApiKeyWithSecret | CreateApiKeyResponse400 | CreateApiKeyResponse403 | CreateApiKeyResponse409 | CreateApiKeyResponse501
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
        )
    ).parsed
