from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.handshake_response_settings_sources_additional_property import (
    HandshakeResponseSettingsSourcesAdditionalProperty,
)

T = TypeVar("T", bound="HandshakeResponseSettingsSources")


@_attrs_define
class HandshakeResponseSettingsSources:
    """Per-field provenance for `settings`, keyed by the same field names."""

    additional_properties: dict[str, HandshakeResponseSettingsSourcesAdditionalProperty] = _attrs_field(
        init=False, factory=dict
    )

    def to_dict(self) -> dict[str, Any]:

        field_dict: dict[str, Any] = {}
        for prop_name, prop in self.additional_properties.items():
            field_dict[prop_name] = prop.value

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        handshake_response_settings_sources = cls()

        additional_properties = {}
        for prop_name, prop_dict in d.items():
            additional_property = HandshakeResponseSettingsSourcesAdditionalProperty(prop_dict)

            additional_properties[prop_name] = additional_property

        handshake_response_settings_sources.additional_properties = additional_properties
        return handshake_response_settings_sources

    @property
    def additional_keys(self) -> list[str]:
        return list(self.additional_properties.keys())

    def __getitem__(self, key: str) -> HandshakeResponseSettingsSourcesAdditionalProperty:
        return self.additional_properties[key]

    def __setitem__(self, key: str, value: HandshakeResponseSettingsSourcesAdditionalProperty) -> None:
        self.additional_properties[key] = value

    def __delitem__(self, key: str) -> None:
        del self.additional_properties[key]

    def __contains__(self, key: str) -> bool:
        return key in self.additional_properties
