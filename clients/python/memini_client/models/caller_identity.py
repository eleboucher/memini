from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

T = TypeVar("T", bound="CallerIdentity")


@_attrs_define
class CallerIdentity:
    """Who the request authenticated as, independent of any resolved namespace.

    Attributes:
        authenticated (bool):
        admin (bool): Effective admin capability: true for the admin env key, dev mode with no auth configured, and a
            named key with admin=true. When true the caller may reach the admin-gated surfaces (/v1/keys CRUD and
            /v1/settings/defaults); when false those return 403.
        read_only (bool): Effective read-only capability: true only for a named key with read_only=true. False for the
            admin env key and dev mode, which authenticate with no named principal and so carry no capability bits. When
            true, every mutating request is refused with 403 — clients should skip writes rather than attempt and log them.
        key_name (str | Unset): Name of the API key that authenticated the request; absent for the admin key or dev mode
            (no named principal).
        home (str | Unset): The key's bound home namespace, if any.
        default_namespace (str | Unset): The key's bound default namespace, if any.
        namespaces (list[str] | Unset): The key's namespace allowlist, if any (see ApiKey.namespaces). Absent means the
            caller may address any namespace.
    """

    authenticated: bool
    admin: bool
    read_only: bool
    key_name: str | Unset = UNSET
    home: str | Unset = UNSET
    default_namespace: str | Unset = UNSET
    namespaces: list[str] | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        authenticated = self.authenticated

        admin = self.admin

        read_only = self.read_only

        key_name = self.key_name

        home = self.home

        default_namespace = self.default_namespace

        namespaces: list[str] | Unset = UNSET
        if not isinstance(self.namespaces, Unset):
            namespaces = self.namespaces

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "authenticated": authenticated,
                "admin": admin,
                "read_only": read_only,
            }
        )
        if key_name is not UNSET:
            field_dict["key_name"] = key_name
        if home is not UNSET:
            field_dict["home"] = home
        if default_namespace is not UNSET:
            field_dict["default_namespace"] = default_namespace
        if namespaces is not UNSET:
            field_dict["namespaces"] = namespaces

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        authenticated = d.pop("authenticated")

        admin = d.pop("admin")

        read_only = d.pop("read_only")

        key_name = d.pop("key_name", UNSET)

        home = d.pop("home", UNSET)

        default_namespace = d.pop("default_namespace", UNSET)

        namespaces = cast(list[str], d.pop("namespaces", UNSET))

        caller_identity = cls(
            authenticated=authenticated,
            admin=admin,
            read_only=read_only,
            key_name=key_name,
            home=home,
            default_namespace=default_namespace,
            namespaces=namespaces,
        )

        caller_identity.additional_properties = d
        return caller_identity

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
