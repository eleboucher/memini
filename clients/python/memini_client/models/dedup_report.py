from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.cluster_action import ClusterAction


T = TypeVar("T", bound="DedupReport")


@_attrs_define
class DedupReport:
    """
    Attributes:
        namespaces (int):
        memories_seen (int):
        clusters_found (int):
        tombstoned (int):
        dry_run (bool):
        actions (list[ClusterAction] | Unset): Per-cluster representative selection. Omitted when no clusters were
            found.
    """

    namespaces: int
    memories_seen: int
    clusters_found: int
    tombstoned: int
    dry_run: bool
    actions: list[ClusterAction] | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        namespaces = self.namespaces

        memories_seen = self.memories_seen

        clusters_found = self.clusters_found

        tombstoned = self.tombstoned

        dry_run = self.dry_run

        actions: list[dict[str, Any]] | Unset = UNSET
        if not isinstance(self.actions, Unset):
            actions = []
            for actions_item_data in self.actions:
                actions_item = actions_item_data.to_dict()
                actions.append(actions_item)

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "namespaces": namespaces,
                "memories_seen": memories_seen,
                "clusters_found": clusters_found,
                "tombstoned": tombstoned,
                "dry_run": dry_run,
            }
        )
        if actions is not UNSET:
            field_dict["actions"] = actions

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.cluster_action import ClusterAction  # noqa: PLC0415

        d = dict(src_dict)
        namespaces = d.pop("namespaces")

        memories_seen = d.pop("memories_seen")

        clusters_found = d.pop("clusters_found")

        tombstoned = d.pop("tombstoned")

        dry_run = d.pop("dry_run")

        _actions = d.pop("actions", UNSET)
        actions: list[ClusterAction] | Unset = UNSET
        if _actions is not UNSET:
            actions = []
            for actions_item_data in _actions:
                actions_item = ClusterAction.from_dict(actions_item_data)

                actions.append(actions_item)

        dedup_report = cls(
            namespaces=namespaces,
            memories_seen=memories_seen,
            clusters_found=clusters_found,
            tombstoned=tombstoned,
            dry_run=dry_run,
            actions=actions,
        )

        dedup_report.additional_properties = d
        return dedup_report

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
