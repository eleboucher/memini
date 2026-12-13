from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.activity_memory_filtered import ActivityMemoryFiltered
from ..models.tier import Tier
from ..types import UNSET, Unset

T = TypeVar("T", bound="ActivityMemory")


@_attrs_define
class ActivityMemory:
    """One memory as it appeared in an event — a snapshot taken at serve time, so a forgotten memory still renders — plus
    why it was there.

        Attributes:
            id (str):
            namespace (str): The memory's own namespace, which for a cascading recall may differ from the event's.
            summary (str):
            tier (Tier):
            rank (int | Unset): 1-based position the memory was served at; absent when not applicable.
            score (float | Unset): Composite relevance score it was served with; recall only.
            section (str | Unset): Which briefing section it appeared under; briefing only.
            injected (bool | Unset): The served→injected join's verdict, on a recall event's memories: true when a client
                injection-telemetry report (POST /v1/activity/injected) named this memory as actually reaching model context,
                false when a report covered the recall but omitted it (the client suppressed it). ABSENT when no report covered
                the serve — absent means unknown, so old data and non-reporting integrations render unchanged; only a report
                ever yields false.
            filtered (ActivityMemoryFiltered | Unset): Present when the recall dropped this hit from its response but still
                logged it — "rank_floor" when the per-call min_rank_score composite floor cut it. Absent on a served hit. Lets
                the feed dim what was filtered instead of hiding it; recall only.
    """

    id: str
    namespace: str
    summary: str
    tier: Tier
    rank: int | Unset = UNSET
    score: float | Unset = UNSET
    section: str | Unset = UNSET
    injected: bool | Unset = UNSET
    filtered: ActivityMemoryFiltered | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        id = self.id

        namespace = self.namespace

        summary = self.summary

        tier = self.tier.value

        rank = self.rank

        score = self.score

        section = self.section

        injected = self.injected

        filtered: str | Unset = UNSET
        if not isinstance(self.filtered, Unset):
            filtered = self.filtered.value

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "id": id,
                "namespace": namespace,
                "summary": summary,
                "tier": tier,
            }
        )
        if rank is not UNSET:
            field_dict["rank"] = rank
        if score is not UNSET:
            field_dict["score"] = score
        if section is not UNSET:
            field_dict["section"] = section
        if injected is not UNSET:
            field_dict["injected"] = injected
        if filtered is not UNSET:
            field_dict["filtered"] = filtered

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        id = d.pop("id")

        namespace = d.pop("namespace")

        summary = d.pop("summary")

        tier = Tier(d.pop("tier"))

        rank = d.pop("rank", UNSET)

        score = d.pop("score", UNSET)

        section = d.pop("section", UNSET)

        injected = d.pop("injected", UNSET)

        _filtered = d.pop("filtered", UNSET)
        filtered: ActivityMemoryFiltered | Unset
        if isinstance(_filtered, Unset):
            filtered = UNSET
        else:
            filtered = ActivityMemoryFiltered(_filtered)

        activity_memory = cls(
            id=id,
            namespace=namespace,
            summary=summary,
            tier=tier,
            rank=rank,
            score=score,
            section=section,
            injected=injected,
            filtered=filtered,
        )

        activity_memory.additional_properties = d
        return activity_memory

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
