from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.handshake_response_namespace_source import HandshakeResponseNamespaceSource
from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.caller_identity import CallerIdentity
    from ..models.client_settings import ClientSettings
    from ..models.handshake_response_pin import HandshakeResponsePin
    from ..models.handshake_response_server import HandshakeResponseServer
    from ..models.handshake_response_settings_sources import HandshakeResponseSettingsSources
    from ..models.read_set_entry_item import ReadSetEntryItem


T = TypeVar("T", bound="HandshakeResponse")


@_attrs_define
class HandshakeResponse:
    """
    Attributes:
        namespace (str): The resolved namespace this caller should use for every subsequent request.
        namespace_source (HandshakeResponseNamespaceSource): Which rule resolved `namespace`, highest precedence first.
        identity (CallerIdentity): Who the request authenticated as, independent of any resolved namespace.
        settings (ClientSettings): Behavioral/injection settings, resolved by merging built-in defaults with any server
            global defaults and any per-key override. Every field is optional in the schema — absent means "inherit from the
            next layer down" — but a fully resolved ClientSettings (as returned by /v1/handshake, /v1/self, and GET
            /v1/settings/defaults) always carries every field.
        settings_sources (HandshakeResponseSettingsSources): Per-field provenance for `settings`, keyed by the same
            field names.
        read_set (list[ReadSetEntryItem]): The read set `namespace` resolves to (same shape as GET
            /v1/namespaces/readset).
        server (HandshakeResponseServer):
        pin (HandshakeResponsePin | Unset): Present only when namespace_source is "pin".
    """

    namespace: str
    namespace_source: HandshakeResponseNamespaceSource
    identity: CallerIdentity
    settings: ClientSettings
    settings_sources: HandshakeResponseSettingsSources
    read_set: list[ReadSetEntryItem]
    server: HandshakeResponseServer
    pin: HandshakeResponsePin | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        namespace = self.namespace

        namespace_source = self.namespace_source.value

        identity = self.identity.to_dict()

        settings = self.settings.to_dict()

        settings_sources = self.settings_sources.to_dict()

        read_set = []
        for read_set_item_data in self.read_set:
            read_set_item = read_set_item_data.to_dict()
            read_set.append(read_set_item)

        server = self.server.to_dict()

        pin: dict[str, Any] | Unset = UNSET
        if not isinstance(self.pin, Unset):
            pin = self.pin.to_dict()

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "namespace": namespace,
                "namespace_source": namespace_source,
                "identity": identity,
                "settings": settings,
                "settings_sources": settings_sources,
                "read_set": read_set,
                "server": server,
            }
        )
        if pin is not UNSET:
            field_dict["pin"] = pin

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.caller_identity import CallerIdentity  # noqa: PLC0415
        from ..models.client_settings import ClientSettings  # noqa: PLC0415
        from ..models.handshake_response_pin import HandshakeResponsePin  # noqa: PLC0415
        from ..models.handshake_response_server import HandshakeResponseServer  # noqa: PLC0415
        from ..models.handshake_response_settings_sources import HandshakeResponseSettingsSources  # noqa: PLC0415
        from ..models.read_set_entry_item import ReadSetEntryItem  # noqa: PLC0415

        d = dict(src_dict)
        namespace = d.pop("namespace")

        namespace_source = HandshakeResponseNamespaceSource(d.pop("namespace_source"))

        identity = CallerIdentity.from_dict(d.pop("identity"))

        settings = ClientSettings.from_dict(d.pop("settings"))

        settings_sources = HandshakeResponseSettingsSources.from_dict(d.pop("settings_sources"))

        read_set = []
        _read_set = d.pop("read_set")
        for read_set_item_data in _read_set:
            read_set_item = ReadSetEntryItem.from_dict(read_set_item_data)

            read_set.append(read_set_item)

        server = HandshakeResponseServer.from_dict(d.pop("server"))

        _pin = d.pop("pin", UNSET)
        pin: HandshakeResponsePin | Unset
        if isinstance(_pin, Unset):
            pin = UNSET
        else:
            pin = HandshakeResponsePin.from_dict(_pin)

        handshake_response = cls(
            namespace=namespace,
            namespace_source=namespace_source,
            identity=identity,
            settings=settings,
            settings_sources=settings_sources,
            read_set=read_set,
            server=server,
            pin=pin,
        )

        handshake_response.additional_properties = d
        return handshake_response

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
