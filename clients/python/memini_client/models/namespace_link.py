from __future__ import annotations

import datetime
from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.tier import Tier
from ..types import UNSET, Unset

T = TypeVar("T", bound="NamespaceLink")


@_attrs_define
class NamespaceLink:
    """
    Attributes:
        src (str):
        dst (str):
        created_at (datetime.datetime):
        tiers (list[Tier] | Unset): Tier restriction on the link; empty/omitted means the durable default (semantic,
            procedural).
        note (str | Unset):
    """

    src: str
    dst: str
    created_at: datetime.datetime
    tiers: list[Tier] | Unset = UNSET
    note: str | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        src = self.src

        dst = self.dst

        created_at = self.created_at.isoformat()

        tiers: list[str] | Unset = UNSET
        if not isinstance(self.tiers, Unset):
            tiers = []
            for tiers_item_data in self.tiers:
                tiers_item = tiers_item_data.value
                tiers.append(tiers_item)

        note = self.note

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "src": src,
                "dst": dst,
                "created_at": created_at,
            }
        )
        if tiers is not UNSET:
            field_dict["tiers"] = tiers
        if note is not UNSET:
            field_dict["note"] = note

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        src = d.pop("src")

        dst = d.pop("dst")

        created_at = datetime.datetime.fromisoformat(d.pop("created_at"))

        _tiers = d.pop("tiers", UNSET)
        tiers: list[Tier] | Unset = UNSET
        if _tiers is not UNSET:
            tiers = []
            for tiers_item_data in _tiers:
                tiers_item = Tier(tiers_item_data)

                tiers.append(tiers_item)

        note = d.pop("note", UNSET)

        namespace_link = cls(
            src=src,
            dst=dst,
            created_at=created_at,
            tiers=tiers,
            note=note,
        )

        namespace_link.additional_properties = d
        return namespace_link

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
