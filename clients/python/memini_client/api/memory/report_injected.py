from http import HTTPStatus
from typing import Any, cast

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.injected_report import InjectedReport
from ...models.report_injected_response_400 import ReportInjectedResponse400
from ...models.report_injected_response_401 import ReportInjectedResponse401
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    body: InjectedReport,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/activity/injected",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Any | ReportInjectedResponse400 | ReportInjectedResponse401 | None:
    if response.status_code == 204:
        response_204 = cast(Any, None)
        return response_204

    if response.status_code == 400:
        response_400 = ReportInjectedResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 401:
        response_401 = ReportInjectedResponse401.from_dict(response.json())

        return response_401

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[Any | ReportInjectedResponse400 | ReportInjectedResponse401]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: InjectedReport,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Any | ReportInjectedResponse400 | ReportInjectedResponse401]:
    """Report what a client hook actually injected vs suppressed

     The injection-telemetry beacon: after the server serves memories (a recall or a session briefing),
    the reporting hook says which of them actually reached model context and what its local gates held
    back (seen/cooldown/budget/unchanged/score), so the activity feed and the server metrics reflect
    injected reality rather than pre-suppression serves. Recorded as a single "inject" activity event
    whose memory refs are the injected ids; a nearby recall event's memories are then annotated with the
    injected flag (see ActivityMemory.injected). Best-effort by design: unknown memory ids are accepted
    verbatim (never a 404), and namespace comes from the X-Memini-Namespace header exactly like the
    other activity routes. No-op (still 204) when the storage backend has no activity log — metrics
    still count.

    Args:
        x_memini_namespace (str | Unset):
        body (InjectedReport): One injection-telemetry beacon (POST /v1/activity/injected): what a
            hook actually injected into model context and what its local gates suppressed, reported
            after the serve. Memory ids are taken on faith — an unknown id is recorded as-is, never
            rejected.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Any | ReportInjectedResponse400 | ReportInjectedResponse401]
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
    body: InjectedReport,
    x_memini_namespace: str | Unset = UNSET,
) -> Any | ReportInjectedResponse400 | ReportInjectedResponse401 | None:
    """Report what a client hook actually injected vs suppressed

     The injection-telemetry beacon: after the server serves memories (a recall or a session briefing),
    the reporting hook says which of them actually reached model context and what its local gates held
    back (seen/cooldown/budget/unchanged/score), so the activity feed and the server metrics reflect
    injected reality rather than pre-suppression serves. Recorded as a single "inject" activity event
    whose memory refs are the injected ids; a nearby recall event's memories are then annotated with the
    injected flag (see ActivityMemory.injected). Best-effort by design: unknown memory ids are accepted
    verbatim (never a 404), and namespace comes from the X-Memini-Namespace header exactly like the
    other activity routes. No-op (still 204) when the storage backend has no activity log — metrics
    still count.

    Args:
        x_memini_namespace (str | Unset):
        body (InjectedReport): One injection-telemetry beacon (POST /v1/activity/injected): what a
            hook actually injected into model context and what its local gates suppressed, reported
            after the serve. Memory ids are taken on faith — an unknown id is recorded as-is, never
            rejected.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Any | ReportInjectedResponse400 | ReportInjectedResponse401
    """

    return sync_detailed(
        client=client,
        body=body,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: InjectedReport,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[Any | ReportInjectedResponse400 | ReportInjectedResponse401]:
    """Report what a client hook actually injected vs suppressed

     The injection-telemetry beacon: after the server serves memories (a recall or a session briefing),
    the reporting hook says which of them actually reached model context and what its local gates held
    back (seen/cooldown/budget/unchanged/score), so the activity feed and the server metrics reflect
    injected reality rather than pre-suppression serves. Recorded as a single "inject" activity event
    whose memory refs are the injected ids; a nearby recall event's memories are then annotated with the
    injected flag (see ActivityMemory.injected). Best-effort by design: unknown memory ids are accepted
    verbatim (never a 404), and namespace comes from the X-Memini-Namespace header exactly like the
    other activity routes. No-op (still 204) when the storage backend has no activity log — metrics
    still count.

    Args:
        x_memini_namespace (str | Unset):
        body (InjectedReport): One injection-telemetry beacon (POST /v1/activity/injected): what a
            hook actually injected into model context and what its local gates suppressed, reported
            after the serve. Memory ids are taken on faith — an unknown id is recorded as-is, never
            rejected.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[Any | ReportInjectedResponse400 | ReportInjectedResponse401]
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
    body: InjectedReport,
    x_memini_namespace: str | Unset = UNSET,
) -> Any | ReportInjectedResponse400 | ReportInjectedResponse401 | None:
    """Report what a client hook actually injected vs suppressed

     The injection-telemetry beacon: after the server serves memories (a recall or a session briefing),
    the reporting hook says which of them actually reached model context and what its local gates held
    back (seen/cooldown/budget/unchanged/score), so the activity feed and the server metrics reflect
    injected reality rather than pre-suppression serves. Recorded as a single "inject" activity event
    whose memory refs are the injected ids; a nearby recall event's memories are then annotated with the
    injected flag (see ActivityMemory.injected). Best-effort by design: unknown memory ids are accepted
    verbatim (never a 404), and namespace comes from the X-Memini-Namespace header exactly like the
    other activity routes. No-op (still 204) when the storage backend has no activity log — metrics
    still count.

    Args:
        x_memini_namespace (str | Unset):
        body (InjectedReport): One injection-telemetry beacon (POST /v1/activity/injected): what a
            hook actually injected into model context and what its local gates suppressed, reported
            after the serve. Memory ids are taken on faith — an unknown id is recorded as-is, never
            rejected.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Any | ReportInjectedResponse400 | ReportInjectedResponse401
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
