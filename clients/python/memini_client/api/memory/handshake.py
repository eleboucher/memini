from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.handshake_request import HandshakeRequest
from ...models.handshake_response import HandshakeResponse
from ...models.handshake_response_400 import HandshakeResponse400
from ...models.handshake_response_401 import HandshakeResponse401
from ...types import Response


def _get_kwargs(
    *,
    body: HandshakeRequest,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/handshake",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> HandshakeResponse | HandshakeResponse400 | HandshakeResponse401 | None:
    if response.status_code == 200:
        response_200 = HandshakeResponse.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = HandshakeResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 401:
        response_401 = HandshakeResponse401.from_dict(response.json())

        return response_401

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[HandshakeResponse | HandshakeResponse400 | HandshakeResponse401]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: HandshakeRequest,
) -> Response[HandshakeResponse | HandshakeResponse400 | HandshakeResponse401]:
    """Resolve namespace, identity, and behavioral settings from client-supplied project facts

     The client→server handshake: the client sends what it knows about the project (git
    remote/toplevel/cwd, an optional agent suffix, and any namespace it already has an opinion about)
    plus its own name/version; the server resolves the effective namespace (an explicit pin beats
    MEMINI_NAMESPACE beats a declared value beats derivation from the project facts beats the caller's
    key-level default beats the server default), the caller's identity, the fully-merged ClientSettings
    (built-in defaults, overridden by the server's global defaults, overridden by any per-key settings),
    and the read set the resolved namespace draws from. This is the single source of truth for namespace
    resolution — clients no longer derive or cache it locally.

    Args:
        body (HandshakeRequest): Client→server handshake input: what the client currently knows
            about the project and about itself. project.cwd_basename is the only field every caller
            can always supply (even a bare directory with no git repo); everything else sharpens the
            resolution.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[HandshakeResponse | HandshakeResponse400 | HandshakeResponse401]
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
    body: HandshakeRequest,
) -> HandshakeResponse | HandshakeResponse400 | HandshakeResponse401 | None:
    """Resolve namespace, identity, and behavioral settings from client-supplied project facts

     The client→server handshake: the client sends what it knows about the project (git
    remote/toplevel/cwd, an optional agent suffix, and any namespace it already has an opinion about)
    plus its own name/version; the server resolves the effective namespace (an explicit pin beats
    MEMINI_NAMESPACE beats a declared value beats derivation from the project facts beats the caller's
    key-level default beats the server default), the caller's identity, the fully-merged ClientSettings
    (built-in defaults, overridden by the server's global defaults, overridden by any per-key settings),
    and the read set the resolved namespace draws from. This is the single source of truth for namespace
    resolution — clients no longer derive or cache it locally.

    Args:
        body (HandshakeRequest): Client→server handshake input: what the client currently knows
            about the project and about itself. project.cwd_basename is the only field every caller
            can always supply (even a bare directory with no git repo); everything else sharpens the
            resolution.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        HandshakeResponse | HandshakeResponse400 | HandshakeResponse401
    """

    return sync_detailed(
        client=client,
        body=body,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: HandshakeRequest,
) -> Response[HandshakeResponse | HandshakeResponse400 | HandshakeResponse401]:
    """Resolve namespace, identity, and behavioral settings from client-supplied project facts

     The client→server handshake: the client sends what it knows about the project (git
    remote/toplevel/cwd, an optional agent suffix, and any namespace it already has an opinion about)
    plus its own name/version; the server resolves the effective namespace (an explicit pin beats
    MEMINI_NAMESPACE beats a declared value beats derivation from the project facts beats the caller's
    key-level default beats the server default), the caller's identity, the fully-merged ClientSettings
    (built-in defaults, overridden by the server's global defaults, overridden by any per-key settings),
    and the read set the resolved namespace draws from. This is the single source of truth for namespace
    resolution — clients no longer derive or cache it locally.

    Args:
        body (HandshakeRequest): Client→server handshake input: what the client currently knows
            about the project and about itself. project.cwd_basename is the only field every caller
            can always supply (even a bare directory with no git repo); everything else sharpens the
            resolution.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[HandshakeResponse | HandshakeResponse400 | HandshakeResponse401]
    """

    kwargs = _get_kwargs(
        body=body,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    body: HandshakeRequest,
) -> HandshakeResponse | HandshakeResponse400 | HandshakeResponse401 | None:
    """Resolve namespace, identity, and behavioral settings from client-supplied project facts

     The client→server handshake: the client sends what it knows about the project (git
    remote/toplevel/cwd, an optional agent suffix, and any namespace it already has an opinion about)
    plus its own name/version; the server resolves the effective namespace (an explicit pin beats
    MEMINI_NAMESPACE beats a declared value beats derivation from the project facts beats the caller's
    key-level default beats the server default), the caller's identity, the fully-merged ClientSettings
    (built-in defaults, overridden by the server's global defaults, overridden by any per-key settings),
    and the read set the resolved namespace draws from. This is the single source of truth for namespace
    resolution — clients no longer derive or cache it locally.

    Args:
        body (HandshakeRequest): Client→server handshake input: what the client currently knows
            about the project and about itself. project.cwd_basename is the only field every caller
            can always supply (even a bare directory with no git repo); everything else sharpens the
            resolution.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        HandshakeResponse | HandshakeResponse400 | HandshakeResponse401
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
        )
    ).parsed
