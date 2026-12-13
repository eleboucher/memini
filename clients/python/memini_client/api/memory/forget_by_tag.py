from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.delete_by_tag_response import DeleteByTagResponse
from ...models.forget_by_tag_response_400 import ForgetByTagResponse400
from ...models.forget_by_tag_response_401 import ForgetByTagResponse401
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    tag: str,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    params: dict[str, Any] = {}

    params["tag"] = tag

    params = {k: v for k, v in params.items() if v is not UNSET and v is not None}

    _kwargs: dict[str, Any] = {
        "method": "delete",
        "url": "/v1/memories",
        "params": params,
    }

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> DeleteByTagResponse | ForgetByTagResponse400 | ForgetByTagResponse401 | None:
    if response.status_code == 200:
        response_200 = DeleteByTagResponse.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = ForgetByTagResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 401:
        response_401 = ForgetByTagResponse401.from_dict(response.json())

        return response_401

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[DeleteByTagResponse | ForgetByTagResponse400 | ForgetByTagResponse401]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    tag: str,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[DeleteByTagResponse | ForgetByTagResponse400 | ForgetByTagResponse401]:
    """Delete every memory in the namespace carrying a tag

     Bulk-deletes all memories in the request's namespace that carry the given tag. Combined with the
    import provenance tag (import:<source>:<date>), this undoes a single bulk import in one call. The
    tag query parameter is required to avoid an accidental delete-everything.

    Args:
        tag (str):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[DeleteByTagResponse | ForgetByTagResponse400 | ForgetByTagResponse401]
    """

    kwargs = _get_kwargs(
        tag=tag,
        x_memini_namespace=x_memini_namespace,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
    tag: str,
    x_memini_namespace: str | Unset = UNSET,
) -> DeleteByTagResponse | ForgetByTagResponse400 | ForgetByTagResponse401 | None:
    """Delete every memory in the namespace carrying a tag

     Bulk-deletes all memories in the request's namespace that carry the given tag. Combined with the
    import provenance tag (import:<source>:<date>), this undoes a single bulk import in one call. The
    tag query parameter is required to avoid an accidental delete-everything.

    Args:
        tag (str):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        DeleteByTagResponse | ForgetByTagResponse400 | ForgetByTagResponse401
    """

    return sync_detailed(
        client=client,
        tag=tag,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    tag: str,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[DeleteByTagResponse | ForgetByTagResponse400 | ForgetByTagResponse401]:
    """Delete every memory in the namespace carrying a tag

     Bulk-deletes all memories in the request's namespace that carry the given tag. Combined with the
    import provenance tag (import:<source>:<date>), this undoes a single bulk import in one call. The
    tag query parameter is required to avoid an accidental delete-everything.

    Args:
        tag (str):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[DeleteByTagResponse | ForgetByTagResponse400 | ForgetByTagResponse401]
    """

    kwargs = _get_kwargs(
        tag=tag,
        x_memini_namespace=x_memini_namespace,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    tag: str,
    x_memini_namespace: str | Unset = UNSET,
) -> DeleteByTagResponse | ForgetByTagResponse400 | ForgetByTagResponse401 | None:
    """Delete every memory in the namespace carrying a tag

     Bulk-deletes all memories in the request's namespace that carry the given tag. Combined with the
    import provenance tag (import:<source>:<date>), this undoes a single bulk import in one call. The
    tag query parameter is required to avoid an accidental delete-everything.

    Args:
        tag (str):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        DeleteByTagResponse | ForgetByTagResponse400 | ForgetByTagResponse401
    """

    return (
        await asyncio_detailed(
            client=client,
            tag=tag,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
