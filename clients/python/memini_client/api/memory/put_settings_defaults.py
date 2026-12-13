from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.client_settings import ClientSettings
from ...models.put_settings_defaults_response_400 import PutSettingsDefaultsResponse400
from ...models.put_settings_defaults_response_403 import PutSettingsDefaultsResponse403
from ...models.put_settings_defaults_response_501 import PutSettingsDefaultsResponse501
from ...types import Response


def _get_kwargs(
    *,
    body: ClientSettings,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}

    _kwargs: dict[str, Any] = {
        "method": "put",
        "url": "/v1/settings/defaults",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> (
    ClientSettings
    | PutSettingsDefaultsResponse400
    | PutSettingsDefaultsResponse403
    | PutSettingsDefaultsResponse501
    | None
):
    if response.status_code == 200:
        response_200 = ClientSettings.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = PutSettingsDefaultsResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 403:
        response_403 = PutSettingsDefaultsResponse403.from_dict(response.json())

        return response_403

    if response.status_code == 501:
        response_501 = PutSettingsDefaultsResponse501.from_dict(response.json())

        return response_501

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[
    ClientSettings | PutSettingsDefaultsResponse400 | PutSettingsDefaultsResponse403 | PutSettingsDefaultsResponse501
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
    body: ClientSettings,
) -> Response[
    ClientSettings | PutSettingsDefaultsResponse400 | PutSettingsDefaultsResponse403 | PutSettingsDefaultsResponse501
]:
    """Replace the server's global default ClientSettings

     Admin-gated like /v1/keys (see listApiKeys — the admin env key, a named key with admin=true, or dev
    mode): this changes what every key on the server inherits absent its own override. May be rejected
    when the server locks this layer read-only via its own configuration — a later phase's concern, not
    this contract's.

    Args:
        body (ClientSettings): Behavioral/injection settings, resolved by merging built-in
            defaults with any server global defaults and any per-key override. Every field is optional
            in the schema — absent means "inherit from the next layer down" — but a fully resolved
            ClientSettings (as returned by /v1/handshake, /v1/self, and GET /v1/settings/defaults)
            always carries every field.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ClientSettings | PutSettingsDefaultsResponse400 | PutSettingsDefaultsResponse403 | PutSettingsDefaultsResponse501]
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
    body: ClientSettings,
) -> (
    ClientSettings
    | PutSettingsDefaultsResponse400
    | PutSettingsDefaultsResponse403
    | PutSettingsDefaultsResponse501
    | None
):
    """Replace the server's global default ClientSettings

     Admin-gated like /v1/keys (see listApiKeys — the admin env key, a named key with admin=true, or dev
    mode): this changes what every key on the server inherits absent its own override. May be rejected
    when the server locks this layer read-only via its own configuration — a later phase's concern, not
    this contract's.

    Args:
        body (ClientSettings): Behavioral/injection settings, resolved by merging built-in
            defaults with any server global defaults and any per-key override. Every field is optional
            in the schema — absent means "inherit from the next layer down" — but a fully resolved
            ClientSettings (as returned by /v1/handshake, /v1/self, and GET /v1/settings/defaults)
            always carries every field.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ClientSettings | PutSettingsDefaultsResponse400 | PutSettingsDefaultsResponse403 | PutSettingsDefaultsResponse501
    """

    return sync_detailed(
        client=client,
        body=body,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: ClientSettings,
) -> Response[
    ClientSettings | PutSettingsDefaultsResponse400 | PutSettingsDefaultsResponse403 | PutSettingsDefaultsResponse501
]:
    """Replace the server's global default ClientSettings

     Admin-gated like /v1/keys (see listApiKeys — the admin env key, a named key with admin=true, or dev
    mode): this changes what every key on the server inherits absent its own override. May be rejected
    when the server locks this layer read-only via its own configuration — a later phase's concern, not
    this contract's.

    Args:
        body (ClientSettings): Behavioral/injection settings, resolved by merging built-in
            defaults with any server global defaults and any per-key override. Every field is optional
            in the schema — absent means "inherit from the next layer down" — but a fully resolved
            ClientSettings (as returned by /v1/handshake, /v1/self, and GET /v1/settings/defaults)
            always carries every field.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ClientSettings | PutSettingsDefaultsResponse400 | PutSettingsDefaultsResponse403 | PutSettingsDefaultsResponse501]
    """

    kwargs = _get_kwargs(
        body=body,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    body: ClientSettings,
) -> (
    ClientSettings
    | PutSettingsDefaultsResponse400
    | PutSettingsDefaultsResponse403
    | PutSettingsDefaultsResponse501
    | None
):
    """Replace the server's global default ClientSettings

     Admin-gated like /v1/keys (see listApiKeys — the admin env key, a named key with admin=true, or dev
    mode): this changes what every key on the server inherits absent its own override. May be rejected
    when the server locks this layer read-only via its own configuration — a later phase's concern, not
    this contract's.

    Args:
        body (ClientSettings): Behavioral/injection settings, resolved by merging built-in
            defaults with any server global defaults and any per-key override. Every field is optional
            in the schema — absent means "inherit from the next layer down" — but a fully resolved
            ClientSettings (as returned by /v1/handshake, /v1/self, and GET /v1/settings/defaults)
            always carries every field.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ClientSettings | PutSettingsDefaultsResponse400 | PutSettingsDefaultsResponse403 | PutSettingsDefaultsResponse501
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
        )
    ).parsed
