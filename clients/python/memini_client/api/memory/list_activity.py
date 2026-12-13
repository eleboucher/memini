import datetime
from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.activity_response import ActivityResponse
from ...models.event_kind import EventKind
from ...models.list_activity_response_400 import ListActivityResponse400
from ...models.list_activity_response_401 import ListActivityResponse401
from ...models.list_activity_response_501 import ListActivityResponse501
from ...models.tier import Tier
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    kind: list[EventKind] | Unset = UNSET,
    tier: list[Tier] | Unset = UNSET,
    q: str | Unset = UNSET,
    actor: str | Unset = UNSET,
    since: datetime.datetime | Unset = UNSET,
    namespace: list[str] | Unset = UNSET,
    limit: int | Unset = UNSET,
    before: str | Unset = UNSET,
    all_namespaces: bool | Unset = False,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    params: dict[str, Any] = {}

    json_kind: list[str] | Unset = UNSET
    if not isinstance(kind, Unset):
        json_kind = []
        for kind_item_data in kind:
            kind_item = kind_item_data.value
            json_kind.append(kind_item)

    params["kind"] = json_kind

    json_tier: list[str] | Unset = UNSET
    if not isinstance(tier, Unset):
        json_tier = []
        for tier_item_data in tier:
            tier_item = tier_item_data.value
            json_tier.append(tier_item)

    params["tier"] = json_tier

    params["q"] = q

    params["actor"] = actor

    json_since: str | Unset = UNSET
    if not isinstance(since, Unset):
        json_since = since.isoformat()
    params["since"] = json_since

    json_namespace: list[str] | Unset = UNSET
    if not isinstance(namespace, Unset):
        json_namespace = namespace

    params["namespace"] = json_namespace

    params["limit"] = limit

    params["before"] = before

    params["all_namespaces"] = all_namespaces

    params = {k: v for k, v in params.items() if v is not UNSET and v is not None}

    _kwargs: dict[str, Any] = {
        "method": "get",
        "url": "/v1/activity",
        "params": params,
    }

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> ActivityResponse | ListActivityResponse400 | ListActivityResponse401 | ListActivityResponse501 | None:
    if response.status_code == 200:
        response_200 = ActivityResponse.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = ListActivityResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 401:
        response_401 = ListActivityResponse401.from_dict(response.json())

        return response_401

    if response.status_code == 501:
        response_501 = ListActivityResponse501.from_dict(response.json())

        return response_501

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[ActivityResponse | ListActivityResponse400 | ListActivityResponse401 | ListActivityResponse501]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    kind: list[EventKind] | Unset = UNSET,
    tier: list[Tier] | Unset = UNSET,
    q: str | Unset = UNSET,
    actor: str | Unset = UNSET,
    since: datetime.datetime | Unset = UNSET,
    namespace: list[str] | Unset = UNSET,
    limit: int | Unset = UNSET,
    before: str | Unset = UNSET,
    all_namespaces: bool | Unset = False,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[ActivityResponse | ListActivityResponse400 | ListActivityResponse401 | ListActivityResponse501]:
    """Recent memory activity — what was served or written, and why

     The activity log: reads (recall, get, session briefing) and writes (remember, update, forget,
    supersede), newest first. A recall event carries the query that ran and, for each memory it served,
    the rank and composite score it was served at — the "why" that per-memory access counters cannot
    reconstruct. Events are grouped by operation, so one recall serving five memories is one event with
    five memories.
    Returns 501 against a storage backend with no activity log.

    Args:
        kind (list[EventKind] | Unset):
        tier (list[Tier] | Unset):
        q (str | Unset):
        actor (str | Unset):
        since (datetime.datetime | Unset):
        namespace (list[str] | Unset):
        limit (int | Unset):
        before (str | Unset):
        all_namespaces (bool | Unset):  Default: False.
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ActivityResponse | ListActivityResponse400 | ListActivityResponse401 | ListActivityResponse501]
    """

    kwargs = _get_kwargs(
        kind=kind,
        tier=tier,
        q=q,
        actor=actor,
        since=since,
        namespace=namespace,
        limit=limit,
        before=before,
        all_namespaces=all_namespaces,
        x_memini_namespace=x_memini_namespace,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
    kind: list[EventKind] | Unset = UNSET,
    tier: list[Tier] | Unset = UNSET,
    q: str | Unset = UNSET,
    actor: str | Unset = UNSET,
    since: datetime.datetime | Unset = UNSET,
    namespace: list[str] | Unset = UNSET,
    limit: int | Unset = UNSET,
    before: str | Unset = UNSET,
    all_namespaces: bool | Unset = False,
    x_memini_namespace: str | Unset = UNSET,
) -> ActivityResponse | ListActivityResponse400 | ListActivityResponse401 | ListActivityResponse501 | None:
    """Recent memory activity — what was served or written, and why

     The activity log: reads (recall, get, session briefing) and writes (remember, update, forget,
    supersede), newest first. A recall event carries the query that ran and, for each memory it served,
    the rank and composite score it was served at — the "why" that per-memory access counters cannot
    reconstruct. Events are grouped by operation, so one recall serving five memories is one event with
    five memories.
    Returns 501 against a storage backend with no activity log.

    Args:
        kind (list[EventKind] | Unset):
        tier (list[Tier] | Unset):
        q (str | Unset):
        actor (str | Unset):
        since (datetime.datetime | Unset):
        namespace (list[str] | Unset):
        limit (int | Unset):
        before (str | Unset):
        all_namespaces (bool | Unset):  Default: False.
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ActivityResponse | ListActivityResponse400 | ListActivityResponse401 | ListActivityResponse501
    """

    return sync_detailed(
        client=client,
        kind=kind,
        tier=tier,
        q=q,
        actor=actor,
        since=since,
        namespace=namespace,
        limit=limit,
        before=before,
        all_namespaces=all_namespaces,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    kind: list[EventKind] | Unset = UNSET,
    tier: list[Tier] | Unset = UNSET,
    q: str | Unset = UNSET,
    actor: str | Unset = UNSET,
    since: datetime.datetime | Unset = UNSET,
    namespace: list[str] | Unset = UNSET,
    limit: int | Unset = UNSET,
    before: str | Unset = UNSET,
    all_namespaces: bool | Unset = False,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[ActivityResponse | ListActivityResponse400 | ListActivityResponse401 | ListActivityResponse501]:
    """Recent memory activity — what was served or written, and why

     The activity log: reads (recall, get, session briefing) and writes (remember, update, forget,
    supersede), newest first. A recall event carries the query that ran and, for each memory it served,
    the rank and composite score it was served at — the "why" that per-memory access counters cannot
    reconstruct. Events are grouped by operation, so one recall serving five memories is one event with
    five memories.
    Returns 501 against a storage backend with no activity log.

    Args:
        kind (list[EventKind] | Unset):
        tier (list[Tier] | Unset):
        q (str | Unset):
        actor (str | Unset):
        since (datetime.datetime | Unset):
        namespace (list[str] | Unset):
        limit (int | Unset):
        before (str | Unset):
        all_namespaces (bool | Unset):  Default: False.
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[ActivityResponse | ListActivityResponse400 | ListActivityResponse401 | ListActivityResponse501]
    """

    kwargs = _get_kwargs(
        kind=kind,
        tier=tier,
        q=q,
        actor=actor,
        since=since,
        namespace=namespace,
        limit=limit,
        before=before,
        all_namespaces=all_namespaces,
        x_memini_namespace=x_memini_namespace,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    kind: list[EventKind] | Unset = UNSET,
    tier: list[Tier] | Unset = UNSET,
    q: str | Unset = UNSET,
    actor: str | Unset = UNSET,
    since: datetime.datetime | Unset = UNSET,
    namespace: list[str] | Unset = UNSET,
    limit: int | Unset = UNSET,
    before: str | Unset = UNSET,
    all_namespaces: bool | Unset = False,
    x_memini_namespace: str | Unset = UNSET,
) -> ActivityResponse | ListActivityResponse400 | ListActivityResponse401 | ListActivityResponse501 | None:
    """Recent memory activity — what was served or written, and why

     The activity log: reads (recall, get, session briefing) and writes (remember, update, forget,
    supersede), newest first. A recall event carries the query that ran and, for each memory it served,
    the rank and composite score it was served at — the "why" that per-memory access counters cannot
    reconstruct. Events are grouped by operation, so one recall serving five memories is one event with
    five memories.
    Returns 501 against a storage backend with no activity log.

    Args:
        kind (list[EventKind] | Unset):
        tier (list[Tier] | Unset):
        q (str | Unset):
        actor (str | Unset):
        since (datetime.datetime | Unset):
        namespace (list[str] | Unset):
        limit (int | Unset):
        before (str | Unset):
        all_namespaces (bool | Unset):  Default: False.
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        ActivityResponse | ListActivityResponse400 | ListActivityResponse401 | ListActivityResponse501
    """

    return (
        await asyncio_detailed(
            client=client,
            kind=kind,
            tier=tier,
            q=q,
            actor=actor,
            since=since,
            namespace=namespace,
            limit=limit,
            before=before,
            all_namespaces=all_namespaces,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
