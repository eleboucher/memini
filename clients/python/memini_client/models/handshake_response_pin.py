from __future__ import annotations

import datetime
from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

T = TypeVar("T", bound="HandshakeResponsePin")


@_attrs_define
class HandshakeResponsePin:
    """Present only when namespace_source is "pin".

    Attributes:
        key (str): The pin key that matched (remote:<canonical-remote> or path:<toplevel_path>).
        updated_at (datetime.datetime):
        note (str | Unset):
        created_by (str | Unset): Name of the API key that created the pin, when known — same semantics as
            Pin.created_by (absent for a pin created by the admin key or in dev mode, which carry no named principal).
    """

    key: str
    updated_at: datetime.datetime
    note: str | Unset = UNSET
    created_by: str | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        key = self.key

        updated_at = self.updated_at.isoformat()

        note = self.note

        created_by = self.created_by

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "key": key,
                "updated_at": updated_at,
            }
        )
        if note is not UNSET:
            field_dict["note"] = note
        if created_by is not UNSET:
            field_dict["created_by"] = created_by

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        key = d.pop("key")

        updated_at = datetime.datetime.fromisoformat(d.pop("updated_at"))

        note = d.pop("note", UNSET)

        created_by = d.pop("created_by", UNSET)

        handshake_response_pin = cls(
            key=key,
            updated_at=updated_at,
            note=note,
            created_by=created_by,
        )

        handshake_response_pin.additional_properties = d
        return handshake_response_pin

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
