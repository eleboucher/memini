from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.renamespace_report_targets import RenamespaceReportTargets


T = TypeVar("T", bound="RenamespaceReport")


@_attrs_define
class RenamespaceReport:
    """
    Attributes:
        moved (int | Unset): Number of memories moved.
        targets (RenamespaceReportTargets | Unset): Memories moved into each destination namespace.
        skipped (int | Unset): Memories left in place (no grouping key, or already in place).
        dry_run (bool | Unset): Whether this was a dry run.
    """

    moved: int | Unset = UNSET
    targets: RenamespaceReportTargets | Unset = UNSET
    skipped: int | Unset = UNSET
    dry_run: bool | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        moved = self.moved

        targets: dict[str, Any] | Unset = UNSET
        if not isinstance(self.targets, Unset):
            targets = self.targets.to_dict()

        skipped = self.skipped

        dry_run = self.dry_run

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update({})
        if moved is not UNSET:
            field_dict["moved"] = moved
        if targets is not UNSET:
            field_dict["targets"] = targets
        if skipped is not UNSET:
            field_dict["skipped"] = skipped
        if dry_run is not UNSET:
            field_dict["dry_run"] = dry_run

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.renamespace_report_targets import RenamespaceReportTargets  # noqa: PLC0415

        d = dict(src_dict)
        moved = d.pop("moved", UNSET)

        _targets = d.pop("targets", UNSET)
        targets: RenamespaceReportTargets | Unset
        if isinstance(_targets, Unset):
            targets = UNSET
        else:
            targets = RenamespaceReportTargets.from_dict(_targets)

        skipped = d.pop("skipped", UNSET)

        dry_run = d.pop("dry_run", UNSET)

        renamespace_report = cls(
            moved=moved,
            targets=targets,
            skipped=skipped,
            dry_run=dry_run,
        )

        renamespace_report.additional_properties = d
        return renamespace_report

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
