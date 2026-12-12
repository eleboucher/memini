from __future__ import annotations

import datetime
from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.memory_revision_authorship import MemoryRevisionAuthorship
from ..models.memory_revision_cause import MemoryRevisionCause
from ..models.memory_revision_validation import MemoryRevisionValidation
from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.citation import Citation


T = TypeVar("T", bound="MemoryRevision")


@_attrs_define
class MemoryRevision:
    """A memory's text and provenance as they stood before one change, with who made the change and why.

    Attributes:
        memory_id (str):
        seq (int): 1-based per memory; the number POST /v1/memories/{id}/revert takes.
        content (str):
        summary (str):
        tags (list[str]):
        importance (float):
        authorship (MemoryRevisionAuthorship): The stored value; empty for a row written before authorship was recorded.
        citations (list[Citation]):
        validation (MemoryRevisionValidation): The stored verdict; empty when none was recorded.
        changed_at (datetime.datetime): When the change that replaced this version happened.
        actor (str): API key name that made the change; empty for the env key and background work.
        actor_kind (str): key, env, none, or system for background work.
        cause (MemoryRevisionCause):
        reason (str): Free text; may be empty.
        confidence (float | Unset):
        validated_at (datetime.datetime | Unset): The stored confirmation time when the revision was taken.
    """

    memory_id: str
    seq: int
    content: str
    summary: str
    tags: list[str]
    importance: float
    authorship: MemoryRevisionAuthorship
    citations: list[Citation]
    validation: MemoryRevisionValidation
    changed_at: datetime.datetime
    actor: str
    actor_kind: str
    cause: MemoryRevisionCause
    reason: str
    confidence: float | Unset = UNSET
    validated_at: datetime.datetime | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        memory_id = self.memory_id

        seq = self.seq

        content = self.content

        summary = self.summary

        tags = self.tags

        importance = self.importance

        authorship = self.authorship.value

        citations = []
        for citations_item_data in self.citations:
            citations_item = citations_item_data.to_dict()
            citations.append(citations_item)

        validation = self.validation.value

        changed_at = self.changed_at.isoformat()

        actor = self.actor

        actor_kind = self.actor_kind

        cause = self.cause.value

        reason = self.reason

        confidence = self.confidence

        validated_at: str | Unset = UNSET
        if not isinstance(self.validated_at, Unset):
            validated_at = self.validated_at.isoformat()

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "memory_id": memory_id,
                "seq": seq,
                "content": content,
                "summary": summary,
                "tags": tags,
                "importance": importance,
                "authorship": authorship,
                "citations": citations,
                "validation": validation,
                "changed_at": changed_at,
                "actor": actor,
                "actor_kind": actor_kind,
                "cause": cause,
                "reason": reason,
            }
        )
        if confidence is not UNSET:
            field_dict["confidence"] = confidence
        if validated_at is not UNSET:
            field_dict["validated_at"] = validated_at

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.citation import Citation  # noqa: PLC0415

        d = dict(src_dict)
        memory_id = d.pop("memory_id")

        seq = d.pop("seq")

        content = d.pop("content")

        summary = d.pop("summary")

        tags = cast(list[str], d.pop("tags"))

        importance = d.pop("importance")

        authorship = MemoryRevisionAuthorship(d.pop("authorship"))

        citations = []
        _citations = d.pop("citations")
        for citations_item_data in _citations:
            citations_item = Citation.from_dict(citations_item_data)

            citations.append(citations_item)

        validation = MemoryRevisionValidation(d.pop("validation"))

        changed_at = datetime.datetime.fromisoformat(d.pop("changed_at"))

        actor = d.pop("actor")

        actor_kind = d.pop("actor_kind")

        cause = MemoryRevisionCause(d.pop("cause"))

        reason = d.pop("reason")

        confidence = d.pop("confidence", UNSET)

        _validated_at = d.pop("validated_at", UNSET)
        validated_at: datetime.datetime | Unset
        if isinstance(_validated_at, Unset):
            validated_at = UNSET
        else:
            validated_at = datetime.datetime.fromisoformat(_validated_at)

        memory_revision = cls(
            memory_id=memory_id,
            seq=seq,
            content=content,
            summary=summary,
            tags=tags,
            importance=importance,
            authorship=authorship,
            citations=citations,
            validation=validation,
            changed_at=changed_at,
            actor=actor,
            actor_kind=actor_kind,
            cause=cause,
            reason=reason,
            confidence=confidence,
            validated_at=validated_at,
        )

        memory_revision.additional_properties = d
        return memory_revision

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
