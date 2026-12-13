from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.read_set_origin import ReadSetOrigin
from ..models.tier import Tier
from ..types import UNSET, Unset

T = TypeVar("T", bound="ReadSetEntryItem")


@_attrs_define
class ReadSetEntryItem:
    """
    Attributes:
        namespace (str):
        origin (ReadSetOrigin): Why a namespace is in the read set: "primary" is the request namespace (and its subtree,
            when expanded), "ancestor" is a path-prefix cascade leg, "home" is the caller's personal namespace, "link" is a
            stored namespace link, and "call" is an explicit per-call namespace.
        tiers (list[Tier] | Unset): Tier restriction applied to this namespace; omitted means the request's own tier
            filter, unrestricted beyond that.
    """

    namespace: str
    origin: ReadSetOrigin
    tiers: list[Tier] | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        namespace = self.namespace

        origin = self.origin.value

        tiers: list[str] | Unset = UNSET
        if not isinstance(self.tiers, Unset):
            tiers = []
            for tiers_item_data in self.tiers:
                tiers_item = tiers_item_data.value
                tiers.append(tiers_item)

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "namespace": namespace,
                "origin": origin,
            }
        )
        if tiers is not UNSET:
            field_dict["tiers"] = tiers

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        namespace = d.pop("namespace")

        origin = ReadSetOrigin(d.pop("origin"))

        _tiers = d.pop("tiers", UNSET)
        tiers: list[Tier] | Unset = UNSET
        if _tiers is not UNSET:
            tiers = []
            for tiers_item_data in _tiers:
                tiers_item = Tier(tiers_item_data)

                tiers.append(tiers_item)

        read_set_entry_item = cls(
            namespace=namespace,
            origin=origin,
            tiers=tiers,
        )

        read_set_entry_item.additional_properties = d
        return read_set_entry_item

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
