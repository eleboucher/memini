from __future__ import annotations

import datetime
from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.activity_event_actor_kind import ActivityEventActorKind
from ..models.event_kind import EventKind
from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.activity_event_detail import ActivityEventDetail
    from ..models.activity_memory import ActivityMemory


T = TypeVar("T", bound="ActivityEvent")


@_attrs_define
class ActivityEvent:
    """One logical operation, with the memories it served or wrote.

    Attributes:
        op_id (str):
        kind (EventKind): The operation an activity event records. Reads: recall, get, briefing. Writes: remember,
            update, forget, supersede, validate, pin, unpin, settings. Client telemetry: inject (a POST
            /v1/activity/injected report).
        time (datetime.datetime):
        namespace (str): The namespace the request was made against.
        actor (str | Unset): Who performed the operation: the name of the API key that authenticated the request. Absent
            for the admin env key, a dev-mode request, or a legacy row predating attribution — actor_kind disambiguates
            those.
        actor_kind (ActivityEventActorKind | Unset): Classifies the actor: "key" (a named API key, actor holds its
            name), "env" (the admin env key), "none" (an unauthenticated dev-mode request). Absent on a legacy row predating
            attribution.
        query (str | Unset): The recall query; absent for every other kind.
        detail (ActivityEventDetail | Unset): Kind-specific context — a recall's degraded mode, a supersession's
            replacement id.
        memories (list[ActivityMemory] | Unset): Empty for a recall that matched nothing.
    """

    op_id: str
    kind: EventKind
    time: datetime.datetime
    namespace: str
    actor: str | Unset = UNSET
    actor_kind: ActivityEventActorKind | Unset = UNSET
    query: str | Unset = UNSET
    detail: ActivityEventDetail | Unset = UNSET
    memories: list[ActivityMemory] | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        op_id = self.op_id

        kind = self.kind.value

        time = self.time.isoformat()

        namespace = self.namespace

        actor = self.actor

        actor_kind: str | Unset = UNSET
        if not isinstance(self.actor_kind, Unset):
            actor_kind = self.actor_kind.value

        query = self.query

        detail: dict[str, Any] | Unset = UNSET
        if not isinstance(self.detail, Unset):
            detail = self.detail.to_dict()

        memories: list[dict[str, Any]] | Unset = UNSET
        if not isinstance(self.memories, Unset):
            memories = []
            for memories_item_data in self.memories:
                memories_item = memories_item_data.to_dict()
                memories.append(memories_item)

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "op_id": op_id,
                "kind": kind,
                "time": time,
                "namespace": namespace,
            }
        )
        if actor is not UNSET:
            field_dict["actor"] = actor
        if actor_kind is not UNSET:
            field_dict["actor_kind"] = actor_kind
        if query is not UNSET:
            field_dict["query"] = query
        if detail is not UNSET:
            field_dict["detail"] = detail
        if memories is not UNSET:
            field_dict["memories"] = memories

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.activity_event_detail import ActivityEventDetail  # noqa: PLC0415
        from ..models.activity_memory import ActivityMemory  # noqa: PLC0415

        d = dict(src_dict)
        op_id = d.pop("op_id")

        kind = EventKind(d.pop("kind"))

        time = datetime.datetime.fromisoformat(d.pop("time"))

        namespace = d.pop("namespace")

        actor = d.pop("actor", UNSET)

        _actor_kind = d.pop("actor_kind", UNSET)
        actor_kind: ActivityEventActorKind | Unset
        if isinstance(_actor_kind, Unset):
            actor_kind = UNSET
        else:
            actor_kind = ActivityEventActorKind(_actor_kind)

        query = d.pop("query", UNSET)

        _detail = d.pop("detail", UNSET)
        detail: ActivityEventDetail | Unset
        if isinstance(_detail, Unset):
            detail = UNSET
        else:
            detail = ActivityEventDetail.from_dict(_detail)

        _memories = d.pop("memories", UNSET)
        memories: list[ActivityMemory] | Unset = UNSET
        if _memories is not UNSET:
            memories = []
            for memories_item_data in _memories:
                memories_item = ActivityMemory.from_dict(memories_item_data)

                memories.append(memories_item)

        activity_event = cls(
            op_id=op_id,
            kind=kind,
            time=time,
            namespace=namespace,
            actor=actor,
            actor_kind=actor_kind,
            query=query,
            detail=detail,
            memories=memories,
        )

        activity_event.additional_properties = d
        return activity_event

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
