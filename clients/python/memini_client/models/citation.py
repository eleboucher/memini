from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

T = TypeVar("T", bound="Citation")


@_attrs_define
class Citation:
    """
    Attributes:
        path (str): Repository-relative path. No leading slash, no '..' segment.
        line_start (int | Unset):
        line_end (int | Unset):
        symbol (str | Unset):
        quote (str | Unset):
    """

    path: str
    line_start: int | Unset = UNSET
    line_end: int | Unset = UNSET
    symbol: str | Unset = UNSET
    quote: str | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        path = self.path

        line_start = self.line_start

        line_end = self.line_end

        symbol = self.symbol

        quote = self.quote

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "path": path,
            }
        )
        if line_start is not UNSET:
            field_dict["line_start"] = line_start
        if line_end is not UNSET:
            field_dict["line_end"] = line_end
        if symbol is not UNSET:
            field_dict["symbol"] = symbol
        if quote is not UNSET:
            field_dict["quote"] = quote

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        path = d.pop("path")

        line_start = d.pop("line_start", UNSET)

        line_end = d.pop("line_end", UNSET)

        symbol = d.pop("symbol", UNSET)

        quote = d.pop("quote", UNSET)

        citation = cls(
            path=path,
            line_start=line_start,
            line_end=line_end,
            symbol=symbol,
            quote=quote,
        )

        citation.additional_properties = d
        return citation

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
