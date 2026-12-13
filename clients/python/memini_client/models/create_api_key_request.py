from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

T = TypeVar("T", bound="CreateApiKeyRequest")


@_attrs_define
class CreateApiKeyRequest:
    """
    Attributes:
        name (str):
        home (str | Unset): Bind the key to a home namespace.
        default_namespace (str | Unset): Namespace applied when a request presents this key with no explicit namespace
            header.
        disabled (bool | Unset): Create the key already disabled. Default: False.
        admin (bool | Unset): Create the key as an admin credential (see ApiKey.admin). Defaults to false — a plain key
            that cannot reach the admin-gated surfaces.
             Default: False.
        read_only (bool | Unset): Create the key as a read-only credential (see ApiKey.read_only). Defaults to false — a
            key that may write.
             Default: False.
        namespaces (list[str] | Unset): Limit the key to these namespaces and everything below them (see
            ApiKey.namespaces). Omitted or empty leaves it unrestricted. Entries are normalized like any namespace and may
            not contain "*". 400 when combined with admin=true or with a default_namespace outside the list.
    """

    name: str
    home: str | Unset = UNSET
    default_namespace: str | Unset = UNSET
    disabled: bool | Unset = False
    admin: bool | Unset = False
    read_only: bool | Unset = False
    namespaces: list[str] | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        name = self.name

        home = self.home

        default_namespace = self.default_namespace

        disabled = self.disabled

        admin = self.admin

        read_only = self.read_only

        namespaces: list[str] | Unset = UNSET
        if not isinstance(self.namespaces, Unset):
            namespaces = self.namespaces

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "name": name,
            }
        )
        if home is not UNSET:
            field_dict["home"] = home
        if default_namespace is not UNSET:
            field_dict["default_namespace"] = default_namespace
        if disabled is not UNSET:
            field_dict["disabled"] = disabled
        if admin is not UNSET:
            field_dict["admin"] = admin
        if read_only is not UNSET:
            field_dict["read_only"] = read_only
        if namespaces is not UNSET:
            field_dict["namespaces"] = namespaces

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        name = d.pop("name")

        home = d.pop("home", UNSET)

        default_namespace = d.pop("default_namespace", UNSET)

        disabled = d.pop("disabled", UNSET)

        admin = d.pop("admin", UNSET)

        read_only = d.pop("read_only", UNSET)

        namespaces = cast(list[str], d.pop("namespaces", UNSET))

        create_api_key_request = cls(
            name=name,
            home=home,
            default_namespace=default_namespace,
            disabled=disabled,
            admin=admin,
            read_only=read_only,
            namespaces=namespaces,
        )

        create_api_key_request.additional_properties = d
        return create_api_key_request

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
