from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.list_pins_response_501 import ListPinsResponse501
from ...models.pin_list_response import PinListResponse
from ...types import Response


def _get_kwargs() -> dict[str, Any]:

    _kwargs: dict[str, Any] = {
        "method": "get",
        "url": "/v1/pins",
    }

    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> ListPinsResponse501 | PinListResponse | None:
    if response.status_code == 200:
        response_200 = PinListResponse.from_dict(response.json())

        return response_200

    if response.status_code == 501:
        response_501 = ListPinsResponse501.from_dict(response.json())

        return response_501

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[ListPinsResponse501 | PinListResponse]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
) -> Response[ListPinsResponse501 | PinListResponse]:
    """List explicit project→namespace pins

     Open to every credential class: pins are machine-wide derivation state, not scoped to one namespace,
    and any caller's handshake already reveals whichever pin matches its project facts.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ListPinsResponse501 | PinListResponse]
    """

    kwargs = _get_kwargs()

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
) -> ListPinsResponse501 | PinListResponse | None:
    """List explicit project→namespace pins

     Open to every credential class: pins are machine-wide derivation state, not scoped to one namespace,
    and any caller's handshake already reveals whichever pin matches its project facts.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ListPinsResponse501 | PinListResponse
    """

    return sync_detailed(
        client=client,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
) -> Response[ListPinsResponse501 | PinListResponse]:
    """List explicit project→namespace pins

     Open to every credential class: pins are machine-wide derivation state, not scoped to one namespace,
    and any caller's handshake already reveals whichever pin matches its project facts.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ListPinsResponse501 | PinListResponse]
    """

    kwargs = _get_kwargs()

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
) -> ListPinsResponse501 | PinListResponse | None:
    """List explicit project→namespace pins

     Open to every credential class: pins are machine-wide derivation state, not scoped to one namespace,
    and any caller's handshake already reveals whichever pin matches its project facts.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ListPinsResponse501 | PinListResponse
    """

    return (
        await asyncio_detailed(
            client=client,
        )
    ).parsed
