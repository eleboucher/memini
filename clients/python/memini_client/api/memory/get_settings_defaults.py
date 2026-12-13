from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.get_settings_defaults_response_401 import GetSettingsDefaultsResponse401
from ...models.get_settings_defaults_response_403 import GetSettingsDefaultsResponse403
from ...models.get_settings_defaults_response_501 import GetSettingsDefaultsResponse501
from ...models.settings_defaults_response import SettingsDefaultsResponse
from ...types import Response


def _get_kwargs() -> dict[str, Any]:

    _kwargs: dict[str, Any] = {
        "method": "get",
        "url": "/v1/settings/defaults",
    }

    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> (
    GetSettingsDefaultsResponse401
    | GetSettingsDefaultsResponse403
    | GetSettingsDefaultsResponse501
    | SettingsDefaultsResponse
    | None
):
    if response.status_code == 200:
        response_200 = SettingsDefaultsResponse.from_dict(response.json())

        return response_200

    if response.status_code == 401:
        response_401 = GetSettingsDefaultsResponse401.from_dict(response.json())

        return response_401

    if response.status_code == 403:
        response_403 = GetSettingsDefaultsResponse403.from_dict(response.json())

        return response_403

    if response.status_code == 501:
        response_501 = GetSettingsDefaultsResponse501.from_dict(response.json())

        return response_501

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[
    GetSettingsDefaultsResponse401
    | GetSettingsDefaultsResponse403
    | GetSettingsDefaultsResponse501
    | SettingsDefaultsResponse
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
) -> Response[
    GetSettingsDefaultsResponse401
    | GetSettingsDefaultsResponse403
    | GetSettingsDefaultsResponse501
    | SettingsDefaultsResponse
]:
    """The server's global default ClientSettings

     The defaults every key inherits from absent a per-key override. Admin-gated like /v1/keys (see
    listApiKeys): allowed for the admin env key, a named key with admin=true, or dev/bootstrap mode; a
    non-admin named table or file key gets 403 — such a caller sees its own merged result via
    /v1/handshake or /v1/self instead.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[GetSettingsDefaultsResponse401 | GetSettingsDefaultsResponse403 | GetSettingsDefaultsResponse501 | SettingsDefaultsResponse]
    """

    kwargs = _get_kwargs()

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
) -> (
    GetSettingsDefaultsResponse401
    | GetSettingsDefaultsResponse403
    | GetSettingsDefaultsResponse501
    | SettingsDefaultsResponse
    | None
):
    """The server's global default ClientSettings

     The defaults every key inherits from absent a per-key override. Admin-gated like /v1/keys (see
    listApiKeys): allowed for the admin env key, a named key with admin=true, or dev/bootstrap mode; a
    non-admin named table or file key gets 403 — such a caller sees its own merged result via
    /v1/handshake or /v1/self instead.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        GetSettingsDefaultsResponse401 | GetSettingsDefaultsResponse403 | GetSettingsDefaultsResponse501 | SettingsDefaultsResponse
    """

    return sync_detailed(
        client=client,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
) -> Response[
    GetSettingsDefaultsResponse401
    | GetSettingsDefaultsResponse403
    | GetSettingsDefaultsResponse501
    | SettingsDefaultsResponse
]:
    """The server's global default ClientSettings

     The defaults every key inherits from absent a per-key override. Admin-gated like /v1/keys (see
    listApiKeys): allowed for the admin env key, a named key with admin=true, or dev/bootstrap mode; a
    non-admin named table or file key gets 403 — such a caller sees its own merged result via
    /v1/handshake or /v1/self instead.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[GetSettingsDefaultsResponse401 | GetSettingsDefaultsResponse403 | GetSettingsDefaultsResponse501 | SettingsDefaultsResponse]
    """

    kwargs = _get_kwargs()

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
) -> (
    GetSettingsDefaultsResponse401
    | GetSettingsDefaultsResponse403
    | GetSettingsDefaultsResponse501
    | SettingsDefaultsResponse
    | None
):
    """The server's global default ClientSettings

     The defaults every key inherits from absent a per-key override. Admin-gated like /v1/keys (see
    listApiKeys): allowed for the admin env key, a named key with admin=true, or dev/bootstrap mode; a
    non-admin named table or file key gets 403 — such a caller sees its own merged result via
    /v1/handshake or /v1/self instead.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        GetSettingsDefaultsResponse401 | GetSettingsDefaultsResponse403 | GetSettingsDefaultsResponse501 | SettingsDefaultsResponse
    """

    return (
        await asyncio_detailed(
            client=client,
        )
    ).parsed
