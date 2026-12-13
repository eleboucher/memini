from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

T = TypeVar("T", bound="InjectedSuppressed")


@_attrs_define
class InjectedSuppressed:
    """Per-reason counts of served memories the client's local gates held back from injection. Omitted reasons mean "none
    reported".

        Attributes:
            seen (int | Unset): Already injected this session (dedupe).
            cooldown (int | Unset): Inside the injection cooldown window.
            budget (int | Unset): Over the token/char budget for the surface.
            unchanged (int | Unset): Byte-identical to what was already injected.
            score (int | Unset): Below the client's score floor.
    """

    seen: int | Unset = UNSET
    cooldown: int | Unset = UNSET
    budget: int | Unset = UNSET
    unchanged: int | Unset = UNSET
    score: int | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        seen = self.seen

        cooldown = self.cooldown

        budget = self.budget

        unchanged = self.unchanged

        score = self.score

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update({})
        if seen is not UNSET:
            field_dict["seen"] = seen
        if cooldown is not UNSET:
            field_dict["cooldown"] = cooldown
        if budget is not UNSET:
            field_dict["budget"] = budget
        if unchanged is not UNSET:
            field_dict["unchanged"] = unchanged
        if score is not UNSET:
            field_dict["score"] = score

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        seen = d.pop("seen", UNSET)

        cooldown = d.pop("cooldown", UNSET)

        budget = d.pop("budget", UNSET)

        unchanged = d.pop("unchanged", UNSET)

        score = d.pop("score", UNSET)

        injected_suppressed = cls(
            seen=seen,
            cooldown=cooldown,
            budget=budget,
            unchanged=unchanged,
            score=score,
        )

        injected_suppressed.additional_properties = d
        return injected_suppressed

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
