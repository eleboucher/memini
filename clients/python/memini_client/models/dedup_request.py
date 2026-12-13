from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.tier import Tier
from ..types import UNSET, Unset

T = TypeVar("T", bound="DedupRequest")


@_attrs_define
class DedupRequest:
    """Optional knobs for one dedup pass. The zero value uses the production
    defaults (similarity 0.85, cluster size ≥ 2, all tiers, 20 neighbours
    per anchor, dry_run false), scoped to the request's namespace.

        Attributes:
            similarity (float | Unset): Cosine-like threshold for cluster membership. Higher = stricter
                (fewer, tighter clusters). 0 falls back to 0.85.
            min_cluster_size (int | Unset): Smallest cluster acted on. 0 falls back to 2.
            tiers (list[Tier] | Unset): Restrict the pass to these tiers; empty means all.
            neighbours_per_anchor (int | Unset): Per-anchor vector-search fan-out. 0 falls back to 20.
            all_namespaces (bool | Unset): Run the pass over every namespace instead of just the request's
                namespace. Defaults to false (scope to the request namespace).
            dry_run (bool | Unset): Report what would happen without tombstoning anything.
    """

    similarity: float | Unset = UNSET
    min_cluster_size: int | Unset = UNSET
    tiers: list[Tier] | Unset = UNSET
    neighbours_per_anchor: int | Unset = UNSET
    all_namespaces: bool | Unset = UNSET
    dry_run: bool | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        similarity = self.similarity

        min_cluster_size = self.min_cluster_size

        tiers: list[str] | Unset = UNSET
        if not isinstance(self.tiers, Unset):
            tiers = []
            for tiers_item_data in self.tiers:
                tiers_item = tiers_item_data.value
                tiers.append(tiers_item)

        neighbours_per_anchor = self.neighbours_per_anchor

        all_namespaces = self.all_namespaces

        dry_run = self.dry_run

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update({})
        if similarity is not UNSET:
            field_dict["similarity"] = similarity
        if min_cluster_size is not UNSET:
            field_dict["min_cluster_size"] = min_cluster_size
        if tiers is not UNSET:
            field_dict["tiers"] = tiers
        if neighbours_per_anchor is not UNSET:
            field_dict["neighbours_per_anchor"] = neighbours_per_anchor
        if all_namespaces is not UNSET:
            field_dict["all_namespaces"] = all_namespaces
        if dry_run is not UNSET:
            field_dict["dry_run"] = dry_run

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        similarity = d.pop("similarity", UNSET)

        min_cluster_size = d.pop("min_cluster_size", UNSET)

        _tiers = d.pop("tiers", UNSET)
        tiers: list[Tier] | Unset = UNSET
        if _tiers is not UNSET:
            tiers = []
            for tiers_item_data in _tiers:
                tiers_item = Tier(tiers_item_data)

                tiers.append(tiers_item)

        neighbours_per_anchor = d.pop("neighbours_per_anchor", UNSET)

        all_namespaces = d.pop("all_namespaces", UNSET)

        dry_run = d.pop("dry_run", UNSET)

        dedup_request = cls(
            similarity=similarity,
            min_cluster_size=min_cluster_size,
            tiers=tiers,
            neighbours_per_anchor=neighbours_per_anchor,
            all_namespaces=all_namespaces,
            dry_run=dry_run,
        )

        dedup_request.additional_properties = d
        return dedup_request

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
