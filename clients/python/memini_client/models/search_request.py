from __future__ import annotations

import datetime
from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.level import Level
from ..models.search_request_response_format import SearchRequestResponseFormat
from ..models.search_request_scope import SearchRequestScope
from ..models.tier import Tier
from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.search_request_exclude_metadata import SearchRequestExcludeMetadata
    from ..models.search_request_metadata import SearchRequestMetadata


T = TypeVar("T", bound="SearchRequest")


@_attrs_define
class SearchRequest:
    """
    Attributes:
        query (str):
        reinforce (bool | Unset): Whether returned memories count as used. Set false for automatic context injection:
            results are still logged, but access counts, access timestamps, confidence, and expiry are unchanged. Omitted or
            true preserves reinforcement for explicit recalls.
             Default: True.
        source (str | Unset): Why this recall ran — which integration or code path asked for it. Recorded verbatim on
            the activity event (the "why" the feed shows). Documented vocabulary: "pretool", "session_start", "mcp", "ui",
            "api", "answer", "doctor". NOT enum-validated server-side, so an unknown value from a fail-soft client is logged
            rather than rejected. Absent defaults to "api".
        tiers (list[Tier] | Unset):
        levels (list[Level] | Unset):
        tags (list[str] | Unset): A memory must carry every listed tag (AND).
        metadata (SearchRequestMetadata | Unset): A memory's top-level metadata must contain every listed key=value pair
            (AND).
        exclude_metadata (SearchRequestExcludeMetadata | Unset): Drop memories whose top-level metadata carries any of
            these key=value pairs (the inverse of metadata). Lets a caller keep its own just-written memories out of recall
            — e.g. excluding the current session's captured turns so they are not echoed back as memory.
        exclude_ids (list[str] | Unset): Drop memories with these ids, applied before ranking and the limit so an
            excluded hit never consumes a result slot. Lets a long-lived client keep memories it has already injected out of
            recall and still receive the next-best fresh hits, instead of filtering client-side after the top-limit slots
            are spent.
        include_handoffs (bool | Unset): When true, stored session handoffs are eligible for this search. Default
            (false) excludes them: a handoff is a 100-300 line prompt that shares surface with almost any query about the
            project, so leaving it in the corpus crowds real facts out of the top results. Handoffs are reached
            deliberately, through the briefing pointer and GET /v1/memories/{id}. Opt in only to search across handoffs.
             Default: False.
        include_fresh_turns (bool | Unset): When true, disable the server-side temporal echo guard for this call: just-
            captured episodic turn captures (metadata.format="turn" younger than the server's window, default 5m) are NOT
            dropped. Default (false) drops them — a just-captured turn is live context, not long-term memory, and echoing it
            back makes the agent parrot itself. Opt in only when you genuinely need fresh turns.
             Default: False.
        query_rewrite (bool | Unset): When true and an LLM is configured, rewrite the query into 2-3 diverse variants
            before recall and fuse results via RRF. Cheapest read-path LLM lever; opt-in per call.
             Default: False.
        limit (int | Unset):  Default: 10.
        include_expired (bool | Unset):  Default: False.
        include_superseded (bool | Unset):  Default: False.
        scope (SearchRequestScope | Unset): "full" (default) searches the request namespace plus its ancestor/home/link
            cascade; "project" searches only the request namespace (no cascade); "everywhere" is "full" plus the request
            namespace's subtree, for the multi-agent read-shared-plus-private pattern. "exact" and "subtree" are deprecated
            aliases kept for back-compat: "exact" behaves as "project" (its original, pre-cascade meaning — the request
            namespace only) and "subtree" behaves as "everywhere". Any other value is rejected with 400.
             Default: SearchRequestScope.FULL.
        namespaces (list[str] | Unset): Search exactly these namespaces instead of the default read set (the request
            namespace, its subtree, and the global namespace). An entry ending in "/*" also includes namespaces nested under
            it. Writes are unaffected.
        as_of (datetime.datetime | Unset): Time-travel recall: return facts whose validity window contained this instant
            (including ones since superseded), for "what was true then" queries.
        min_score (float | Unset): Per-call relevance floor on the fused score. Candidates below it are dropped server-
            side before re-ranking. 0 (or unset) falls back to the server's baked relevance floor (0.1). Only meaningful
            with score fusion (RRF scores are not comparable to this threshold).
        response_format (SearchRequestResponseFormat | Unset): "detailed" (default, and the behavior when absent)
            returns each result's full stored content. "concise" replaces each result's memory.content with its compact form
            — the summary when one exists, else the content cut at a word/sentence boundary to at most 240 runes with a "…"
            suffix — and sets memory.content_truncated on results whose concise text is such a cut. A projection at response
            mapping only: ranking, filters, and scores are identical across formats, and memory.content_hash is always
            computed over the full stored content. Fetch full text with GET /v1/memories/{id}.
             Default: SearchRequestResponseFormat.DETAILED.
        max_tokens (int | Unset): Server-enforced token budget over the results. The server fills results in final rank
            order until the estimated cost — a cheap word-count estimate (ceil(words*4/3), the client hooks' own
            approxTokens recipe) over the content each result ships (the concise text under response_format=concise) plus a
            10-token per-item render overhead — would exceed the budget, drops the whole tail, and reports the drop count in
            the response's `omitted`. The first result always ships even when it alone exceeds the budget: a non-empty
            recall never becomes empty by budget. An estimate, not a tokenizer — treat the bound as approximate. 0 (or
            absent) is unbounded. The drop count is also recorded server-side as `budget_omitted` on the recall activity
            event. With MEMINI_RECALL_BUDGET_PACKING on (off by default) a result that does not fit is instead shipped in a
            shorter form when one fits (marked content_truncated), or skipped so that lower-ranked results that do fit are
            still returned; `omitted` counts the skipped results.
             Default: 0.
        min_rank_score (float | Unset): Per-call floor on the final ranked (composite) score — the same score the
            response `score` field and the activity feed show. Applied AFTER re-ranking, so it changes membership of the
            final list only, never the candidate pool the reranker judged nor its ordering. Floored hits are still logged to
            the activity feed, marked as filtered, so what was dropped stays visible. 0 (or unset) disables it. Results
            added by `include_linked` expansion are exempt (the floor runs before expansion). With `query_rewrite` it
            applies per query variant, before the RRF fusion of variants. Distinct from `min_score`, which floors the raw
            fused score before re-ranking.
    """

    query: str
    reinforce: bool | Unset = True
    source: str | Unset = UNSET
    tiers: list[Tier] | Unset = UNSET
    levels: list[Level] | Unset = UNSET
    tags: list[str] | Unset = UNSET
    metadata: SearchRequestMetadata | Unset = UNSET
    exclude_metadata: SearchRequestExcludeMetadata | Unset = UNSET
    exclude_ids: list[str] | Unset = UNSET
    include_handoffs: bool | Unset = False
    include_fresh_turns: bool | Unset = False
    query_rewrite: bool | Unset = False
    limit: int | Unset = 10
    include_expired: bool | Unset = False
    include_superseded: bool | Unset = False
    scope: SearchRequestScope | Unset = SearchRequestScope.FULL
    namespaces: list[str] | Unset = UNSET
    as_of: datetime.datetime | Unset = UNSET
    min_score: float | Unset = UNSET
    response_format: SearchRequestResponseFormat | Unset = SearchRequestResponseFormat.DETAILED
    max_tokens: int | Unset = 0
    min_rank_score: float | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        query = self.query

        reinforce = self.reinforce

        source = self.source

        tiers: list[str] | Unset = UNSET
        if not isinstance(self.tiers, Unset):
            tiers = []
            for tiers_item_data in self.tiers:
                tiers_item = tiers_item_data.value
                tiers.append(tiers_item)

        levels: list[str] | Unset = UNSET
        if not isinstance(self.levels, Unset):
            levels = []
            for levels_item_data in self.levels:
                levels_item = levels_item_data.value
                levels.append(levels_item)

        tags: list[str] | Unset = UNSET
        if not isinstance(self.tags, Unset):
            tags = self.tags

        metadata: dict[str, Any] | Unset = UNSET
        if not isinstance(self.metadata, Unset):
            metadata = self.metadata.to_dict()

        exclude_metadata: dict[str, Any] | Unset = UNSET
        if not isinstance(self.exclude_metadata, Unset):
            exclude_metadata = self.exclude_metadata.to_dict()

        exclude_ids: list[str] | Unset = UNSET
        if not isinstance(self.exclude_ids, Unset):
            exclude_ids = self.exclude_ids

        include_handoffs = self.include_handoffs

        include_fresh_turns = self.include_fresh_turns

        query_rewrite = self.query_rewrite

        limit = self.limit

        include_expired = self.include_expired

        include_superseded = self.include_superseded

        scope: str | Unset = UNSET
        if not isinstance(self.scope, Unset):
            scope = self.scope.value

        namespaces: list[str] | Unset = UNSET
        if not isinstance(self.namespaces, Unset):
            namespaces = self.namespaces

        as_of: str | Unset = UNSET
        if not isinstance(self.as_of, Unset):
            as_of = self.as_of.isoformat()

        min_score = self.min_score

        response_format: str | Unset = UNSET
        if not isinstance(self.response_format, Unset):
            response_format = self.response_format.value

        max_tokens = self.max_tokens

        min_rank_score = self.min_rank_score

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "query": query,
            }
        )
        if reinforce is not UNSET:
            field_dict["reinforce"] = reinforce
        if source is not UNSET:
            field_dict["source"] = source
        if tiers is not UNSET:
            field_dict["tiers"] = tiers
        if levels is not UNSET:
            field_dict["levels"] = levels
        if tags is not UNSET:
            field_dict["tags"] = tags
        if metadata is not UNSET:
            field_dict["metadata"] = metadata
        if exclude_metadata is not UNSET:
            field_dict["exclude_metadata"] = exclude_metadata
        if exclude_ids is not UNSET:
            field_dict["exclude_ids"] = exclude_ids
        if include_handoffs is not UNSET:
            field_dict["include_handoffs"] = include_handoffs
        if include_fresh_turns is not UNSET:
            field_dict["include_fresh_turns"] = include_fresh_turns
        if query_rewrite is not UNSET:
            field_dict["query_rewrite"] = query_rewrite
        if limit is not UNSET:
            field_dict["limit"] = limit
        if include_expired is not UNSET:
            field_dict["include_expired"] = include_expired
        if include_superseded is not UNSET:
            field_dict["include_superseded"] = include_superseded
        if scope is not UNSET:
            field_dict["scope"] = scope
        if namespaces is not UNSET:
            field_dict["namespaces"] = namespaces
        if as_of is not UNSET:
            field_dict["as_of"] = as_of
        if min_score is not UNSET:
            field_dict["min_score"] = min_score
        if response_format is not UNSET:
            field_dict["response_format"] = response_format
        if max_tokens is not UNSET:
            field_dict["max_tokens"] = max_tokens
        if min_rank_score is not UNSET:
            field_dict["min_rank_score"] = min_rank_score

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.search_request_exclude_metadata import SearchRequestExcludeMetadata  # noqa: PLC0415
        from ..models.search_request_metadata import SearchRequestMetadata  # noqa: PLC0415

        d = dict(src_dict)
        query = d.pop("query")

        reinforce = d.pop("reinforce", UNSET)

        source = d.pop("source", UNSET)

        _tiers = d.pop("tiers", UNSET)
        tiers: list[Tier] | Unset = UNSET
        if _tiers is not UNSET:
            tiers = []
            for tiers_item_data in _tiers:
                tiers_item = Tier(tiers_item_data)

                tiers.append(tiers_item)

        _levels = d.pop("levels", UNSET)
        levels: list[Level] | Unset = UNSET
        if _levels is not UNSET:
            levels = []
            for levels_item_data in _levels:
                levels_item = Level(levels_item_data)

                levels.append(levels_item)

        tags = cast(list[str], d.pop("tags", UNSET))

        _metadata = d.pop("metadata", UNSET)
        metadata: SearchRequestMetadata | Unset
        if isinstance(_metadata, Unset):
            metadata = UNSET
        else:
            metadata = SearchRequestMetadata.from_dict(_metadata)

        _exclude_metadata = d.pop("exclude_metadata", UNSET)
        exclude_metadata: SearchRequestExcludeMetadata | Unset
        if isinstance(_exclude_metadata, Unset):
            exclude_metadata = UNSET
        else:
            exclude_metadata = SearchRequestExcludeMetadata.from_dict(_exclude_metadata)

        exclude_ids = cast(list[str], d.pop("exclude_ids", UNSET))

        include_handoffs = d.pop("include_handoffs", UNSET)

        include_fresh_turns = d.pop("include_fresh_turns", UNSET)

        query_rewrite = d.pop("query_rewrite", UNSET)

        limit = d.pop("limit", UNSET)

        include_expired = d.pop("include_expired", UNSET)

        include_superseded = d.pop("include_superseded", UNSET)

        _scope = d.pop("scope", UNSET)
        scope: SearchRequestScope | Unset
        if isinstance(_scope, Unset):
            scope = UNSET
        else:
            scope = SearchRequestScope(_scope)

        namespaces = cast(list[str], d.pop("namespaces", UNSET))

        _as_of = d.pop("as_of", UNSET)
        as_of: datetime.datetime | Unset
        if isinstance(_as_of, Unset):
            as_of = UNSET
        else:
            as_of = datetime.datetime.fromisoformat(_as_of)

        min_score = d.pop("min_score", UNSET)

        _response_format = d.pop("response_format", UNSET)
        response_format: SearchRequestResponseFormat | Unset
        if isinstance(_response_format, Unset):
            response_format = UNSET
        else:
            response_format = SearchRequestResponseFormat(_response_format)

        max_tokens = d.pop("max_tokens", UNSET)

        min_rank_score = d.pop("min_rank_score", UNSET)

        search_request = cls(
            query=query,
            reinforce=reinforce,
            source=source,
            tiers=tiers,
            levels=levels,
            tags=tags,
            metadata=metadata,
            exclude_metadata=exclude_metadata,
            exclude_ids=exclude_ids,
            include_handoffs=include_handoffs,
            include_fresh_turns=include_fresh_turns,
            query_rewrite=query_rewrite,
            limit=limit,
            include_expired=include_expired,
            include_superseded=include_superseded,
            scope=scope,
            namespaces=namespaces,
            as_of=as_of,
            min_score=min_score,
            response_format=response_format,
            max_tokens=max_tokens,
            min_rank_score=min_rank_score,
        )

        search_request.additional_properties = d
        return search_request

    @property
    def additional_keys(self) -> list[str]:
        return list(self.additional_properties.keys())

    def __getitem__(self, key: str) -> Any:
        return self.additional_properties[key]

    def __setitem__(self, key: str, value: Any) -> None:
        self.additional_properties[key] = value

    def __delitem__(self, key: str) -> None:
        del self.additional_properties[key]

    def __contains__(self, key: str) -> bool:
        return key in self.additional_properties
