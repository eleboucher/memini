from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

if TYPE_CHECKING:
    from ..models.caller_identity import CallerIdentity
    from ..models.client_settings import ClientSettings
    from ..models.self_response_settings_sources import SelfResponseSettingsSources


T = TypeVar("T", bound="SelfResponse")


@_attrs_define
class SelfResponse:
    """
    Attributes:
        identity (CallerIdentity): Who the request authenticated as, independent of any resolved namespace.
        settings (ClientSettings): Behavioral/injection settings, resolved by merging built-in defaults with any server
            global defaults and any per-key override. Every field is optional in the schema — absent means "inherit from the
            next layer down" — but a fully resolved ClientSettings (as returned by /v1/handshake, /v1/self, and GET
            /v1/settings/defaults) always carries every field.
        settings_sources (SelfResponseSettingsSources): Per-field provenance for `settings`, keyed by the same field
            names.
    """

    identity: CallerIdentity
    settings: ClientSettings
    settings_sources: SelfResponseSettingsSources
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        identity = self.identity.to_dict()

        settings = self.settings.to_dict()

        settings_sources = self.settings_sources.to_dict()

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "identity": identity,
                "settings": settings,
                "settings_sources": settings_sources,
            }
        )

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.caller_identity import CallerIdentity  # noqa: PLC0415
        from ..models.client_settings import ClientSettings  # noqa: PLC0415
        from ..models.self_response_settings_sources import SelfResponseSettingsSources  # noqa: PLC0415

        d = dict(src_dict)
        identity = CallerIdentity.from_dict(d.pop("identity"))

        settings = ClientSettings.from_dict(d.pop("settings"))

        settings_sources = SelfResponseSettingsSources.from_dict(d.pop("settings_sources"))

        self_response = cls(
            identity=identity,
            settings=settings,
            settings_sources=settings_sources,
        )

        self_response.additional_properties = d
        return self_response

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
