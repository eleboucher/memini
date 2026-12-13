from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

T = TypeVar("T", bound="FsckReport")


@_attrs_define
class FsckReport:
    """
    Attributes:
        expired_purged (int):
        short_term_evicted (int):
        namespaces (int):
        duplicate_groups (list[list[str]] | Unset):
    """

    expired_purged: int
    short_term_evicted: int
    namespaces: int
    duplicate_groups: list[list[str]] | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        expired_purged = self.expired_purged

        short_term_evicted = self.short_term_evicted

        namespaces = self.namespaces

        duplicate_groups: list[list[str]] | Unset = UNSET
        if not isinstance(self.duplicate_groups, Unset):
            duplicate_groups = []
            for duplicate_groups_item_data in self.duplicate_groups:
                duplicate_groups_item = duplicate_groups_item_data

                duplicate_groups.append(duplicate_groups_item)

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "expired_purged": expired_purged,
                "short_term_evicted": short_term_evicted,
                "namespaces": namespaces,
            }
        )
        if duplicate_groups is not UNSET:
            field_dict["duplicate_groups"] = duplicate_groups

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        expired_purged = d.pop("expired_purged")

        short_term_evicted = d.pop("short_term_evicted")

        namespaces = d.pop("namespaces")

        _duplicate_groups = d.pop("duplicate_groups", UNSET)
        duplicate_groups: list[list[str]] | Unset = UNSET
        if _duplicate_groups is not UNSET:
            duplicate_groups = []
            for duplicate_groups_item_data in _duplicate_groups:
                duplicate_groups_item = cast(list[str], duplicate_groups_item_data)

                duplicate_groups.append(duplicate_groups_item)

        fsck_report = cls(
            expired_purged=expired_purged,
            short_term_evicted=short_term_evicted,
            namespaces=namespaces,
            duplicate_groups=duplicate_groups,
        )

        fsck_report.additional_properties = d
        return fsck_report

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
