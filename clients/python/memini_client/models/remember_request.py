from __future__ import annotations

import datetime
from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.authorship import Authorship
from ..models.level import Level
from ..models.tier import Tier
from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.citation import Citation
    from ..models.remember_request_metadata import RememberRequestMetadata


T = TypeVar("T", bound="RememberRequest")


@_attrs_define
class RememberRequest:
    """
    Attributes:
        content (str):
        tier (Tier | Unset):
        summary (str | Unset):
        tags (list[str] | Unset):
        metadata (RememberRequestMetadata | Unset): Replaces the stored metadata wholesale when this write carries an id
            (an upsert). Use PATCH /v1/memories/{id} to merge key-by-key instead.
        importance (float | Unset): Ranking and retention bias. Omit for the tier default — the server may then assess
            one itself (assessed_importance); an explicit value always wins and clears that assessment.
        level (Level | Unset):
        ttl_seconds (int | Unset): Overrides the tier default TTL; negative means never expire.
        id (str | Unset): Upserts an existing memory when provided.
        valid_from (datetime.datetime | Unset): Start of the interval the fact was true. Defaults to now; backdate it to
            record a historical fact so time-travel (as_of) recall surfaces it.
        valid_to (datetime.datetime | Unset): End of the interval the fact was true (for recording a fact that was true
            only in the past). Omit for a fact that is still true.
        confidence (float | Unset): Seed corroboration for a durable fact (e.g. a trusted import). Omit to use the
            default seed; ignored for short-term tiers.
        visibility (str | Unset): Write-side namespace scoping. Omit or "project" (default) writes to the request
            namespace itself. "personal" writes to the caller's home namespace (X-Memini-Home header / MEMINI_HOME on the
            client) instead — an error if no home namespace is configured. Any other value must name an ancestor of the
            request namespace, either its full path or an unambiguous last path segment (e.g. "acme" for request namespace
            "acme/phoenix/api"), and the write lands there instead. Ignored for non-durable writes: an episodic/working
            memory always stays in the request namespace regardless of visibility.
        skip_distill (bool | Unset): Store this memory without building facts from it at write time: neither LLM
            distillation nor the marker extractor runs on it, as if MEMINI_DISTILL_ON_WRITE were off for this one write.
            Meant for bulk imports (`memini import --remote --no-distill`). Only a new working or episodic memory is ever
            distilled, so it changes nothing for other writes. Usage-driven promotion still applies later. Omit or false for
            the server's configured behaviour.
        authorship (Authorship | Unset):
        citations (list[Citation] | Unset): Code citations backing the fact. On an upsert by id they replace the stored
            citations.
    """

    content: str
    tier: Tier | Unset = UNSET
    summary: str | Unset = UNSET
    tags: list[str] | Unset = UNSET
    metadata: RememberRequestMetadata | Unset = UNSET
    importance: float | Unset = UNSET
    level: Level | Unset = UNSET
    ttl_seconds: int | Unset = UNSET
    id: str | Unset = UNSET
    valid_from: datetime.datetime | Unset = UNSET
    valid_to: datetime.datetime | Unset = UNSET
    confidence: float | Unset = UNSET
    visibility: str | Unset = UNSET
    skip_distill: bool | Unset = UNSET
    authorship: Authorship | Unset = UNSET
    citations: list[Citation] | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        content = self.content

        tier: str | Unset = UNSET
        if not isinstance(self.tier, Unset):
            tier = self.tier.value

        summary = self.summary

        tags: list[str] | Unset = UNSET
        if not isinstance(self.tags, Unset):
            tags = self.tags

        metadata: dict[str, Any] | Unset = UNSET
        if not isinstance(self.metadata, Unset):
            metadata = self.metadata.to_dict()

        importance = self.importance

        level: str | Unset = UNSET
        if not isinstance(self.level, Unset):
            level = self.level.value

        ttl_seconds = self.ttl_seconds

        id = self.id

        valid_from: str | Unset = UNSET
        if not isinstance(self.valid_from, Unset):
            valid_from = self.valid_from.isoformat()

        valid_to: str | Unset = UNSET
        if not isinstance(self.valid_to, Unset):
            valid_to = self.valid_to.isoformat()

        confidence = self.confidence

        visibility = self.visibility

        skip_distill = self.skip_distill

        authorship: str | Unset = UNSET
        if not isinstance(self.authorship, Unset):
            authorship = self.authorship.value

        citations: list[dict[str, Any]] | Unset = UNSET
        if not isinstance(self.citations, Unset):
            citations = []
            for citations_item_data in self.citations:
                citations_item = citations_item_data.to_dict()
                citations.append(citations_item)

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "content": content,
            }
        )
        if tier is not UNSET:
            field_dict["tier"] = tier
        if summary is not UNSET:
            field_dict["summary"] = summary
        if tags is not UNSET:
            field_dict["tags"] = tags
        if metadata is not UNSET:
            field_dict["metadata"] = metadata
        if importance is not UNSET:
            field_dict["importance"] = importance
        if level is not UNSET:
            field_dict["level"] = level
        if ttl_seconds is not UNSET:
            field_dict["ttl_seconds"] = ttl_seconds
        if id is not UNSET:
            field_dict["id"] = id
        if valid_from is not UNSET:
            field_dict["valid_from"] = valid_from
        if valid_to is not UNSET:
            field_dict["valid_to"] = valid_to
        if confidence is not UNSET:
            field_dict["confidence"] = confidence
        if visibility is not UNSET:
            field_dict["visibility"] = visibility
        if skip_distill is not UNSET:
            field_dict["skip_distill"] = skip_distill
        if authorship is not UNSET:
            field_dict["authorship"] = authorship
        if citations is not UNSET:
            field_dict["citations"] = citations

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.citation import Citation  # noqa: PLC0415
        from ..models.remember_request_metadata import RememberRequestMetadata  # noqa: PLC0415

        d = dict(src_dict)
        content = d.pop("content")

        _tier = d.pop("tier", UNSET)
        tier: Tier | Unset
        if isinstance(_tier, Unset):
            tier = UNSET
        else:
            tier = Tier(_tier)

        summary = d.pop("summary", UNSET)

        tags = cast(list[str], d.pop("tags", UNSET))

        _metadata = d.pop("metadata", UNSET)
        metadata: RememberRequestMetadata | Unset
        if isinstance(_metadata, Unset):
            metadata = UNSET
        else:
            metadata = RememberRequestMetadata.from_dict(_metadata)

        importance = d.pop("importance", UNSET)

        _level = d.pop("level", UNSET)
        level: Level | Unset
        if isinstance(_level, Unset):
            level = UNSET
        else:
            level = Level(_level)

        ttl_seconds = d.pop("ttl_seconds", UNSET)

        id = d.pop("id", UNSET)

        _valid_from = d.pop("valid_from", UNSET)
        valid_from: datetime.datetime | Unset
        if isinstance(_valid_from, Unset):
            valid_from = UNSET
        else:
            valid_from = datetime.datetime.fromisoformat(_valid_from)

        _valid_to = d.pop("valid_to", UNSET)
        valid_to: datetime.datetime | Unset
        if isinstance(_valid_to, Unset):
            valid_to = UNSET
        else:
            valid_to = datetime.datetime.fromisoformat(_valid_to)

        confidence = d.pop("confidence", UNSET)

        visibility = d.pop("visibility", UNSET)

        skip_distill = d.pop("skip_distill", UNSET)

        _authorship = d.pop("authorship", UNSET)
        authorship: Authorship | Unset
        if isinstance(_authorship, Unset):
            authorship = UNSET
        else:
            authorship = Authorship(_authorship)

        _citations = d.pop("citations", UNSET)
        citations: list[Citation] | Unset = UNSET
        if _citations is not UNSET:
            citations = []
            for citations_item_data in _citations:
                citations_item = Citation.from_dict(citations_item_data)

                citations.append(citations_item)

        remember_request = cls(
            content=content,
            tier=tier,
            summary=summary,
            tags=tags,
            metadata=metadata,
            importance=importance,
            level=level,
            ttl_seconds=ttl_seconds,
            id=id,
            valid_from=valid_from,
            valid_to=valid_to,
            confidence=confidence,
            visibility=visibility,
            skip_distill=skip_distill,
            authorship=authorship,
            citations=citations,
        )

        remember_request.additional_properties = d
        return remember_request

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
