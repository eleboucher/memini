from __future__ import annotations

import datetime
from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.stats_by_memory_type import StatsByMemoryType
    from ..models.stats_by_tier import StatsByTier


T = TypeVar("T", bound="Stats")


@_attrs_define
class Stats:
    """
    Attributes:
        namespace (str):
        total (int): Live memories (excludes expired/superseded)
        by_tier (StatsByTier):
        expired (int):
        superseded (int):
        low_confidence_durable (int): Live durable memories whose decayed confidence is below the demote floor —
            reclaimable, uncorroborated debris.
        pending_embed (int): Live memories saved without a vector because the embedder was unreachable at write time.
            The repair worker re-embeds them and replays the write-time enrichment they missed, so a persistently nonzero
            value means the embedder is still down.
        total_accesses (int):
        avg_importance (float):
        by_memory_type (StatsByMemoryType | Unset): Live count per typed-extraction memory_type
            (decision/preference/problem).
        embed_stuck (int | Unset): Live memories whose repair exhausted its attempt ceiling. Unlike pending_embed these
            do not fix themselves on the next tick — they stay keyword-only until the sweeper re-arms them or an operator
            intervenes.
        last_write_at (datetime.datetime | None | Unset):
    """

    namespace: str
    total: int
    by_tier: StatsByTier
    expired: int
    superseded: int
    low_confidence_durable: int
    pending_embed: int
    total_accesses: int
    avg_importance: float
    by_memory_type: StatsByMemoryType | Unset = UNSET
    embed_stuck: int | Unset = UNSET
    last_write_at: datetime.datetime | None | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        namespace = self.namespace

        total = self.total

        by_tier = self.by_tier.to_dict()

        expired = self.expired

        superseded = self.superseded

        low_confidence_durable = self.low_confidence_durable

        pending_embed = self.pending_embed

        total_accesses = self.total_accesses

        avg_importance = self.avg_importance

        by_memory_type: dict[str, Any] | Unset = UNSET
        if not isinstance(self.by_memory_type, Unset):
            by_memory_type = self.by_memory_type.to_dict()

        embed_stuck = self.embed_stuck

        last_write_at: None | str | Unset
        if isinstance(self.last_write_at, Unset):
            last_write_at = UNSET
        elif isinstance(self.last_write_at, datetime.datetime):
            last_write_at = self.last_write_at.isoformat()
        else:
            last_write_at = self.last_write_at

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "namespace": namespace,
                "total": total,
                "by_tier": by_tier,
                "expired": expired,
                "superseded": superseded,
                "low_confidence_durable": low_confidence_durable,
                "pending_embed": pending_embed,
                "total_accesses": total_accesses,
                "avg_importance": avg_importance,
            }
        )
        if by_memory_type is not UNSET:
            field_dict["by_memory_type"] = by_memory_type
        if embed_stuck is not UNSET:
            field_dict["embed_stuck"] = embed_stuck
        if last_write_at is not UNSET:
            field_dict["last_write_at"] = last_write_at

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.stats_by_memory_type import StatsByMemoryType  # noqa: PLC0415
        from ..models.stats_by_tier import StatsByTier  # noqa: PLC0415

        d = dict(src_dict)
        namespace = d.pop("namespace")

        total = d.pop("total")

        by_tier = StatsByTier.from_dict(d.pop("by_tier"))

        expired = d.pop("expired")

        superseded = d.pop("superseded")

        low_confidence_durable = d.pop("low_confidence_durable")

        pending_embed = d.pop("pending_embed")

        total_accesses = d.pop("total_accesses")

        avg_importance = d.pop("avg_importance")

        _by_memory_type = d.pop("by_memory_type", UNSET)
        by_memory_type: StatsByMemoryType | Unset
        if isinstance(_by_memory_type, Unset):
            by_memory_type = UNSET
        else:
            by_memory_type = StatsByMemoryType.from_dict(_by_memory_type)

        embed_stuck = d.pop("embed_stuck", UNSET)

        def _parse_last_write_at(data: object) -> datetime.datetime | None | Unset:
            if data is None:
                return data
            if isinstance(data, Unset):
                return data
            try:
                if not isinstance(data, str):
                    raise TypeError()
                last_write_at_type_0 = datetime.datetime.fromisoformat(data)

                return last_write_at_type_0
            except (TypeError, ValueError, AttributeError, KeyError):
                pass
            return cast(datetime.datetime | None | Unset, data)

        last_write_at = _parse_last_write_at(d.pop("last_write_at", UNSET))

        stats = cls(
            namespace=namespace,
            total=total,
            by_tier=by_tier,
            expired=expired,
            superseded=superseded,
            low_confidence_durable=low_confidence_durable,
            pending_embed=pending_embed,
            total_accesses=total_accesses,
            avg_importance=avg_importance,
            by_memory_type=by_memory_type,
            embed_stuck=embed_stuck,
            last_write_at=last_write_at,
        )

        stats.additional_properties = d
        return stats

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
