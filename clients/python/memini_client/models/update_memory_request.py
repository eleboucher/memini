from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.level import Level
from ..models.tier import Tier
from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.update_memory_request_metadata import UpdateMemoryRequestMetadata


T = TypeVar("T", bound="UpdateMemoryRequest")


@_attrs_define
class UpdateMemoryRequest:
    """A partial edit: every property is optional and anything omitted keeps its stored value. Sending an explicit value
    writes it, so summary: "" clears the summary rather than being ignored.

        Attributes:
            content (str | Unset):
            summary (str | Unset):
            tier (Tier | Unset):
            level (Level | Unset):
            tags (list[str] | Unset): Replaces the stored tag set wholesale. Omit to keep it; send an empty array to clear
                it.
            metadata (UpdateMemoryRequestMetadata | Unset): Merges into the stored metadata key-by-key: listed keys are
                added or overwritten, unlisted keys are untouched, and a key sent with a null value is deleted. POST
                /v1/memories with an id replaces metadata wholesale instead.
            importance (float | Unset): Omit to keep the stored importance. An explicit value clears the LLM self-assessment
                (assessed_importance). Note that 0 is currently indistinguishable from omitted and keeps the stored value.
            confidence (float | Unset): Omit to keep the stored confidence; ignored for short-term tiers.
    """

    content: str | Unset = UNSET
    summary: str | Unset = UNSET
    tier: Tier | Unset = UNSET
    level: Level | Unset = UNSET
    tags: list[str] | Unset = UNSET
    metadata: UpdateMemoryRequestMetadata | Unset = UNSET
    importance: float | Unset = UNSET
    confidence: float | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        content = self.content

        summary = self.summary

        tier: str | Unset = UNSET
        if not isinstance(self.tier, Unset):
            tier = self.tier.value

        level: str | Unset = UNSET
        if not isinstance(self.level, Unset):
            level = self.level.value

        tags: list[str] | Unset = UNSET
        if not isinstance(self.tags, Unset):
            tags = self.tags

        metadata: dict[str, Any] | Unset = UNSET
        if not isinstance(self.metadata, Unset):
            metadata = self.metadata.to_dict()

        importance = self.importance

        confidence = self.confidence

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update({})
        if content is not UNSET:
            field_dict["content"] = content
        if summary is not UNSET:
            field_dict["summary"] = summary
        if tier is not UNSET:
            field_dict["tier"] = tier
        if level is not UNSET:
            field_dict["level"] = level
        if tags is not UNSET:
            field_dict["tags"] = tags
        if metadata is not UNSET:
            field_dict["metadata"] = metadata
        if importance is not UNSET:
            field_dict["importance"] = importance
        if confidence is not UNSET:
            field_dict["confidence"] = confidence

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.update_memory_request_metadata import UpdateMemoryRequestMetadata  # noqa: PLC0415

        d = dict(src_dict)
        content = d.pop("content", UNSET)

        summary = d.pop("summary", UNSET)

        _tier = d.pop("tier", UNSET)
        tier: Tier | Unset
        if isinstance(_tier, Unset):
            tier = UNSET
        else:
            tier = Tier(_tier)

        _level = d.pop("level", UNSET)
        level: Level | Unset
        if isinstance(_level, Unset):
            level = UNSET
        else:
            level = Level(_level)

        tags = cast(list[str], d.pop("tags", UNSET))

        _metadata = d.pop("metadata", UNSET)
        metadata: UpdateMemoryRequestMetadata | Unset
        if isinstance(_metadata, Unset):
            metadata = UNSET
        else:
            metadata = UpdateMemoryRequestMetadata.from_dict(_metadata)

        importance = d.pop("importance", UNSET)

        confidence = d.pop("confidence", UNSET)

        update_memory_request = cls(
            content=content,
            summary=summary,
            tier=tier,
            level=level,
            tags=tags,
            metadata=metadata,
            importance=importance,
            confidence=confidence,
        )

        update_memory_request.additional_properties = d
        return update_memory_request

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
