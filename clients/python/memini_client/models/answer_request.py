from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.answer_request_scope import AnswerRequestScope
from ..models.level import Level
from ..models.tier import Tier
from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.answer_request_metadata import AnswerRequestMetadata


T = TypeVar("T", bound="AnswerRequest")


@_attrs_define
class AnswerRequest:
    """
    Attributes:
        query (str):
        tiers (list[Tier] | Unset):
        levels (list[Level] | Unset):
        tags (list[str] | Unset): Ground only on memories carrying every listed tag (AND).
        metadata (AnswerRequestMetadata | Unset): Ground only on memories whose top-level metadata contains every listed
            key=value pair (AND).
        scope (AnswerRequestScope | Unset): Selects the grounding read set shape, same vocabulary as the recall `scope`:
            "full" (default) grounds on the request namespace plus its ancestor/home/link cascade; "project" grounds on the
            request namespace only (no cascade); "everywhere" is "full" plus the request namespace's subtree. "exact" and
            "subtree" are deprecated aliases ("exact" → "project", "subtree" → "everywhere"). Any other value is rejected
            with 400. Reaches parity with the MCP `memory_answer` tool's `scope` argument.
             Default: AnswerRequestScope.FULL.
        limit (int | Unset): Caps how many recalled memories ground the answer. Default: 10.
    """

    query: str
    tiers: list[Tier] | Unset = UNSET
    levels: list[Level] | Unset = UNSET
    tags: list[str] | Unset = UNSET
    metadata: AnswerRequestMetadata | Unset = UNSET
    scope: AnswerRequestScope | Unset = AnswerRequestScope.FULL
    limit: int | Unset = 10
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        query = self.query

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

        scope: str | Unset = UNSET
        if not isinstance(self.scope, Unset):
            scope = self.scope.value

        limit = self.limit

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "query": query,
            }
        )
        if tiers is not UNSET:
            field_dict["tiers"] = tiers
        if levels is not UNSET:
            field_dict["levels"] = levels
        if tags is not UNSET:
            field_dict["tags"] = tags
        if metadata is not UNSET:
            field_dict["metadata"] = metadata
        if scope is not UNSET:
            field_dict["scope"] = scope
        if limit is not UNSET:
            field_dict["limit"] = limit

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.answer_request_metadata import AnswerRequestMetadata  # noqa: PLC0415

        d = dict(src_dict)
        query = d.pop("query")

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
        metadata: AnswerRequestMetadata | Unset
        if isinstance(_metadata, Unset):
            metadata = UNSET
        else:
            metadata = AnswerRequestMetadata.from_dict(_metadata)

        _scope = d.pop("scope", UNSET)
        scope: AnswerRequestScope | Unset
        if isinstance(_scope, Unset):
            scope = UNSET
        else:
            scope = AnswerRequestScope(_scope)

        limit = d.pop("limit", UNSET)

        answer_request = cls(
            query=query,
            tiers=tiers,
            levels=levels,
            tags=tags,
            metadata=metadata,
            scope=scope,
            limit=limit,
        )

        answer_request.additional_properties = d
        return answer_request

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
