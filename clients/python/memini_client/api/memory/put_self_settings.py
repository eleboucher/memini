from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.client_settings import ClientSettings
from ...models.put_self_settings_response_400 import PutSelfSettingsResponse400
from ...models.put_self_settings_response_401 import PutSelfSettingsResponse401
from ...models.put_self_settings_response_403 import PutSelfSettingsResponse403
from ...models.put_self_settings_response_409 import PutSelfSettingsResponse409
from ...models.put_self_settings_response_501 import PutSelfSettingsResponse501
from ...models.self_response import SelfResponse
from ...types import Response


def _get_kwargs(
    *,
    body: ClientSettings,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}

    _kwargs: dict[str, Any] = {
        "method": "put",
        "url": "/v1/self/settings",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> (
    PutSelfSettingsResponse400
    | PutSelfSettingsResponse401
    | PutSelfSettingsResponse403
    | PutSelfSettingsResponse409
    | PutSelfSettingsResponse501
    | SelfResponse
    | None
):
    if response.status_code == 200:
        response_200 = SelfResponse.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = PutSelfSettingsResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 401:
        response_401 = PutSelfSettingsResponse401.from_dict(response.json())

        return response_401

    if response.status_code == 403:
        response_403 = PutSelfSettingsResponse403.from_dict(response.json())

        return response_403

    if response.status_code == 409:
        response_409 = PutSelfSettingsResponse409.from_dict(response.json())

        return response_409

    if response.status_code == 501:
        response_501 = PutSelfSettingsResponse501.from_dict(response.json())

        return response_501

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[
    PutSelfSettingsResponse400
    | PutSelfSettingsResponse401
    | PutSelfSettingsResponse403
    | PutSelfSettingsResponse409
    | PutSelfSettingsResponse501
    | SelfResponse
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
    PutSelfSettingsResponse400
    | PutSelfSettingsResponse401
    | PutSelfSettingsResponse403
    | PutSelfSettingsResponse409
    | PutSelfSettingsResponse501
    | SelfResponse
]:
    """Replace the caller's own per-key behavioral settings

     Full-replace semantics: the body REPLACES the settings stored on the API key the request
    authenticated with. Only the fields explicitly set in the body are stored; a field omitted from the
    body returns to inheriting (the server's global defaults, then the built-ins). Clients are expected
    to GET /v1/self, edit, and PUT the result back — there is no merge/patch variant. Requires a NAMED
    key: the admin env key and dev mode authenticate with no principal, so there is no "self" to update
    — 403, use PUT /v1/settings/defaults for the global layer instead. 409 for a MEMINI_API_KEYS_FILE-
    sourced key (its settings come from that file, immutable at runtime — same convention as PATCH
    /v1/keys/{name}). 501 against a storage backend that cannot persist per-key settings.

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
        Response[PutSelfSettingsResponse400 | PutSelfSettingsResponse401 | PutSelfSettingsResponse403 | PutSelfSettingsResponse409 | PutSelfSettingsResponse501 | SelfResponse]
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
    PutSelfSettingsResponse400
    | PutSelfSettingsResponse401
    | PutSelfSettingsResponse403
    | PutSelfSettingsResponse409
    | PutSelfSettingsResponse501
    | SelfResponse
    | None
):
    """Replace the caller's own per-key behavioral settings

     Full-replace semantics: the body REPLACES the settings stored on the API key the request
    authenticated with. Only the fields explicitly set in the body are stored; a field omitted from the
    body returns to inheriting (the server's global defaults, then the built-ins). Clients are expected
    to GET /v1/self, edit, and PUT the result back — there is no merge/patch variant. Requires a NAMED
    key: the admin env key and dev mode authenticate with no principal, so there is no "self" to update
    — 403, use PUT /v1/settings/defaults for the global layer instead. 409 for a MEMINI_API_KEYS_FILE-
    sourced key (its settings come from that file, immutable at runtime — same convention as PATCH
    /v1/keys/{name}). 501 against a storage backend that cannot persist per-key settings.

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
        PutSelfSettingsResponse400 | PutSelfSettingsResponse401 | PutSelfSettingsResponse403 | PutSelfSettingsResponse409 | PutSelfSettingsResponse501 | SelfResponse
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
    PutSelfSettingsResponse400
    | PutSelfSettingsResponse401
    | PutSelfSettingsResponse403
    | PutSelfSettingsResponse409
    | PutSelfSettingsResponse501
    | SelfResponse
]:
    """Replace the caller's own per-key behavioral settings

     Full-replace semantics: the body REPLACES the settings stored on the API key the request
    authenticated with. Only the fields explicitly set in the body are stored; a field omitted from the
    body returns to inheriting (the server's global defaults, then the built-ins). Clients are expected
    to GET /v1/self, edit, and PUT the result back — there is no merge/patch variant. Requires a NAMED
    key: the admin env key and dev mode authenticate with no principal, so there is no "self" to update
    — 403, use PUT /v1/settings/defaults for the global layer instead. 409 for a MEMINI_API_KEYS_FILE-
    sourced key (its settings come from that file, immutable at runtime — same convention as PATCH
    /v1/keys/{name}). 501 against a storage backend that cannot persist per-key settings.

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
        Response[PutSelfSettingsResponse400 | PutSelfSettingsResponse401 | PutSelfSettingsResponse403 | PutSelfSettingsResponse409 | PutSelfSettingsResponse501 | SelfResponse]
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
    PutSelfSettingsResponse400
    | PutSelfSettingsResponse401
    | PutSelfSettingsResponse403
    | PutSelfSettingsResponse409
    | PutSelfSettingsResponse501
    | SelfResponse
    | None
):
    """Replace the caller's own per-key behavioral settings

     Full-replace semantics: the body REPLACES the settings stored on the API key the request
    authenticated with. Only the fields explicitly set in the body are stored; a field omitted from the
    body returns to inheriting (the server's global defaults, then the built-ins). Clients are expected
    to GET /v1/self, edit, and PUT the result back — there is no merge/patch variant. Requires a NAMED
    key: the admin env key and dev mode authenticate with no principal, so there is no "self" to update
    — 403, use PUT /v1/settings/defaults for the global layer instead. 409 for a MEMINI_API_KEYS_FILE-
    sourced key (its settings come from that file, immutable at runtime — same convention as PATCH
    /v1/keys/{name}). 501 against a storage backend that cannot persist per-key settings.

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
        PutSelfSettingsResponse400 | PutSelfSettingsResponse401 | PutSelfSettingsResponse403 | PutSelfSettingsResponse409 | PutSelfSettingsResponse501 | SelfResponse
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
        )
    ).parsed
