from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.write_notice_code import WriteNoticeCode

T = TypeVar("T", bound="WriteNotice")


@_attrs_define
class WriteNotice:
    """Optional. Returned in the notices list of a POST /v1/memories response when a character cap acted on the write.

    Attributes:
        code (WriteNoticeCode): embed_truncated: the content exceeds the embedder's per-item limit and only its leading
            part is embedded. unclassified_working: no tier was given and the content was over the auto-classify limit.
        message (str): Human-readable explanation naming the limit that applied.
    """

    code: WriteNoticeCode
    message: str
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        code = self.code.value

        message = self.message

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "code": code,
                "message": message,
            }
        )

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        code = WriteNoticeCode(d.pop("code"))

        message = d.pop("message")

        write_notice = cls(
            code=code,
            message=message,
        )

        write_notice.additional_properties = d
        return write_notice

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
