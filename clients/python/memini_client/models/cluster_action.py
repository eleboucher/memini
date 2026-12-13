from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

T = TypeVar("T", bound="ClusterAction")


@_attrs_define
class ClusterAction:
    """
    Attributes:
        representative_id (str):
        tombstoned_ids (list[str]):
        size (int):
    """

    representative_id: str
    tombstoned_ids: list[str]
    size: int
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        representative_id = self.representative_id

        tombstoned_ids = self.tombstoned_ids

        size = self.size

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "representative_id": representative_id,
                "tombstoned_ids": tombstoned_ids,
                "size": size,
            }
        )

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        representative_id = d.pop("representative_id")

        tombstoned_ids = cast(list[str], d.pop("tombstoned_ids"))

        size = d.pop("size")

        cluster_action = cls(
            representative_id=representative_id,
            tombstoned_ids=tombstoned_ids,
            size=size,
        )

        cluster_action.additional_properties = d
        return cluster_action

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
