from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.validate_request_reason import ValidateRequestReason
from ..models.validate_request_verdict import ValidateRequestVerdict
from ..types import UNSET, Unset

T = TypeVar("T", bound="ValidateRequest")


@_attrs_define
class ValidateRequest:
    """
    Attributes:
        verdict (ValidateRequestVerdict):
        reason (ValidateRequestReason | Unset): Required when verdict is invalid; not allowed otherwise.
        evidence (str | Unset):
    """

    verdict: ValidateRequestVerdict
    reason: ValidateRequestReason | Unset = UNSET
    evidence: str | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        verdict = self.verdict.value

        reason: str | Unset = UNSET
        if not isinstance(self.reason, Unset):
            reason = self.reason.value

        evidence = self.evidence

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "verdict": verdict,
            }
        )
        if reason is not UNSET:
            field_dict["reason"] = reason
        if evidence is not UNSET:
            field_dict["evidence"] = evidence

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        verdict = ValidateRequestVerdict(d.pop("verdict"))

        _reason = d.pop("reason", UNSET)
        reason: ValidateRequestReason | Unset
        if isinstance(_reason, Unset):
            reason = UNSET
        else:
            reason = ValidateRequestReason(_reason)

        evidence = d.pop("evidence", UNSET)

        validate_request = cls(
            verdict=verdict,
            reason=reason,
            evidence=evidence,
        )

        validate_request.additional_properties = d
        return validate_request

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
