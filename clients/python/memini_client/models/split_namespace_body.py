from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

T = TypeVar("T", bound="SplitNamespaceBody")


@_attrs_define
class SplitNamespaceBody:
    """
    Attributes:
        by (list[str] | Unset): Metadata keys to group by. Defaults to import_source_namespace, user_id, agent_id,
            run_id, project.
        dry_run (bool | Unset):  Default: False.
    """

    by: list[str] | Unset = UNSET
    dry_run: bool | Unset = False
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        by: list[str] | Unset = UNSET
        if not isinstance(self.by, Unset):
            by = self.by

        dry_run = self.dry_run

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update({})
        if by is not UNSET:
            field_dict["by"] = by
        if dry_run is not UNSET:
            field_dict["dry_run"] = dry_run

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        by = cast(list[str], d.pop("by", UNSET))

        dry_run = d.pop("dry_run", UNSET)

        split_namespace_body = cls(
            by=by,
            dry_run=dry_run,
        )

        split_namespace_body.additional_properties = d
        return split_namespace_body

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
