from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.handshake_request_client import HandshakeRequestClient
    from ..models.handshake_request_project import HandshakeRequestProject


T = TypeVar("T", bound="HandshakeRequest")


@_attrs_define
class HandshakeRequest:
    """Client→server handshake input: what the client currently knows about the project and about itself.
    project.cwd_basename is the only field every caller can always supply (even a bare directory with no git repo);
    everything else sharpens the resolution.

        Attributes:
            project (HandshakeRequestProject):
            client (HandshakeRequestClient | Unset): Caller identification, for logging/diagnostics only.
    """

    project: HandshakeRequestProject
    client: HandshakeRequestClient | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        project = self.project.to_dict()

        client: dict[str, Any] | Unset = UNSET
        if not isinstance(self.client, Unset):
            client = self.client.to_dict()

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "project": project,
            }
        )
        if client is not UNSET:
            field_dict["client"] = client

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.handshake_request_client import HandshakeRequestClient  # noqa: PLC0415
        from ..models.handshake_request_project import HandshakeRequestProject  # noqa: PLC0415

        d = dict(src_dict)
        project = HandshakeRequestProject.from_dict(d.pop("project"))

        _client = d.pop("client", UNSET)
        client: HandshakeRequestClient | Unset
        if isinstance(_client, Unset):
            client = UNSET
        else:
            client = HandshakeRequestClient.from_dict(_client)

        handshake_request = cls(
            project=project,
            client=client,
        )

        handshake_request.additional_properties = d
        return handshake_request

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
