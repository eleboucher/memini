from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.namespace_link import NamespaceLink
from ...models.put_link_body import PutLinkBody
from ...models.put_link_response_400 import PutLinkResponse400
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    body: PutLinkBody,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/links",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> NamespaceLink | PutLinkResponse400 | None:
    if response.status_code == 200:
        response_200 = NamespaceLink.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = PutLinkResponse400.from_dict(response.json())

        return response_400

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[NamespaceLink | PutLinkResponse400]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: PutLinkBody,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[NamespaceLink | PutLinkResponse400]:
    """Create or replace a namespace link (cross-namespace read edge)

     Adds a durable-tier read link from the request namespace (X-Memini-Namespace header, the src) to
    another namespace (dst): recall/briefing scoped to src additionally reads dst's durable
    (semantic/procedural) memories, same as an ancestor namespace. Idempotent — POSTing again with the
    same dst replaces its tiers/note. dst is normalized and rejected with 400 when empty, invalid, or
    equal to src (no self-links).

    Args:
        x_memini_namespace (str | Unset):
        body (PutLinkBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[NamespaceLink | PutLinkResponse400]
    """

    kwargs = _get_kwargs(
        body=body,
        x_memini_namespace=x_memini_namespace,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
    body: PutLinkBody,
    x_memini_namespace: str | Unset = UNSET,
) -> NamespaceLink | PutLinkResponse400 | None:
    """Create or replace a namespace link (cross-namespace read edge)

     Adds a durable-tier read link from the request namespace (X-Memini-Namespace header, the src) to
    another namespace (dst): recall/briefing scoped to src additionally reads dst's durable
    (semantic/procedural) memories, same as an ancestor namespace. Idempotent — POSTing again with the
    same dst replaces its tiers/note. dst is normalized and rejected with 400 when empty, invalid, or
    equal to src (no self-links).

    Args:
        x_memini_namespace (str | Unset):
        body (PutLinkBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        NamespaceLink | PutLinkResponse400
    """

    return sync_detailed(
        client=client,
        body=body,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: PutLinkBody,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[NamespaceLink | PutLinkResponse400]:
    """Create or replace a namespace link (cross-namespace read edge)

     Adds a durable-tier read link from the request namespace (X-Memini-Namespace header, the src) to
    another namespace (dst): recall/briefing scoped to src additionally reads dst's durable
    (semantic/procedural) memories, same as an ancestor namespace. Idempotent — POSTing again with the
    same dst replaces its tiers/note. dst is normalized and rejected with 400 when empty, invalid, or
    equal to src (no self-links).

    Args:
        x_memini_namespace (str | Unset):
        body (PutLinkBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[NamespaceLink | PutLinkResponse400]
    """

    kwargs = _get_kwargs(
        body=body,
        x_memini_namespace=x_memini_namespace,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    body: PutLinkBody,
    x_memini_namespace: str | Unset = UNSET,
) -> NamespaceLink | PutLinkResponse400 | None:
    """Create or replace a namespace link (cross-namespace read edge)

     Adds a durable-tier read link from the request namespace (X-Memini-Namespace header, the src) to
    another namespace (dst): recall/briefing scoped to src additionally reads dst's durable
    (semantic/procedural) memories, same as an ancestor namespace. Idempotent — POSTing again with the
    same dst replaces its tiers/note. dst is normalized and rejected with 400 when empty, invalid, or
    equal to src (no self-links).

    Args:
        x_memini_namespace (str | Unset):
        body (PutLinkBody):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        NamespaceLink | PutLinkResponse400
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
