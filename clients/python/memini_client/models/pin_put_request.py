from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

T = TypeVar("T", bound="PinPutRequest")


@_attrs_define
class PinPutRequest:
    """At least one of remote_url/toplevel_path is required (400 if neither is given) — that is the key fact the pin is
    stored under.

        Attributes:
            namespace (str):
            remote_url (str | Unset): Raw git remote URL; canonicalized server-side into the remote:<canonical> key.
            toplevel_path (str | Unset): Absolute git toplevel path; stored as the path:<toplevel_path> key.
            note (str | Unset):
    """

    namespace: str
    remote_url: str | Unset = UNSET
    toplevel_path: str | Unset = UNSET
    note: str | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        namespace = self.namespace

        remote_url = self.remote_url

        toplevel_path = self.toplevel_path

        note = self.note

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "namespace": namespace,
            }
        )
        if remote_url is not UNSET:
            field_dict["remote_url"] = remote_url
        if toplevel_path is not UNSET:
            field_dict["toplevel_path"] = toplevel_path
        if note is not UNSET:
            field_dict["note"] = note

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        namespace = d.pop("namespace")

        remote_url = d.pop("remote_url", UNSET)

        toplevel_path = d.pop("toplevel_path", UNSET)

        note = d.pop("note", UNSET)

        pin_put_request = cls(
            namespace=namespace,
            remote_url=remote_url,
            toplevel_path=toplevel_path,
            note=note,
        )

        pin_put_request.additional_properties = d
        return pin_put_request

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
