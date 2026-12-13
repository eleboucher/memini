from __future__ import annotations

import datetime
from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

T = TypeVar("T", bound="HandoffPointer")


@_attrs_define
class HandoffPointer:
    """
    Attributes:
        id (str): The handoff memory's id; fetch the prompt with GET /v1/memories/{id}.
        slot (str): The slot this handoff occupies ("main" unless the writer named one). One live handoff per slot: a
            new write to a slot supersedes its predecessor, which stays readable through the memory's history. Separate
            slots let parallel lines of work (a worktree, a feature branch) each carry their own handoff in one namespace.
        created_at (datetime.datetime):
        summary (str | Unset): The prompt's one-line summary, typically its title line.
        harness (str | Unset): The agent harness that wrote the prompt (e.g. "claude-code", "cursor"), so a session in a
            different harness knows before fetching that parts of the prompt may name tools it lacks.
        lines (int | Unset): The prompt's line count as its writer measured it, so a reader can judge the context cost
            of pulling it in.
        consumed_at (str | Unset): When some session last resumed this handoff, if any — RFC3339 by convention, but
            passed through verbatim as the resuming client stamped it rather than parsed, so a malformed value is visible
            instead of silently dropped. A resumed handoff stays listed: it is still the truth about where the work stands,
            and hiding it would strand a session interrupted mid-resume.
        consumed_by (str | Unset): Which session or harness resumed it.
        author (str | Unset): The named API key that wrote the prompt. Absent for a handoff written with the admin key
            or with no credential, and for one stored before authors were recorded.
        author_kind (str | Unset): The kind of credential that wrote the prompt: "key" (a named key), "env" (the admin
            key) or "none" (no credential). Absent for a handoff stored before authors were recorded.
        author_is_caller (bool | Unset): True when the credential reading the briefing is the one that wrote the
            handoff. Absent otherwise; a reader should then confirm with the user before acting on the prompt.
    """

    id: str
    slot: str
    created_at: datetime.datetime
    summary: str | Unset = UNSET
    harness: str | Unset = UNSET
    lines: int | Unset = UNSET
    consumed_at: str | Unset = UNSET
    consumed_by: str | Unset = UNSET
    author: str | Unset = UNSET
    author_kind: str | Unset = UNSET
    author_is_caller: bool | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        id = self.id

        slot = self.slot

        created_at = self.created_at.isoformat()

        summary = self.summary

        harness = self.harness

        lines = self.lines

        consumed_at = self.consumed_at

        consumed_by = self.consumed_by

        author = self.author

        author_kind = self.author_kind

        author_is_caller = self.author_is_caller

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "id": id,
                "slot": slot,
                "created_at": created_at,
            }
        )
        if summary is not UNSET:
            field_dict["summary"] = summary
        if harness is not UNSET:
            field_dict["harness"] = harness
        if lines is not UNSET:
            field_dict["lines"] = lines
        if consumed_at is not UNSET:
            field_dict["consumed_at"] = consumed_at
        if consumed_by is not UNSET:
            field_dict["consumed_by"] = consumed_by
        if author is not UNSET:
            field_dict["author"] = author
        if author_kind is not UNSET:
            field_dict["author_kind"] = author_kind
        if author_is_caller is not UNSET:
            field_dict["author_is_caller"] = author_is_caller

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        id = d.pop("id")

        slot = d.pop("slot")

        created_at = datetime.datetime.fromisoformat(d.pop("created_at"))

        summary = d.pop("summary", UNSET)

        harness = d.pop("harness", UNSET)

        lines = d.pop("lines", UNSET)

        consumed_at = d.pop("consumed_at", UNSET)

        consumed_by = d.pop("consumed_by", UNSET)

        author = d.pop("author", UNSET)

        author_kind = d.pop("author_kind", UNSET)

        author_is_caller = d.pop("author_is_caller", UNSET)

        handoff_pointer = cls(
            id=id,
            slot=slot,
            created_at=created_at,
            summary=summary,
            harness=harness,
            lines=lines,
            consumed_at=consumed_at,
            consumed_by=consumed_by,
            author=author,
            author_kind=author_kind,
            author_is_caller=author_is_caller,
        )

        handoff_pointer.additional_properties = d
        return handoff_pointer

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
