from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.memory import Memory


T = TypeVar("T", bound="BriefingChild")


@_attrs_define
class BriefingChild:
    """
    Attributes:
        namespace (str):
        total (int): Live memory count in this child namespace.
        pinned (list[Memory] | Unset): Full pinned highlight memories; only with children=full (the default).
        recent (list[Memory] | Unset): Full recent-durable highlight memories; only with children=full (the default).
        pinned_titles (list[str] | Unset): Compact display titles (summary, else a ≤60-rune boundary cut of content) of
            the pinned highlights; only with children=summary, which ships titles/counts and no memory objects.
        recent_titles (list[str] | Unset): Compact display titles of the recent-durable highlights; only with
            children=summary.
    """

    namespace: str
    total: int
    pinned: list[Memory] | Unset = UNSET
    recent: list[Memory] | Unset = UNSET
    pinned_titles: list[str] | Unset = UNSET
    recent_titles: list[str] | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        namespace = self.namespace

        total = self.total

        pinned: list[dict[str, Any]] | Unset = UNSET
        if not isinstance(self.pinned, Unset):
            pinned = []
            for pinned_item_data in self.pinned:
                pinned_item = pinned_item_data.to_dict()
                pinned.append(pinned_item)

        recent: list[dict[str, Any]] | Unset = UNSET
        if not isinstance(self.recent, Unset):
            recent = []
            for recent_item_data in self.recent:
                recent_item = recent_item_data.to_dict()
                recent.append(recent_item)

        pinned_titles: list[str] | Unset = UNSET
        if not isinstance(self.pinned_titles, Unset):
            pinned_titles = self.pinned_titles

        recent_titles: list[str] | Unset = UNSET
        if not isinstance(self.recent_titles, Unset):
            recent_titles = self.recent_titles

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "namespace": namespace,
                "total": total,
            }
        )
        if pinned is not UNSET:
            field_dict["pinned"] = pinned
        if recent is not UNSET:
            field_dict["recent"] = recent
        if pinned_titles is not UNSET:
            field_dict["pinned_titles"] = pinned_titles
        if recent_titles is not UNSET:
            field_dict["recent_titles"] = recent_titles

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.memory import Memory  # noqa: PLC0415

        d = dict(src_dict)
        namespace = d.pop("namespace")

        total = d.pop("total")

        _pinned = d.pop("pinned", UNSET)
        pinned: list[Memory] | Unset = UNSET
        if _pinned is not UNSET:
            pinned = []
            for pinned_item_data in _pinned:
                pinned_item = Memory.from_dict(pinned_item_data)

                pinned.append(pinned_item)

        _recent = d.pop("recent", UNSET)
        recent: list[Memory] | Unset = UNSET
        if _recent is not UNSET:
            recent = []
            for recent_item_data in _recent:
                recent_item = Memory.from_dict(recent_item_data)

                recent.append(recent_item)

        pinned_titles = cast(list[str], d.pop("pinned_titles", UNSET))

        recent_titles = cast(list[str], d.pop("recent_titles", UNSET))

        briefing_child = cls(
            namespace=namespace,
            total=total,
            pinned=pinned,
            recent=recent,
            pinned_titles=pinned_titles,
            recent_titles=recent_titles,
        )

        briefing_child.additional_properties = d
        return briefing_child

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
