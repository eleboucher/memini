from http import HTTPStatus
from typing import Any, cast

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.delete_pin_response_400 import DeletePinResponse400
from ...models.delete_pin_response_404 import DeletePinResponse404
from ...models.delete_pin_response_501 import DeletePinResponse501
from ...models.pin_delete_request import PinDeleteRequest
from ...types import Response


def _get_kwargs(
    *,
    body: PinDeleteRequest,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}

    _kwargs: dict[str, Any] = {
        "method": "delete",
        "url": "/v1/pins",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Any | DeletePinResponse400 | DeletePinResponse404 | DeletePinResponse501 | None:
    if response.status_code == 204:
        response_204 = cast(Any, None)
        return response_204

    if response.status_code == 400:
        response_400 = DeletePinResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 404:
        response_404 = DeletePinResponse404.from_dict(response.json())

        return response_404

    if response.status_code == 501:
        response_501 = DeletePinResponse501.from_dict(response.json())

        return response_501

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[Any | DeletePinResponse400 | DeletePinResponse404 | DeletePinResponse501]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: PinDeleteRequest,
) -> Response[Any | DeletePinResponse400 | DeletePinResponse404 | DeletePinResponse501]:
    """Delete an explicit project→namespace pin

     Any caller may unpin — same authorization as putPin, with the delete activity-logged the same way
    (event kind "unpin"). remote_url and/or toplevel_path identify the pin to remove — at least one must
    be given, 400 otherwise.

    Args:
        body (PinDeleteRequest): At least one of remote_url/toplevel_path is required (400 if
            neither is given) to identify the pin to delete.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Any | DeletePinResponse400 | DeletePinResponse404 | DeletePinResponse501]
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
    body: PinDeleteRequest,
) -> Any | DeletePinResponse400 | DeletePinResponse404 | DeletePinResponse501 | None:
    """Delete an explicit project→namespace pin

     Any caller may unpin — same authorization as putPin, with the delete activity-logged the same way
    (event kind "unpin"). remote_url and/or toplevel_path identify the pin to remove — at least one must
    be given, 400 otherwise.

    Args:
        body (PinDeleteRequest): At least one of remote_url/toplevel_path is required (400 if
            neither is given) to identify the pin to delete.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Any | DeletePinResponse400 | DeletePinResponse404 | DeletePinResponse501
    """

    return sync_detailed(
        client=client,
        body=body,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: PinDeleteRequest,
) -> Response[Any | DeletePinResponse400 | DeletePinResponse404 | DeletePinResponse501]:
    """Delete an explicit project→namespace pin

     Any caller may unpin — same authorization as putPin, with the delete activity-logged the same way
    (event kind "unpin"). remote_url and/or toplevel_path identify the pin to remove — at least one must
    be given, 400 otherwise.

    Args:
        body (PinDeleteRequest): At least one of remote_url/toplevel_path is required (400 if
            neither is given) to identify the pin to delete.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Any | DeletePinResponse400 | DeletePinResponse404 | DeletePinResponse501]
    """

    kwargs = _get_kwargs(
        body=body,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    body: PinDeleteRequest,
) -> Any | DeletePinResponse400 | DeletePinResponse404 | DeletePinResponse501 | None:
    """Delete an explicit project→namespace pin

     Any caller may unpin — same authorization as putPin, with the delete activity-logged the same way
    (event kind "unpin"). remote_url and/or toplevel_path identify the pin to remove — at least one must
    be given, 400 otherwise.

    Args:
        body (PinDeleteRequest): At least one of remote_url/toplevel_path is required (400 if
            neither is given) to identify the pin to delete.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Any | DeletePinResponse400 | DeletePinResponse404 | DeletePinResponse501
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
        )
    ).parsed
