from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.injected_report_surface import InjectedReportSurface
from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.injected_suppressed import InjectedSuppressed


T = TypeVar("T", bound="InjectedReport")


@_attrs_define
class InjectedReport:
    """One injection-telemetry beacon (POST /v1/activity/injected): what a hook actually injected into model context and
    what its local gates suppressed, reported after the serve. Memory ids are taken on faith — an unknown id is recorded
    as-is, never rejected.

        Attributes:
            surface (InjectedReportSurface): Which hook surface is reporting.
            session_id (str | Unset): The client session the injection happened in.
            source (str | Unset): Free-form client name (e.g. "claude-code").
            injected_ids (list[str] | Unset): Memory ids actually injected, in injection order. May be empty — a
                suppression-only report still records.
            injected_tokens_est (int | Unset): Client-side estimate of the tokens the injections consumed.
            injected_chars (int | Unset): Characters actually injected.
            suppressed (InjectedSuppressed | Unset): Per-reason counts of served memories the client's local gates held back
                from injection. Omitted reasons mean "none reported".
    """

    surface: InjectedReportSurface
    session_id: str | Unset = UNSET
    source: str | Unset = UNSET
    injected_ids: list[str] | Unset = UNSET
    injected_tokens_est: int | Unset = UNSET
    injected_chars: int | Unset = UNSET
    suppressed: InjectedSuppressed | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        surface = self.surface.value

        session_id = self.session_id

        source = self.source

        injected_ids: list[str] | Unset = UNSET
        if not isinstance(self.injected_ids, Unset):
            injected_ids = self.injected_ids

        injected_tokens_est = self.injected_tokens_est

        injected_chars = self.injected_chars

        suppressed: dict[str, Any] | Unset = UNSET
        if not isinstance(self.suppressed, Unset):
            suppressed = self.suppressed.to_dict()

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "surface": surface,
            }
        )
        if session_id is not UNSET:
            field_dict["session_id"] = session_id
        if source is not UNSET:
            field_dict["source"] = source
        if injected_ids is not UNSET:
            field_dict["injected_ids"] = injected_ids
        if injected_tokens_est is not UNSET:
            field_dict["injected_tokens_est"] = injected_tokens_est
        if injected_chars is not UNSET:
            field_dict["injected_chars"] = injected_chars
        if suppressed is not UNSET:
            field_dict["suppressed"] = suppressed

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.injected_suppressed import InjectedSuppressed  # noqa: PLC0415

        d = dict(src_dict)
        surface = InjectedReportSurface(d.pop("surface"))

        session_id = d.pop("session_id", UNSET)

        source = d.pop("source", UNSET)

        injected_ids = cast(list[str], d.pop("injected_ids", UNSET))

        injected_tokens_est = d.pop("injected_tokens_est", UNSET)

        injected_chars = d.pop("injected_chars", UNSET)

        _suppressed = d.pop("suppressed", UNSET)
        suppressed: InjectedSuppressed | Unset
        if isinstance(_suppressed, Unset):
            suppressed = UNSET
        else:
            suppressed = InjectedSuppressed.from_dict(_suppressed)

        injected_report = cls(
            surface=surface,
            session_id=session_id,
            source=source,
            injected_ids=injected_ids,
            injected_tokens_est=injected_tokens_est,
            injected_chars=injected_chars,
            suppressed=suppressed,
        )

        injected_report.additional_properties = d
        return injected_report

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
