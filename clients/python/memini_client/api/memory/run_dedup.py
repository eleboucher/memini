from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.dedup_report import DedupReport
from ...models.dedup_request import DedupRequest
from ...models.run_dedup_response_500 import RunDedupResponse500
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    body: DedupRequest | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/dedup",
    }

    if not isinstance(body, Unset):
        _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> DedupReport | RunDedupResponse500 | None:
    if response.status_code == 200:
        response_200 = DedupReport.from_dict(response.json())

        return response_200

    if response.status_code == 500:
        response_500 = RunDedupResponse500.from_dict(response.json())

        return response_500

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[DedupReport | RunDedupResponse500]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: DedupRequest | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[DedupReport | RunDedupResponse500]:
    """Collapse near-duplicate memories (vector cluster) — tombstone the lower-scored members of each
    cluster

     Clusters live memories by embedding similarity (cosine ≥
    `similarity`) and tombstones the lower-RetentionScore members of each
    cluster, pointing them at the cluster's representative. The action is
    reversible (SupersededBy → representative) and the duplicates remain in
    storage but are hidden from default search results. Dry-run reports the
    actions without committing them.

    Scoped to the request's namespace by default — the common case is
    cleaning up right after a large import into one namespace, where
    exports are typically full of restatements. Set `all_namespaces: true`
    to run the pass over every namespace instead.

    Args:
        x_memini_namespace (str | Unset):
        body (DedupRequest | Unset): Optional knobs for one dedup pass. The zero value uses the
            production
            defaults (similarity 0.85, cluster size ≥ 2, all tiers, 20 neighbours
            per anchor, dry_run false), scoped to the request's namespace.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[DedupReport | RunDedupResponse500]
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
    body: DedupRequest | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> DedupReport | RunDedupResponse500 | None:
    """Collapse near-duplicate memories (vector cluster) — tombstone the lower-scored members of each
    cluster

     Clusters live memories by embedding similarity (cosine ≥
    `similarity`) and tombstones the lower-RetentionScore members of each
    cluster, pointing them at the cluster's representative. The action is
    reversible (SupersededBy → representative) and the duplicates remain in
    storage but are hidden from default search results. Dry-run reports the
    actions without committing them.

    Scoped to the request's namespace by default — the common case is
    cleaning up right after a large import into one namespace, where
    exports are typically full of restatements. Set `all_namespaces: true`
    to run the pass over every namespace instead.

    Args:
        x_memini_namespace (str | Unset):
        body (DedupRequest | Unset): Optional knobs for one dedup pass. The zero value uses the
            production
            defaults (similarity 0.85, cluster size ≥ 2, all tiers, 20 neighbours
            per anchor, dry_run false), scoped to the request's namespace.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        DedupReport | RunDedupResponse500
    """

    return sync_detailed(
        client=client,
        body=body,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: DedupRequest | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[DedupReport | RunDedupResponse500]:
    """Collapse near-duplicate memories (vector cluster) — tombstone the lower-scored members of each
    cluster

     Clusters live memories by embedding similarity (cosine ≥
    `similarity`) and tombstones the lower-RetentionScore members of each
    cluster, pointing them at the cluster's representative. The action is
    reversible (SupersededBy → representative) and the duplicates remain in
    storage but are hidden from default search results. Dry-run reports the
    actions without committing them.

    Scoped to the request's namespace by default — the common case is
    cleaning up right after a large import into one namespace, where
    exports are typically full of restatements. Set `all_namespaces: true`
    to run the pass over every namespace instead.

    Args:
        x_memini_namespace (str | Unset):
        body (DedupRequest | Unset): Optional knobs for one dedup pass. The zero value uses the
            production
            defaults (similarity 0.85, cluster size ≥ 2, all tiers, 20 neighbours
            per anchor, dry_run false), scoped to the request's namespace.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[DedupReport | RunDedupResponse500]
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
    body: DedupRequest | Unset = UNSET,
    x_memini_namespace: str | Unset = UNSET,
) -> DedupReport | RunDedupResponse500 | None:
    """Collapse near-duplicate memories (vector cluster) — tombstone the lower-scored members of each
    cluster

     Clusters live memories by embedding similarity (cosine ≥
    `similarity`) and tombstones the lower-RetentionScore members of each
    cluster, pointing them at the cluster's representative. The action is
    reversible (SupersededBy → representative) and the duplicates remain in
    storage but are hidden from default search results. Dry-run reports the
    actions without committing them.

    Scoped to the request's namespace by default — the common case is
    cleaning up right after a large import into one namespace, where
    exports are typically full of restatements. Set `all_namespaces: true`
    to run the pass over every namespace instead.

    Args:
        x_memini_namespace (str | Unset):
        body (DedupRequest | Unset): Optional knobs for one dedup pass. The zero value uses the
            production
            defaults (similarity 0.85, cluster size ≥ 2, all tiers, 20 neighbours
            per anchor, dry_run false), scoped to the request's namespace.

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        DedupReport | RunDedupResponse500
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
