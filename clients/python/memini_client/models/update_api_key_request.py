from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.client_settings import ClientSettings


T = TypeVar("T", bound="UpdateApiKeyRequest")


@_attrs_define
class UpdateApiKeyRequest:
    """
    Attributes:
        home (str | Unset): Omit to leave the current binding unchanged; an explicit empty string clears it.
        default_namespace (str | Unset): Omit to leave the current default unchanged; an explicit empty string clears
            it.
        disabled (bool | Unset): Omit to leave the current disabled state unchanged.
        admin (bool | Unset): Omit to leave the current admin capability unchanged; grant it with true, revoke it with
            false. A named admin key cannot revoke its own admin (admin=false targeting the key that authenticated the
            request) — that returns 409; use the admin env key or another admin key.
        read_only (bool | Unset): Omit to leave the current read-only capability unchanged; impose it with true, lift it
            with false. A named key cannot impose read_only on itself (read_only=true targeting the key that authenticated
            the request) — that returns 409, because a read-only credential can no longer reach this endpoint to undo it;
            use the admin env key, another admin key, or the CLI.
        namespaces (list[str] | Unset): Omit to leave the current namespace allowlist unchanged; a list replaces it and
            an empty list removes it. 400 when the result would combine an allowlist with admin=true or with a
            default_namespace outside it.
        settings (ClientSettings | Unset): Behavioral/injection settings, resolved by merging built-in defaults with any
            server global defaults and any per-key override. Every field is optional in the schema — absent means "inherit
            from the next layer down" — but a fully resolved ClientSettings (as returned by /v1/handshake, /v1/self, and GET
            /v1/settings/defaults) always carries every field.
    """

    home: str | Unset = UNSET
    default_namespace: str | Unset = UNSET
    disabled: bool | Unset = UNSET
    admin: bool | Unset = UNSET
    read_only: bool | Unset = UNSET
    namespaces: list[str] | Unset = UNSET
    settings: ClientSettings | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        home = self.home

        default_namespace = self.default_namespace

        disabled = self.disabled

        admin = self.admin

        read_only = self.read_only

        namespaces: list[str] | Unset = UNSET
        if not isinstance(self.namespaces, Unset):
            namespaces = self.namespaces

        settings: dict[str, Any] | Unset = UNSET
        if not isinstance(self.settings, Unset):
            settings = self.settings.to_dict()

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update({})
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
        if settings is not UNSET:
            field_dict["settings"] = settings

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.client_settings import ClientSettings  # noqa: PLC0415

        d = dict(src_dict)
        home = d.pop("home", UNSET)

        default_namespace = d.pop("default_namespace", UNSET)

        disabled = d.pop("disabled", UNSET)

        admin = d.pop("admin", UNSET)

        read_only = d.pop("read_only", UNSET)

        namespaces = cast(list[str], d.pop("namespaces", UNSET))

        _settings = d.pop("settings", UNSET)
        settings: ClientSettings | Unset
        if isinstance(_settings, Unset):
            settings = UNSET
        else:
            settings = ClientSettings.from_dict(_settings)

        update_api_key_request = cls(
            home=home,
            default_namespace=default_namespace,
            disabled=disabled,
            admin=admin,
            read_only=read_only,
            namespaces=namespaces,
            settings=settings,
        )

        update_api_key_request.additional_properties = d
        return update_api_key_request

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
