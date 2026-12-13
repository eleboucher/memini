from http import HTTPStatus
from typing import Any
from urllib.parse import quote

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.api_key import ApiKey
from ...models.update_api_key_request import UpdateApiKeyRequest
from ...models.update_api_key_response_400 import UpdateApiKeyResponse400
from ...models.update_api_key_response_403 import UpdateApiKeyResponse403
from ...models.update_api_key_response_404 import UpdateApiKeyResponse404
from ...models.update_api_key_response_409 import UpdateApiKeyResponse409
from ...models.update_api_key_response_501 import UpdateApiKeyResponse501
from ...types import Response


def _get_kwargs(
    name: str,
    *,
    body: UpdateApiKeyRequest,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}

    _kwargs: dict[str, Any] = {
        "method": "patch",
        "url": "/v1/keys/{name}".format(
            name=quote(str(name), safe=""),
        ),
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> (
    ApiKey
    | UpdateApiKeyResponse400
    | UpdateApiKeyResponse403
    | UpdateApiKeyResponse404
    | UpdateApiKeyResponse409
    | UpdateApiKeyResponse501
    | None
):
    if response.status_code == 200:
        response_200 = ApiKey.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = UpdateApiKeyResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 403:
        response_403 = UpdateApiKeyResponse403.from_dict(response.json())

        return response_403

    if response.status_code == 404:
        response_404 = UpdateApiKeyResponse404.from_dict(response.json())

        return response_404

    if response.status_code == 409:
        response_409 = UpdateApiKeyResponse409.from_dict(response.json())

        return response_409

    if response.status_code == 501:
        response_501 = UpdateApiKeyResponse501.from_dict(response.json())

        return response_501

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[
    ApiKey
    | UpdateApiKeyResponse400
    | UpdateApiKeyResponse403
    | UpdateApiKeyResponse404
    | UpdateApiKeyResponse409
    | UpdateApiKeyResponse501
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
    body: UpdateApiKeyRequest,
) -> Response[
    ApiKey
    | UpdateApiKeyResponse400
    | UpdateApiKeyResponse403
    | UpdateApiKeyResponse404
    | UpdateApiKeyResponse409
    | UpdateApiKeyResponse501
]:
    """Update an API key's home namespace, default namespace, disabled state, admin capability, read-only
    capability, and/or per-key settings

     Admin-gated, see listApiKeys. Preserve-unspecified semantics matching `memini key add`'s rotation
    contract: an omitted field leaves the stored value unchanged; an explicitly passed field — including
    an explicit empty home/default_namespace, disabled=false, or admin=false — overrides it. A
    `settings` object replaces the key's per-key behavioral settings override: its present fields
    replace the corresponding stored values, while fields left unset within it continue to inherit the
    server's global defaults. 404 if no such key exists; 409 for a MEMINI_API_KEYS_FILE-sourced key
    (managed declaratively via that file, not this API), or when a named admin key targets ITSELF with
    admin=false (self-demote) or disabled=true (self-disable) — a break-glass guard, use the admin env
    key or another admin key instead.

    Args:
        name (str):
        body (UpdateApiKeyRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ApiKey | UpdateApiKeyResponse400 | UpdateApiKeyResponse403 | UpdateApiKeyResponse404 | UpdateApiKeyResponse409 | UpdateApiKeyResponse501]
    """

    kwargs = _get_kwargs(
        name=name,
        body=body,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    name: str,
    *,
    client: AuthenticatedClient | Client,
    body: UpdateApiKeyRequest,
) -> (
    ApiKey
    | UpdateApiKeyResponse400
    | UpdateApiKeyResponse403
    | UpdateApiKeyResponse404
    | UpdateApiKeyResponse409
    | UpdateApiKeyResponse501
    | None
):
    """Update an API key's home namespace, default namespace, disabled state, admin capability, read-only
    capability, and/or per-key settings

     Admin-gated, see listApiKeys. Preserve-unspecified semantics matching `memini key add`'s rotation
    contract: an omitted field leaves the stored value unchanged; an explicitly passed field — including
    an explicit empty home/default_namespace, disabled=false, or admin=false — overrides it. A
    `settings` object replaces the key's per-key behavioral settings override: its present fields
    replace the corresponding stored values, while fields left unset within it continue to inherit the
    server's global defaults. 404 if no such key exists; 409 for a MEMINI_API_KEYS_FILE-sourced key
    (managed declaratively via that file, not this API), or when a named admin key targets ITSELF with
    admin=false (self-demote) or disabled=true (self-disable) — a break-glass guard, use the admin env
    key or another admin key instead.

    Args:
        name (str):
        body (UpdateApiKeyRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ApiKey | UpdateApiKeyResponse400 | UpdateApiKeyResponse403 | UpdateApiKeyResponse404 | UpdateApiKeyResponse409 | UpdateApiKeyResponse501
    """

    return sync_detailed(
        name=name,
        client=client,
        body=body,
    ).parsed


async def asyncio_detailed(
    name: str,
    *,
    client: AuthenticatedClient | Client,
    body: UpdateApiKeyRequest,
) -> Response[
    ApiKey
    | UpdateApiKeyResponse400
    | UpdateApiKeyResponse403
    | UpdateApiKeyResponse404
    | UpdateApiKeyResponse409
    | UpdateApiKeyResponse501
]:
    """Update an API key's home namespace, default namespace, disabled state, admin capability, read-only
    capability, and/or per-key settings

     Admin-gated, see listApiKeys. Preserve-unspecified semantics matching `memini key add`'s rotation
    contract: an omitted field leaves the stored value unchanged; an explicitly passed field — including
    an explicit empty home/default_namespace, disabled=false, or admin=false — overrides it. A
    `settings` object replaces the key's per-key behavioral settings override: its present fields
    replace the corresponding stored values, while fields left unset within it continue to inherit the
    server's global defaults. 404 if no such key exists; 409 for a MEMINI_API_KEYS_FILE-sourced key
    (managed declaratively via that file, not this API), or when a named admin key targets ITSELF with
    admin=false (self-demote) or disabled=true (self-disable) — a break-glass guard, use the admin env
    key or another admin key instead.

    Args:
        name (str):
        body (UpdateApiKeyRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ApiKey | UpdateApiKeyResponse400 | UpdateApiKeyResponse403 | UpdateApiKeyResponse404 | UpdateApiKeyResponse409 | UpdateApiKeyResponse501]
    """

    kwargs = _get_kwargs(
        name=name,
        body=body,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    name: str,
    *,
    client: AuthenticatedClient | Client,
    body: UpdateApiKeyRequest,
) -> (
    ApiKey
    | UpdateApiKeyResponse400
    | UpdateApiKeyResponse403
    | UpdateApiKeyResponse404
    | UpdateApiKeyResponse409
    | UpdateApiKeyResponse501
    | None
):
    """Update an API key's home namespace, default namespace, disabled state, admin capability, read-only
    capability, and/or per-key settings

     Admin-gated, see listApiKeys. Preserve-unspecified semantics matching `memini key add`'s rotation
    contract: an omitted field leaves the stored value unchanged; an explicitly passed field — including
    an explicit empty home/default_namespace, disabled=false, or admin=false — overrides it. A
    `settings` object replaces the key's per-key behavioral settings override: its present fields
    replace the corresponding stored values, while fields left unset within it continue to inherit the
    server's global defaults. 404 if no such key exists; 409 for a MEMINI_API_KEYS_FILE-sourced key
    (managed declaratively via that file, not this API), or when a named admin key targets ITSELF with
    admin=false (self-demote) or disabled=true (self-disable) — a break-glass guard, use the admin env
    key or another admin key instead.

    Args:
        name (str):
        body (UpdateApiKeyRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ApiKey | UpdateApiKeyResponse400 | UpdateApiKeyResponse403 | UpdateApiKeyResponse404 | UpdateApiKeyResponse409 | UpdateApiKeyResponse501
    """

    return (
        await asyncio_detailed(
            name=name,
            client=client,
            body=body,
        )
    ).parsed
