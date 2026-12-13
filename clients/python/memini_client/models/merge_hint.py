from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.tier import Tier
from ..types import UNSET, Unset

T = TypeVar("T", bound="MergeHint")


@_attrs_define
class MergeHint:
    """Optional. Returned on POST /v1/memories when the write's nearest same-tier candidate scored at/above
    MEMINI_WRITE_DEDUP_SCORE and MEMINI_WRITE_DEDUP_ACTION is "hint". The caller can decide whether to merge into the
    near-duplicate via memory_update.

        Attributes:
            similar_id (str | Unset): ID of the near-duplicate memory.
            similar_content (str | Unset): Preview (≤200 chars) of the near-duplicate memory's content.
            score (float | Unset): Fused similarity between the new write and the near-duplicate (0..1).
            tier (Tier | Unset):
    """

    similar_id: str | Unset = UNSET
    similar_content: str | Unset = UNSET
    score: float | Unset = UNSET
    tier: Tier | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        similar_id = self.similar_id

        similar_content = self.similar_content

        score = self.score

        tier: str | Unset = UNSET
        if not isinstance(self.tier, Unset):
            tier = self.tier.value

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update({})
        if similar_id is not UNSET:
            field_dict["similar_id"] = similar_id
        if similar_content is not UNSET:
            field_dict["similar_content"] = similar_content
        if score is not UNSET:
            field_dict["score"] = score
        if tier is not UNSET:
            field_dict["tier"] = tier

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        similar_id = d.pop("similar_id", UNSET)

        similar_content = d.pop("similar_content", UNSET)

        score = d.pop("score", UNSET)

        _tier = d.pop("tier", UNSET)
        tier: Tier | Unset
        if isinstance(_tier, Unset):
            tier = UNSET
        else:
            tier = Tier(_tier)

        merge_hint = cls(
            similar_id=similar_id,
            similar_content=similar_content,
            score=score,
            tier=tier,
        )

        merge_hint.additional_properties = d
        return merge_hint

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
