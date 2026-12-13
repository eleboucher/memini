from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.scored_memory import ScoredMemory


T = TypeVar("T", bound="SearchResponse")


@_attrs_define
class SearchResponse:
    """
    Attributes:
        results (list[ScoredMemory]):
        degraded (str | Unset): Set when this search returned less than the full corpus. "keyword_only" means the query
            embed failed or timed out and the search fell back to keyword-only matching. "partial" means one or more read-
            set namespaces were unreachable and were skipped (the namespace you asked about is never among them — losing it
            fails the request instead). "rerank_unavailable" means a reranker with a relevance gate
            (MEMINI_RERANK_MIN_SCORE) failed or timed out, so the results were withheld: empty here does not mean nothing
            matched. Omitted on a healthy search.
        note (str | Unset): Human-readable explanation of `degraded`; omitted alongside it on a healthy search.
        omitted (int | Unset): Results dropped by the request's `max_tokens` budget. Absent — never an explicit 0 — when
            no budget was set or everything fit, so its presence always means the server trimmed the tail.
    """

    results: list[ScoredMemory]
    degraded: str | Unset = UNSET
    note: str | Unset = UNSET
    omitted: int | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        results = []
        for results_item_data in self.results:
            results_item = results_item_data.to_dict()
            results.append(results_item)

        degraded = self.degraded

        note = self.note

        omitted = self.omitted

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "results": results,
            }
        )
        if degraded is not UNSET:
            field_dict["degraded"] = degraded
        if note is not UNSET:
            field_dict["note"] = note
        if omitted is not UNSET:
            field_dict["omitted"] = omitted

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.scored_memory import ScoredMemory  # noqa: PLC0415

        d = dict(src_dict)
        results = []
        _results = d.pop("results")
        for results_item_data in _results:
            results_item = ScoredMemory.from_dict(results_item_data)

            results.append(results_item)

        degraded = d.pop("degraded", UNSET)

        note = d.pop("note", UNSET)

        omitted = d.pop("omitted", UNSET)

        search_response = cls(
            results=results,
            degraded=degraded,
            note=note,
            omitted=omitted,
        )

        search_response.additional_properties = d
        return search_response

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
