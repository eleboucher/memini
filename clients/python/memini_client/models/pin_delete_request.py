from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

T = TypeVar("T", bound="PinDeleteRequest")


@_attrs_define
class PinDeleteRequest:
    """At least one of remote_url/toplevel_path is required (400 if neither is given) to identify the pin to delete.

    Attributes:
        remote_url (str | Unset):
        toplevel_path (str | Unset):
    """

    remote_url: str | Unset = UNSET
    toplevel_path: str | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        remote_url = self.remote_url

        toplevel_path = self.toplevel_path

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update({})
        if remote_url is not UNSET:
            field_dict["remote_url"] = remote_url
        if toplevel_path is not UNSET:
            field_dict["toplevel_path"] = toplevel_path

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        remote_url = d.pop("remote_url", UNSET)

        toplevel_path = d.pop("toplevel_path", UNSET)

        pin_delete_request = cls(
            remote_url=remote_url,
            toplevel_path=toplevel_path,
        )

        pin_delete_request.additional_properties = d
        return pin_delete_request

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
