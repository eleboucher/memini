from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.memory import Memory


T = TypeVar("T", bound="ScoredMemory")


@_attrs_define
class ScoredMemory:
    """
    Attributes:
        memory (Memory):
        score (float):
        raw_score (float | Unset): The memory's vector similarity to the query as the store reported it, before
            normalisation, fusion and re-ranking. Unlike `score` it does not depend on the other candidates. Omitted when
            the hit has no vector score: a keyword-only match, or a result added by include_linked.
        from_ (str | Unset): Read-set provenance beyond memory.namespace: omitted for a hit from the request (primary)
            namespace — the common case, no annotation needed — the ancestor/home namespace name itself for those two
            origins ("acme", "personal/kit"), and a prefixed form for a stored link or an explicit per-call namespace
            ("link:shared/golang", "call:acme/other"). Only populated when the read drew from a resolved read set
            (recall/answer); omitted otherwise.
        rerank_truncated (bool | Unset): Present (true) only when a reranker judged this hit on a truncated prefix of
            its text, so its position may not reflect the whole memory. Omitted otherwise.
    """

    memory: Memory
    score: float
    raw_score: float | Unset = UNSET
    from_: str | Unset = UNSET
    rerank_truncated: bool | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        memory = self.memory.to_dict()

        score = self.score

        raw_score = self.raw_score

        from_ = self.from_

        rerank_truncated = self.rerank_truncated

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "memory": memory,
                "score": score,
            }
        )
        if raw_score is not UNSET:
            field_dict["raw_score"] = raw_score
        if from_ is not UNSET:
            field_dict["from"] = from_
        if rerank_truncated is not UNSET:
            field_dict["rerank_truncated"] = rerank_truncated

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.memory import Memory  # noqa: PLC0415

        d = dict(src_dict)
        memory = Memory.from_dict(d.pop("memory"))

        score = d.pop("score")

        raw_score = d.pop("raw_score", UNSET)

        from_ = d.pop("from", UNSET)

        rerank_truncated = d.pop("rerank_truncated", UNSET)

        scored_memory = cls(
            memory=memory,
            score=score,
            raw_score=raw_score,
            from_=from_,
            rerank_truncated=rerank_truncated,
        )

        scored_memory.additional_properties = d
        return scored_memory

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
