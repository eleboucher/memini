from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.pin import Pin
from ...models.pin_put_request import PinPutRequest
from ...models.put_pin_response_400 import PutPinResponse400
from ...models.put_pin_response_501 import PutPinResponse501
from ...types import Response


def _get_kwargs(
    *,
    body: PinPutRequest,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}

    _kwargs: dict[str, Any] = {
        "method": "put",
        "url": "/v1/pins",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Pin | PutPinResponse400 | PutPinResponse501 | None:
    if response.status_code == 200:
        response_200 = Pin.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = PutPinResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 501:
        response_501 = PutPinResponse501.from_dict(response.json())

        return response_501

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[Pin | PutPinResponse400 | PutPinResponse501]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: PinPutRequest,
) -> Response[Pin | PutPinResponse400 | PutPinResponse501]:
    """Create or replace an explicit project→namespace pin

     Any caller may pin — admin key, dev mode, or a named table/file key. Writes are activity-logged with
    their author (event kind "pin"); that audit trail is the control, not an authorization gate. Pins
    are keyed by remote_url (canonicalized) and/or toplevel_path — at least one must be given, 400
    otherwise. A pin beats every other namespace_source, including MEMINI_NAMESPACE, at handshake time.

    Args:
        body (PinPutRequest): At least one of remote_url/toplevel_path is required (400 if neither
            is given) — that is the key fact the pin is stored under.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Pin | PutPinResponse400 | PutPinResponse501]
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
    body: PinPutRequest,
) -> Pin | PutPinResponse400 | PutPinResponse501 | None:
    """Create or replace an explicit project→namespace pin

     Any caller may pin — admin key, dev mode, or a named table/file key. Writes are activity-logged with
    their author (event kind "pin"); that audit trail is the control, not an authorization gate. Pins
    are keyed by remote_url (canonicalized) and/or toplevel_path — at least one must be given, 400
    otherwise. A pin beats every other namespace_source, including MEMINI_NAMESPACE, at handshake time.

    Args:
        body (PinPutRequest): At least one of remote_url/toplevel_path is required (400 if neither
            is given) — that is the key fact the pin is stored under.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Pin | PutPinResponse400 | PutPinResponse501
    """

    return sync_detailed(
        client=client,
        body=body,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: PinPutRequest,
) -> Response[Pin | PutPinResponse400 | PutPinResponse501]:
    """Create or replace an explicit project→namespace pin

     Any caller may pin — admin key, dev mode, or a named table/file key. Writes are activity-logged with
    their author (event kind "pin"); that audit trail is the control, not an authorization gate. Pins
    are keyed by remote_url (canonicalized) and/or toplevel_path — at least one must be given, 400
    otherwise. A pin beats every other namespace_source, including MEMINI_NAMESPACE, at handshake time.

    Args:
        body (PinPutRequest): At least one of remote_url/toplevel_path is required (400 if neither
            is given) — that is the key fact the pin is stored under.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Pin | PutPinResponse400 | PutPinResponse501]
    """

    kwargs = _get_kwargs(
        body=body,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    body: PinPutRequest,
) -> Pin | PutPinResponse400 | PutPinResponse501 | None:
    """Create or replace an explicit project→namespace pin

     Any caller may pin — admin key, dev mode, or a named table/file key. Writes are activity-logged with
    their author (event kind "pin"); that audit trail is the control, not an authorization gate. Pins
    are keyed by remote_url (canonicalized) and/or toplevel_path — at least one must be given, 400
    otherwise. A pin beats every other namespace_source, including MEMINI_NAMESPACE, at handshake time.

    Args:
        body (PinPutRequest): At least one of remote_url/toplevel_path is required (400 if neither
            is given) — that is the key fact the pin is stored under.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Pin | PutPinResponse400 | PutPinResponse501
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
        )
    ).parsed
