import datetime
from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.level import Level
from ...models.list_memories_order import ListMemoriesOrder
from ...models.list_memories_response_400 import ListMemoriesResponse400
from ...models.list_memories_sort import ListMemoriesSort
from ...models.list_response import ListResponse
from ...models.tier import Tier
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    tier: list[Tier] | Unset = UNSET,
    level: list[Level] | Unset = UNSET,
    tag: list[str] | Unset = UNSET,
    meta: list[str] | Unset = UNSET,
    include_expired: bool | Unset = False,
    include_superseded: bool | Unset = False,
    limit: int | Unset = UNSET,
    all_namespaces: bool | Unset = False,
    namespace: list[str] | Unset = UNSET,
    memory_type: list[str] | Unset = UNSET,
    created_after: datetime.datetime | Unset = UNSET,
    accessed_after: datetime.datetime | Unset = UNSET,
    sort: ListMemoriesSort | Unset = ListMemoriesSort.CREATED_AT,
    order: ListMemoriesOrder | Unset = ListMemoriesOrder.DESC,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    params: dict[str, Any] = {}

    json_tier: list[str] | Unset = UNSET
    if not isinstance(tier, Unset):
        json_tier = []
        for tier_item_data in tier:
            tier_item = tier_item_data.value
            json_tier.append(tier_item)

    params["tier"] = json_tier

    json_level: list[str] | Unset = UNSET
    if not isinstance(level, Unset):
        json_level = []
        for level_item_data in level:
            level_item = level_item_data.value
            json_level.append(level_item)

    params["level"] = json_level

    json_tag: list[str] | Unset = UNSET
    if not isinstance(tag, Unset):
        json_tag = tag

    params["tag"] = json_tag

    json_meta: list[str] | Unset = UNSET
    if not isinstance(meta, Unset):
        json_meta = meta

    params["meta"] = json_meta

    params["include_expired"] = include_expired

    params["include_superseded"] = include_superseded

    params["limit"] = limit

    params["all_namespaces"] = all_namespaces

    json_namespace: list[str] | Unset = UNSET
    if not isinstance(namespace, Unset):
        json_namespace = namespace

    params["namespace"] = json_namespace

    json_memory_type: list[str] | Unset = UNSET
    if not isinstance(memory_type, Unset):
        json_memory_type = memory_type

    params["memory_type"] = json_memory_type

    json_created_after: str | Unset = UNSET
    if not isinstance(created_after, Unset):
        json_created_after = created_after.isoformat()
    params["created_after"] = json_created_after

    json_accessed_after: str | Unset = UNSET
    if not isinstance(accessed_after, Unset):
        json_accessed_after = accessed_after.isoformat()
    params["accessed_after"] = json_accessed_after

    json_sort: str | Unset = UNSET
    if not isinstance(sort, Unset):
        json_sort = sort.value

    params["sort"] = json_sort

    json_order: str | Unset = UNSET
    if not isinstance(order, Unset):
        json_order = order.value

    params["order"] = json_order

    params = {k: v for k, v in params.items() if v is not UNSET and v is not None}

    _kwargs: dict[str, Any] = {
        "method": "get",
        "url": "/v1/memories",
        "params": params,
    }

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> ListMemoriesResponse400 | ListResponse | None:
    if response.status_code == 200:
        response_200 = ListResponse.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = ListMemoriesResponse400.from_dict(response.json())

        return response_400

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[ListMemoriesResponse400 | ListResponse]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    tier: list[Tier] | Unset = UNSET,
    level: list[Level] | Unset = UNSET,
    tag: list[str] | Unset = UNSET,
    meta: list[str] | Unset = UNSET,
    include_expired: bool | Unset = False,
    include_superseded: bool | Unset = False,
    limit: int | Unset = UNSET,
    all_namespaces: bool | Unset = False,
    namespace: list[str] | Unset = UNSET,
    memory_type: list[str] | Unset = UNSET,
    created_after: datetime.datetime | Unset = UNSET,
    accessed_after: datetime.datetime | Unset = UNSET,
    sort: ListMemoriesSort | Unset = ListMemoriesSort.CREATED_AT,
    order: ListMemoriesOrder | Unset = ListMemoriesOrder.DESC,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[ListMemoriesResponse400 | ListResponse]:
    """List memories in a namespace (backs the admin UI browser)

    Args:
        tier (list[Tier] | Unset):
        level (list[Level] | Unset):
        tag (list[str] | Unset):
        meta (list[str] | Unset):
        include_expired (bool | Unset):  Default: False.
        include_superseded (bool | Unset):  Default: False.
        limit (int | Unset):
        all_namespaces (bool | Unset):  Default: False.
        namespace (list[str] | Unset):
        memory_type (list[str] | Unset):
        created_after (datetime.datetime | Unset):
        accessed_after (datetime.datetime | Unset):
        sort (ListMemoriesSort | Unset):  Default: ListMemoriesSort.CREATED_AT.
        order (ListMemoriesOrder | Unset):  Default: ListMemoriesOrder.DESC.
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ListMemoriesResponse400 | ListResponse]
    """

    kwargs = _get_kwargs(
        tier=tier,
        level=level,
        tag=tag,
        meta=meta,
        include_expired=include_expired,
        include_superseded=include_superseded,
        limit=limit,
        all_namespaces=all_namespaces,
        namespace=namespace,
        memory_type=memory_type,
        created_after=created_after,
        accessed_after=accessed_after,
        sort=sort,
        order=order,
        x_memini_namespace=x_memini_namespace,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
    tier: list[Tier] | Unset = UNSET,
    level: list[Level] | Unset = UNSET,
    tag: list[str] | Unset = UNSET,
    meta: list[str] | Unset = UNSET,
    include_expired: bool | Unset = False,
    include_superseded: bool | Unset = False,
    limit: int | Unset = UNSET,
    all_namespaces: bool | Unset = False,
    namespace: list[str] | Unset = UNSET,
    memory_type: list[str] | Unset = UNSET,
    created_after: datetime.datetime | Unset = UNSET,
    accessed_after: datetime.datetime | Unset = UNSET,
    sort: ListMemoriesSort | Unset = ListMemoriesSort.CREATED_AT,
    order: ListMemoriesOrder | Unset = ListMemoriesOrder.DESC,
    x_memini_namespace: str | Unset = UNSET,
) -> ListMemoriesResponse400 | ListResponse | None:
    """List memories in a namespace (backs the admin UI browser)

    Args:
        tier (list[Tier] | Unset):
        level (list[Level] | Unset):
        tag (list[str] | Unset):
        meta (list[str] | Unset):
        include_expired (bool | Unset):  Default: False.
        include_superseded (bool | Unset):  Default: False.
        limit (int | Unset):
        all_namespaces (bool | Unset):  Default: False.
        namespace (list[str] | Unset):
        memory_type (list[str] | Unset):
        created_after (datetime.datetime | Unset):
        accessed_after (datetime.datetime | Unset):
        sort (ListMemoriesSort | Unset):  Default: ListMemoriesSort.CREATED_AT.
        order (ListMemoriesOrder | Unset):  Default: ListMemoriesOrder.DESC.
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ListMemoriesResponse400 | ListResponse
    """

    return sync_detailed(
        client=client,
        tier=tier,
        level=level,
        tag=tag,
        meta=meta,
        include_expired=include_expired,
        include_superseded=include_superseded,
        limit=limit,
        all_namespaces=all_namespaces,
        namespace=namespace,
        memory_type=memory_type,
        created_after=created_after,
        accessed_after=accessed_after,
        sort=sort,
        order=order,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    tier: list[Tier] | Unset = UNSET,
    level: list[Level] | Unset = UNSET,
    tag: list[str] | Unset = UNSET,
    meta: list[str] | Unset = UNSET,
    include_expired: bool | Unset = False,
    include_superseded: bool | Unset = False,
    limit: int | Unset = UNSET,
    all_namespaces: bool | Unset = False,
    namespace: list[str] | Unset = UNSET,
    memory_type: list[str] | Unset = UNSET,
    created_after: datetime.datetime | Unset = UNSET,
    accessed_after: datetime.datetime | Unset = UNSET,
    sort: ListMemoriesSort | Unset = ListMemoriesSort.CREATED_AT,
    order: ListMemoriesOrder | Unset = ListMemoriesOrder.DESC,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[ListMemoriesResponse400 | ListResponse]:
    """List memories in a namespace (backs the admin UI browser)

    Args:
        tier (list[Tier] | Unset):
        level (list[Level] | Unset):
        tag (list[str] | Unset):
        meta (list[str] | Unset):
        include_expired (bool | Unset):  Default: False.
        include_superseded (bool | Unset):  Default: False.
        limit (int | Unset):
        all_namespaces (bool | Unset):  Default: False.
        namespace (list[str] | Unset):
        memory_type (list[str] | Unset):
        created_after (datetime.datetime | Unset):
        accessed_after (datetime.datetime | Unset):
        sort (ListMemoriesSort | Unset):  Default: ListMemoriesSort.CREATED_AT.
        order (ListMemoriesOrder | Unset):  Default: ListMemoriesOrder.DESC.
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ListMemoriesResponse400 | ListResponse]
    """

    kwargs = _get_kwargs(
        tier=tier,
        level=level,
        tag=tag,
        meta=meta,
        include_expired=include_expired,
        include_superseded=include_superseded,
        limit=limit,
        all_namespaces=all_namespaces,
        namespace=namespace,
        memory_type=memory_type,
        created_after=created_after,
        accessed_after=accessed_after,
        sort=sort,
        order=order,
        x_memini_namespace=x_memini_namespace,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    tier: list[Tier] | Unset = UNSET,
    level: list[Level] | Unset = UNSET,
    tag: list[str] | Unset = UNSET,
    meta: list[str] | Unset = UNSET,
    include_expired: bool | Unset = False,
    include_superseded: bool | Unset = False,
    limit: int | Unset = UNSET,
    all_namespaces: bool | Unset = False,
    namespace: list[str] | Unset = UNSET,
    memory_type: list[str] | Unset = UNSET,
    created_after: datetime.datetime | Unset = UNSET,
    accessed_after: datetime.datetime | Unset = UNSET,
    sort: ListMemoriesSort | Unset = ListMemoriesSort.CREATED_AT,
    order: ListMemoriesOrder | Unset = ListMemoriesOrder.DESC,
    x_memini_namespace: str | Unset = UNSET,
) -> ListMemoriesResponse400 | ListResponse | None:
    """List memories in a namespace (backs the admin UI browser)

    Args:
        tier (list[Tier] | Unset):
        level (list[Level] | Unset):
        tag (list[str] | Unset):
        meta (list[str] | Unset):
        include_expired (bool | Unset):  Default: False.
        include_superseded (bool | Unset):  Default: False.
        limit (int | Unset):
        all_namespaces (bool | Unset):  Default: False.
        namespace (list[str] | Unset):
        memory_type (list[str] | Unset):
        created_after (datetime.datetime | Unset):
        accessed_after (datetime.datetime | Unset):
        sort (ListMemoriesSort | Unset):  Default: ListMemoriesSort.CREATED_AT.
        order (ListMemoriesOrder | Unset):  Default: ListMemoriesOrder.DESC.
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ListMemoriesResponse400 | ListResponse
    """

    return (
        await asyncio_detailed(
            client=client,
            tier=tier,
            level=level,
            tag=tag,
            meta=meta,
            include_expired=include_expired,
            include_superseded=include_superseded,
            limit=limit,
            all_namespaces=all_namespaces,
            namespace=namespace,
            memory_type=memory_type,
            created_after=created_after,
            accessed_after=accessed_after,
            sort=sort,
            order=order,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
