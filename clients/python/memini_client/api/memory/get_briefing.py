from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.briefing import Briefing
from ...models.get_briefing_children import GetBriefingChildren
from ...models.get_briefing_format import GetBriefingFormat
from ...models.get_briefing_response_400 import GetBriefingResponse400
from ...models.get_briefing_response_500 import GetBriefingResponse500
from ...models.get_briefing_scope import GetBriefingScope
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    per_section: int | Unset = UNSET,
    per_section_pinned: int | Unset = UNSET,
    per_section_facts: int | Unset = UNSET,
    per_section_procedures: int | Unset = UNSET,
    per_section_recent: int | Unset = UNSET,
    scope: GetBriefingScope | Unset = GetBriefingScope.FULL,
    namespaces: list[str] | Unset = UNSET,
    format_: GetBriefingFormat | Unset = GetBriefingFormat.DETAILED,
    children: GetBriefingChildren | Unset = GetBriefingChildren.FULL,
    max_tokens: int | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    params: dict[str, Any] = {}

    params["per_section"] = per_section

    params["per_section_pinned"] = per_section_pinned

    params["per_section_facts"] = per_section_facts

    params["per_section_procedures"] = per_section_procedures

    params["per_section_recent"] = per_section_recent

    json_scope: str | Unset = UNSET
    if not isinstance(scope, Unset):
        json_scope = scope.value

    params["scope"] = json_scope

    json_namespaces: list[str] | Unset = UNSET
    if not isinstance(namespaces, Unset):
        json_namespaces = namespaces

    params["namespaces"] = json_namespaces

    json_format_: str | Unset = UNSET
    if not isinstance(format_, Unset):
        json_format_ = format_.value

    params["format"] = json_format_

    json_children: str | Unset = UNSET
    if not isinstance(children, Unset):
        json_children = children.value

    params["children"] = json_children

    params["max_tokens"] = max_tokens

    params = {k: v for k, v in params.items() if v is not UNSET and v is not None}

    _kwargs: dict[str, Any] = {
        "method": "get",
        "url": "/v1/namespaces/briefing",
        "params": params,
    }

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Briefing | GetBriefingResponse400 | GetBriefingResponse500 | None:
    if response.status_code == 200:
        response_200 = Briefing.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = GetBriefingResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 500:
        response_500 = GetBriefingResponse500.from_dict(response.json())

        return response_500

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[Briefing | GetBriefingResponse400 | GetBriefingResponse500]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    per_section: int | Unset = UNSET,
    per_section_pinned: int | Unset = UNSET,
    per_section_facts: int | Unset = UNSET,
    per_section_procedures: int | Unset = UNSET,
    per_section_recent: int | Unset = UNSET,
    scope: GetBriefingScope | Unset = GetBriefingScope.FULL,
    namespaces: list[str] | Unset = UNSET,
    format_: GetBriefingFormat | Unset = GetBriefingFormat.DETAILED,
    children: GetBriefingChildren | Unset = GetBriefingChildren.FULL,
    max_tokens: int | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Briefing | GetBriefingResponse400 | GetBriefingResponse500]:
    """Layered session-start briefing for the request namespace

     A query-less summary for injecting context when a session opens: the most durable facts and
    procedures, recent episodic activity, and pinned memories. The namespace comes from the X-Memini-
    Namespace header. Backs the plugin's SessionStart hook.

    Args:
        per_section (int | Unset):
        per_section_pinned (int | Unset):
        per_section_facts (int | Unset):
        per_section_procedures (int | Unset):
        per_section_recent (int | Unset):
        scope (GetBriefingScope | Unset):  Default: GetBriefingScope.FULL.
        namespaces (list[str] | Unset):
        format_ (GetBriefingFormat | Unset):  Default: GetBriefingFormat.DETAILED.
        children (GetBriefingChildren | Unset):  Default: GetBriefingChildren.FULL.
        max_tokens (int | Unset):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Briefing | GetBriefingResponse400 | GetBriefingResponse500]
    """

    kwargs = _get_kwargs(
        per_section=per_section,
        per_section_pinned=per_section_pinned,
        per_section_facts=per_section_facts,
        per_section_procedures=per_section_procedures,
        per_section_recent=per_section_recent,
        scope=scope,
        namespaces=namespaces,
        format_=format_,
        children=children,
        max_tokens=max_tokens,
        x_memini_namespace=x_memini_namespace,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
    per_section: int | Unset = UNSET,
    per_section_pinned: int | Unset = UNSET,
    per_section_facts: int | Unset = UNSET,
    per_section_procedures: int | Unset = UNSET,
    per_section_recent: int | Unset = UNSET,
    scope: GetBriefingScope | Unset = GetBriefingScope.FULL,
    namespaces: list[str] | Unset = UNSET,
    format_: GetBriefingFormat | Unset = GetBriefingFormat.DETAILED,
    children: GetBriefingChildren | Unset = GetBriefingChildren.FULL,
    max_tokens: int | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> Briefing | GetBriefingResponse400 | GetBriefingResponse500 | None:
    """Layered session-start briefing for the request namespace

     A query-less summary for injecting context when a session opens: the most durable facts and
    procedures, recent episodic activity, and pinned memories. The namespace comes from the X-Memini-
    Namespace header. Backs the plugin's SessionStart hook.

    Args:
        per_section (int | Unset):
        per_section_pinned (int | Unset):
        per_section_facts (int | Unset):
        per_section_procedures (int | Unset):
        per_section_recent (int | Unset):
        scope (GetBriefingScope | Unset):  Default: GetBriefingScope.FULL.
        namespaces (list[str] | Unset):
        format_ (GetBriefingFormat | Unset):  Default: GetBriefingFormat.DETAILED.
        children (GetBriefingChildren | Unset):  Default: GetBriefingChildren.FULL.
        max_tokens (int | Unset):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Briefing | GetBriefingResponse400 | GetBriefingResponse500
    """

    return sync_detailed(
        client=client,
        per_section=per_section,
        per_section_pinned=per_section_pinned,
        per_section_facts=per_section_facts,
        per_section_procedures=per_section_procedures,
        per_section_recent=per_section_recent,
        scope=scope,
        namespaces=namespaces,
        format_=format_,
        children=children,
        max_tokens=max_tokens,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    per_section: int | Unset = UNSET,
    per_section_pinned: int | Unset = UNSET,
    per_section_facts: int | Unset = UNSET,
    per_section_procedures: int | Unset = UNSET,
    per_section_recent: int | Unset = UNSET,
    scope: GetBriefingScope | Unset = GetBriefingScope.FULL,
    namespaces: list[str] | Unset = UNSET,
    format_: GetBriefingFormat | Unset = GetBriefingFormat.DETAILED,
    children: GetBriefingChildren | Unset = GetBriefingChildren.FULL,
    max_tokens: int | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Briefing | GetBriefingResponse400 | GetBriefingResponse500]:
    """Layered session-start briefing for the request namespace

     A query-less summary for injecting context when a session opens: the most durable facts and
    procedures, recent episodic activity, and pinned memories. The namespace comes from the X-Memini-
    Namespace header. Backs the plugin's SessionStart hook.

    Args:
        per_section (int | Unset):
        per_section_pinned (int | Unset):
        per_section_facts (int | Unset):
        per_section_procedures (int | Unset):
        per_section_recent (int | Unset):
        scope (GetBriefingScope | Unset):  Default: GetBriefingScope.FULL.
        namespaces (list[str] | Unset):
        format_ (GetBriefingFormat | Unset):  Default: GetBriefingFormat.DETAILED.
        children (GetBriefingChildren | Unset):  Default: GetBriefingChildren.FULL.
        max_tokens (int | Unset):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Briefing | GetBriefingResponse400 | GetBriefingResponse500]
    """

    kwargs = _get_kwargs(
        per_section=per_section,
        per_section_pinned=per_section_pinned,
        per_section_facts=per_section_facts,
        per_section_procedures=per_section_procedures,
        per_section_recent=per_section_recent,
        scope=scope,
        namespaces=namespaces,
        format_=format_,
        children=children,
        max_tokens=max_tokens,
        x_memini_namespace=x_memini_namespace,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    per_section: int | Unset = UNSET,
    per_section_pinned: int | Unset = UNSET,
    per_section_facts: int | Unset = UNSET,
    per_section_procedures: int | Unset = UNSET,
    per_section_recent: int | Unset = UNSET,
    scope: GetBriefingScope | Unset = GetBriefingScope.FULL,
    namespaces: list[str] | Unset = UNSET,
    format_: GetBriefingFormat | Unset = GetBriefingFormat.DETAILED,
    children: GetBriefingChildren | Unset = GetBriefingChildren.FULL,
    max_tokens: int | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> Briefing | GetBriefingResponse400 | GetBriefingResponse500 | None:
    """Layered session-start briefing for the request namespace

     A query-less summary for injecting context when a session opens: the most durable facts and
    procedures, recent episodic activity, and pinned memories. The namespace comes from the X-Memini-
    Namespace header. Backs the plugin's SessionStart hook.

    Args:
        per_section (int | Unset):
        per_section_pinned (int | Unset):
        per_section_facts (int | Unset):
        per_section_procedures (int | Unset):
        per_section_recent (int | Unset):
        scope (GetBriefingScope | Unset):  Default: GetBriefingScope.FULL.
        namespaces (list[str] | Unset):
        format_ (GetBriefingFormat | Unset):  Default: GetBriefingFormat.DETAILED.
        children (GetBriefingChildren | Unset):  Default: GetBriefingChildren.FULL.
        max_tokens (int | Unset):
        x_memini_namespace (str | Unset):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Briefing | GetBriefingResponse400 | GetBriefingResponse500
    """

    return (
        await asyncio_detailed(
            client=client,
            per_section=per_section,
            per_section_pinned=per_section_pinned,
            per_section_facts=per_section_facts,
            per_section_procedures=per_section_procedures,
            per_section_recent=per_section_recent,
            scope=scope,
            namespaces=namespaces,
            format_=format_,
            children=children,
            max_tokens=max_tokens,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
