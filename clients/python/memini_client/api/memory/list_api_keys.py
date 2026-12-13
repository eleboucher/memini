from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.api_keys_response import ApiKeysResponse
from ...models.list_api_keys_response_403 import ListApiKeysResponse403
from ...models.list_api_keys_response_501 import ListApiKeysResponse501
from ...types import Response


def _get_kwargs() -> dict[str, Any]:

    _kwargs: dict[str, Any] = {
        "method": "get",
        "url": "/v1/keys",
    }

    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> ApiKeysResponse | ListApiKeysResponse403 | ListApiKeysResponse501 | None:
    if response.status_code == 200:
        response_200 = ApiKeysResponse.from_dict(response.json())

        return response_200

    if response.status_code == 403:
        response_403 = ListApiKeysResponse403.from_dict(response.json())

        return response_403

    if response.status_code == 501:
        response_501 = ListApiKeysResponse501.from_dict(response.json())

        return response_501

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[ApiKeysResponse | ListApiKeysResponse403 | ListApiKeysResponse501]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
) -> Response[ApiKeysResponse | ListApiKeysResponse403 | ListApiKeysResponse501]:
    """List API keys (name/home/default namespace/created/disabled/admin/read_only/source — never a secret
    or hash)

     Admin-gated: allowed for the admin env key (MEMINI_API_KEY), a named key with admin=true, or
    dev/bootstrap mode (auth disabled entirely — no admin key, an empty api_keys table, and no
    MEMINI_API_KEYS_FILE keys). A request authenticated by a non-admin named table or file key gets 403.
    Includes keys from both the api_keys table (source=db, mutable via this API) and the declarative
    MEMINI_API_KEYS_FILE (source=file, read-only here — see updateApiKey/deleteApiKey/rotateApiKey).

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ApiKeysResponse | ListApiKeysResponse403 | ListApiKeysResponse501]
    """

    kwargs = _get_kwargs()

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
) -> ApiKeysResponse | ListApiKeysResponse403 | ListApiKeysResponse501 | None:
    """List API keys (name/home/default namespace/created/disabled/admin/read_only/source — never a secret
    or hash)

     Admin-gated: allowed for the admin env key (MEMINI_API_KEY), a named key with admin=true, or
    dev/bootstrap mode (auth disabled entirely — no admin key, an empty api_keys table, and no
    MEMINI_API_KEYS_FILE keys). A request authenticated by a non-admin named table or file key gets 403.
    Includes keys from both the api_keys table (source=db, mutable via this API) and the declarative
    MEMINI_API_KEYS_FILE (source=file, read-only here — see updateApiKey/deleteApiKey/rotateApiKey).

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ApiKeysResponse | ListApiKeysResponse403 | ListApiKeysResponse501
    """

    return sync_detailed(
        client=client,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
) -> Response[ApiKeysResponse | ListApiKeysResponse403 | ListApiKeysResponse501]:
    """List API keys (name/home/default namespace/created/disabled/admin/read_only/source — never a secret
    or hash)

     Admin-gated: allowed for the admin env key (MEMINI_API_KEY), a named key with admin=true, or
    dev/bootstrap mode (auth disabled entirely — no admin key, an empty api_keys table, and no
    MEMINI_API_KEYS_FILE keys). A request authenticated by a non-admin named table or file key gets 403.
    Includes keys from both the api_keys table (source=db, mutable via this API) and the declarative
    MEMINI_API_KEYS_FILE (source=file, read-only here — see updateApiKey/deleteApiKey/rotateApiKey).

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ApiKeysResponse | ListApiKeysResponse403 | ListApiKeysResponse501]
    """

    kwargs = _get_kwargs()

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
) -> ApiKeysResponse | ListApiKeysResponse403 | ListApiKeysResponse501 | None:
    """List API keys (name/home/default namespace/created/disabled/admin/read_only/source — never a secret
    or hash)

     Admin-gated: allowed for the admin env key (MEMINI_API_KEY), a named key with admin=true, or
    dev/bootstrap mode (auth disabled entirely — no admin key, an empty api_keys table, and no
    MEMINI_API_KEYS_FILE keys). A request authenticated by a non-admin named table or file key gets 403.
    Includes keys from both the api_keys table (source=db, mutable via this API) and the declarative
    MEMINI_API_KEYS_FILE (source=file, read-only here — see updateApiKey/deleteApiKey/rotateApiKey).

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ApiKeysResponse | ListApiKeysResponse403 | ListApiKeysResponse501
    """

    return (
        await asyncio_detailed(
            client=client,
        )
    ).parsed
