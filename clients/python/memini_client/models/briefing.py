from __future__ import annotations

from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.briefing_child import BriefingChild
    from ..models.briefing_item import BriefingItem
    from ..models.handoff_pointer import HandoffPointer


T = TypeVar("T", bound="Briefing")


@_attrs_define
class Briefing:
    """
    Attributes:
        namespace (str):
        degraded (list[str] | Unset): Read-set namespaces that could not be loaded and were skipped, so a caller can
            distinguish an empty section from an unreachable one. The briefed namespace itself never appears here: losing it
            fails the request rather than degrading it. Omitted on a healthy briefing.
        scope_header (None | str | Unset): A human-readable one-line summary of which namespaces this briefing drew from
            (its resolved read set scope), e.g. "Scope: acme/phoenix/api ← acme/phoenix(3) ← acme(4) ← personal(2), +1 link"
            — primary first, then each cascade leg that contributed durable memories (nearest ancestor first, home last,
            counts per leg), then a "+K link(s)" suffix for contributing links.
        facts (list[BriefingItem] | Unset): Durable semantic facts, highest-retention first.
        procedures (list[BriefingItem] | Unset): Procedural how-to memories, highest-retention first.
        recent (list[BriefingItem] | Unset): Recent episodic activity, newest first.
        pinned (list[BriefingItem] | Unset): Pinned memories (any tier).
        handoffs (list[HandoffPointer] | Unset): The session handoff waiting in each slot of the briefed namespace, one
            entry per slot, ordered by slot name. A pointer only — never the prompt text, which runs to hundreds of lines
            and is fetched on demand with GET /v1/memories/{id}. Drawn from the briefed namespace alone, never the
            ancestor/link cascade: a handoff says where THIS project's work stands. Exempt from the `max_tokens` budget,
            which never drops a pointer. Omitted when no slot holds one.
        children (list[BriefingChild] | None | Unset): Direct-child namespace rollups (one segment deeper than the
            briefed namespace), each aggregating its whole subtree: all-tier live total plus up to 3 pinned and 3 recent-
            durable highlight memories. Ordered by most-recent write, capped at 10 children; omitted at a leaf namespace.
        omitted (int | Unset): Total items dropped across the four sections by the request's `max_tokens` budget. Absent
            — never an explicit 0 — when no budget was set or everything fit.
    """

    namespace: str
    degraded: list[str] | Unset = UNSET
    scope_header: None | str | Unset = UNSET
    facts: list[BriefingItem] | Unset = UNSET
    procedures: list[BriefingItem] | Unset = UNSET
    recent: list[BriefingItem] | Unset = UNSET
    pinned: list[BriefingItem] | Unset = UNSET
    handoffs: list[HandoffPointer] | Unset = UNSET
    children: list[BriefingChild] | None | Unset = UNSET
    omitted: int | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        namespace = self.namespace

        degraded: list[str] | Unset = UNSET
        if not isinstance(self.degraded, Unset):
            degraded = self.degraded

        scope_header: None | str | Unset
        if isinstance(self.scope_header, Unset):
            scope_header = UNSET
        else:
            scope_header = self.scope_header

        facts: list[dict[str, Any]] | Unset = UNSET
        if not isinstance(self.facts, Unset):
            facts = []
            for facts_item_data in self.facts:
                facts_item = facts_item_data.to_dict()
                facts.append(facts_item)

        procedures: list[dict[str, Any]] | Unset = UNSET
        if not isinstance(self.procedures, Unset):
            procedures = []
            for procedures_item_data in self.procedures:
                procedures_item = procedures_item_data.to_dict()
                procedures.append(procedures_item)

        recent: list[dict[str, Any]] | Unset = UNSET
        if not isinstance(self.recent, Unset):
            recent = []
            for recent_item_data in self.recent:
                recent_item = recent_item_data.to_dict()
                recent.append(recent_item)

        pinned: list[dict[str, Any]] | Unset = UNSET
        if not isinstance(self.pinned, Unset):
            pinned = []
            for pinned_item_data in self.pinned:
                pinned_item = pinned_item_data.to_dict()
                pinned.append(pinned_item)

        handoffs: list[dict[str, Any]] | Unset = UNSET
        if not isinstance(self.handoffs, Unset):
            handoffs = []
            for handoffs_item_data in self.handoffs:
                handoffs_item = handoffs_item_data.to_dict()
                handoffs.append(handoffs_item)

        children: list[dict[str, Any]] | None | Unset
        if isinstance(self.children, Unset):
            children = UNSET
        elif isinstance(self.children, list):
            children = []
            for children_type_0_item_data in self.children:
                children_type_0_item = children_type_0_item_data.to_dict()
                children.append(children_type_0_item)

        else:
            children = self.children

        omitted = self.omitted

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "namespace": namespace,
            }
        )
        if degraded is not UNSET:
            field_dict["degraded"] = degraded
        if scope_header is not UNSET:
            field_dict["scope_header"] = scope_header
        if facts is not UNSET:
            field_dict["facts"] = facts
        if procedures is not UNSET:
            field_dict["procedures"] = procedures
        if recent is not UNSET:
            field_dict["recent"] = recent
        if pinned is not UNSET:
            field_dict["pinned"] = pinned
        if handoffs is not UNSET:
            field_dict["handoffs"] = handoffs
        if children is not UNSET:
            field_dict["children"] = children
        if omitted is not UNSET:
            field_dict["omitted"] = omitted

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.briefing_child import BriefingChild  # noqa: PLC0415
        from ..models.briefing_item import BriefingItem  # noqa: PLC0415
        from ..models.handoff_pointer import HandoffPointer  # noqa: PLC0415

        d = dict(src_dict)
        namespace = d.pop("namespace")

        degraded = cast(list[str], d.pop("degraded", UNSET))

        def _parse_scope_header(data: object) -> None | str | Unset:
            if data is None:
                return data
            if isinstance(data, Unset):
                return data
            return cast(None | str | Unset, data)

        scope_header = _parse_scope_header(d.pop("scope_header", UNSET))

        _facts = d.pop("facts", UNSET)
        facts: list[BriefingItem] | Unset = UNSET
        if _facts is not UNSET:
            facts = []
            for facts_item_data in _facts:
                facts_item = BriefingItem.from_dict(facts_item_data)

                facts.append(facts_item)

        _procedures = d.pop("procedures", UNSET)
        procedures: list[BriefingItem] | Unset = UNSET
        if _procedures is not UNSET:
            procedures = []
            for procedures_item_data in _procedures:
                procedures_item = BriefingItem.from_dict(procedures_item_data)

                procedures.append(procedures_item)

        _recent = d.pop("recent", UNSET)
        recent: list[BriefingItem] | Unset = UNSET
        if _recent is not UNSET:
            recent = []
            for recent_item_data in _recent:
                recent_item = BriefingItem.from_dict(recent_item_data)

                recent.append(recent_item)

        _pinned = d.pop("pinned", UNSET)
        pinned: list[BriefingItem] | Unset = UNSET
        if _pinned is not UNSET:
            pinned = []
            for pinned_item_data in _pinned:
                pinned_item = BriefingItem.from_dict(pinned_item_data)

                pinned.append(pinned_item)

        _handoffs = d.pop("handoffs", UNSET)
        handoffs: list[HandoffPointer] | Unset = UNSET
        if _handoffs is not UNSET:
            handoffs = []
            for handoffs_item_data in _handoffs:
                handoffs_item = HandoffPointer.from_dict(handoffs_item_data)

                handoffs.append(handoffs_item)

        def _parse_children(data: object) -> list[BriefingChild] | None | Unset:
            if data is None:
                return data
            if isinstance(data, Unset):
                return data
            try:
                if not isinstance(data, list):
                    raise TypeError()
                children_type_0 = []
                _children_type_0 = data
                for children_type_0_item_data in _children_type_0:
                    children_type_0_item = BriefingChild.from_dict(children_type_0_item_data)

                    children_type_0.append(children_type_0_item)

                return children_type_0
            except (TypeError, ValueError, AttributeError, KeyError):
                pass
            return cast(list[BriefingChild] | None | Unset, data)

        children = _parse_children(d.pop("children", UNSET))

        omitted = d.pop("omitted", UNSET)

        briefing = cls(
            namespace=namespace,
            degraded=degraded,
            scope_header=scope_header,
            facts=facts,
            procedures=procedures,
            recent=recent,
            pinned=pinned,
            handoffs=handoffs,
            children=children,
            omitted=omitted,
        )

        briefing.additional_properties = d
        return briefing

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
