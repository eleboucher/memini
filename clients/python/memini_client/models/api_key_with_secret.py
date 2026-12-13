from __future__ import annotations

import datetime
from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.api_key_source import ApiKeySource
from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.client_settings import ClientSettings


T = TypeVar("T", bound="ApiKeyWithSecret")


@_attrs_define
class ApiKeyWithSecret:
    """
    Attributes:
        name (str):
        disabled (bool):
        admin (bool): Whether this key is an admin credential: it may reach the admin-gated surfaces (/v1/keys CRUD and
            /v1/settings/defaults), exactly like the admin env key (MEMINI_API_KEY). A self-guard still applies — an admin
            key cannot demote, disable, or delete itself over this API.
        read_only (bool): Whether this key is a read-only credential: it may issue reads (GET/HEAD, plus the read-shaped
            POSTs /v1/search, /v1/answer and /v1/handshake) and every mutating request is refused with 403, across both the
            REST and MCP surfaces. Independent of admin — an admin key that is also read_only may enumerate keys but not
            change them. Note this bounds what the key may CHANGE, not what it may SEE: a read-only key can still name any
            namespace and read it.
        source (ApiKeySource): Where the key is stored: "db" is a row in the api_keys table (mutable via this API);
            "file" comes from MEMINI_API_KEYS_FILE, loaded once at boot and immutable through this API — update/rotate/
            delete all reject a "file" key with 409.
        secret (str): The plaintext credential, shown exactly once, here — it is never stored (only its SHA-256 hash is)
            and cannot be recovered or displayed again.
        home (str | Unset): Bound home namespace; omitted/empty means unbound.
        default_namespace (str | Unset): Namespace applied when a request presents this key with no explicit X-Memini-
            Namespace header.
        created_at (datetime.datetime | Unset): Omitted for a source=file key: MEMINI_API_KEYS_FILE entries carry no
            creation timestamp (the file is the source of truth, not a database row) — always present for source=db.
        namespaces (list[str] | Unset): The key's namespace allowlist: when present the key may only address namespaces
            equal to or below one of these entries (plus its bound home). Omitted when the key is not restricted, which is
            the default.
        settings (ClientSettings | Unset): Behavioral/injection settings, resolved by merging built-in defaults with any
            server global defaults and any per-key override. Every field is optional in the schema — absent means "inherit
            from the next layer down" — but a fully resolved ClientSettings (as returned by /v1/handshake, /v1/self, and GET
            /v1/settings/defaults) always carries every field.
    """

    name: str
    disabled: bool
    admin: bool
    read_only: bool
    source: ApiKeySource
    secret: str
    home: str | Unset = UNSET
    default_namespace: str | Unset = UNSET
    created_at: datetime.datetime | Unset = UNSET
    namespaces: list[str] | Unset = UNSET
    settings: ClientSettings | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        name = self.name

        disabled = self.disabled

        admin = self.admin

        read_only = self.read_only

        source = self.source.value

        secret = self.secret

        home = self.home

        default_namespace = self.default_namespace

        created_at: str | Unset = UNSET
        if not isinstance(self.created_at, Unset):
            created_at = self.created_at.isoformat()

        namespaces: list[str] | Unset = UNSET
        if not isinstance(self.namespaces, Unset):
            namespaces = self.namespaces

        settings: dict[str, Any] | Unset = UNSET
        if not isinstance(self.settings, Unset):
            settings = self.settings.to_dict()

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "name": name,
                "disabled": disabled,
                "admin": admin,
                "read_only": read_only,
                "source": source,
                "secret": secret,
            }
        )
        if home is not UNSET:
            field_dict["home"] = home
        if default_namespace is not UNSET:
            field_dict["default_namespace"] = default_namespace
        if created_at is not UNSET:
            field_dict["created_at"] = created_at
        if namespaces is not UNSET:
            field_dict["namespaces"] = namespaces
        if settings is not UNSET:
            field_dict["settings"] = settings

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.client_settings import ClientSettings  # noqa: PLC0415

        d = dict(src_dict)
        name = d.pop("name")

        disabled = d.pop("disabled")

        admin = d.pop("admin")

        read_only = d.pop("read_only")

        source = ApiKeySource(d.pop("source"))

        secret = d.pop("secret")

        home = d.pop("home", UNSET)

        default_namespace = d.pop("default_namespace", UNSET)

        _created_at = d.pop("created_at", UNSET)
        created_at: datetime.datetime | Unset
        if isinstance(_created_at, Unset):
            created_at = UNSET
        else:
            created_at = datetime.datetime.fromisoformat(_created_at)

        namespaces = cast(list[str], d.pop("namespaces", UNSET))

        _settings = d.pop("settings", UNSET)
        settings: ClientSettings | Unset
        if isinstance(_settings, Unset):
            settings = UNSET
        else:
            settings = ClientSettings.from_dict(_settings)

        api_key_with_secret = cls(
            name=name,
            disabled=disabled,
            admin=admin,
            read_only=read_only,
            source=source,
            secret=secret,
            home=home,
            default_namespace=default_namespace,
            created_at=created_at,
            namespaces=namespaces,
            settings=settings,
        )

        api_key_with_secret.additional_properties = d
        return api_key_with_secret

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
