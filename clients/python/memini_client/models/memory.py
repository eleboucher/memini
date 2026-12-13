from __future__ import annotations

import datetime
from collections.abc import Mapping
from typing import TYPE_CHECKING, Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.authorship import Authorship
from ..models.level import Level
from ..models.memory_embed_state import MemoryEmbedState
from ..models.memory_validation import MemoryValidation
from ..models.tier import Tier
from ..types import UNSET, Unset

if TYPE_CHECKING:
    from ..models.citation import Citation
    from ..models.memory_metadata import MemoryMetadata
    from ..models.merge_hint import MergeHint
    from ..models.write_notice import WriteNotice


T = TypeVar("T", bound="Memory")


@_attrs_define
class Memory:
    """
    Attributes:
        id (str):
        namespace (str):
        tier (Tier):
        content (str):
        importance (float):
        created_at (datetime.datetime):
        updated_at (datetime.datetime):
        last_accessed_at (datetime.datetime):
        access_count (int):
        authorship (Authorship):
        embed_state (MemoryEmbedState | Unset): Deferred-repair state. Empty (or absent) means healthy. "pending" and
            "enrich" are transient: the repair worker clears them within seconds of the embedder recovering. "failed" means
            the repair exhausted its attempt ceiling, so the memory stays keyword-only until the sweeper re-arms it or an
            operator intervenes — the one value worth surfacing to a user.
        level (Level | Unset):
        content_hash (str | Unset): Content-identity hash for injection dedupe: the first 16 hex chars of sha256 over
            the FULL stored content, falling back to the summary only when content is empty — the same recipe as the plugin
            client's injectedIdentity, so client and server derive identical identities. Always computed over the stored
            text (never a concise projection), so it is stable across response formats. Present on search and briefing
            responses; omitted elsewhere.
        content_truncated (bool | Unset): Present (true) only in concise-format responses (response_format=concise on
            /v1/search, format=concise on /v1/namespaces/briefing) when this memory's content was replaced by a boundary cut
            of the stored content. Absent when the concise text is a stored summary or content short enough to pass through
            verbatim — and absent in detailed responses, with one exception: when the server runs with
            MEMINI_RECALL_BUDGET_PACKING and a search result did not fit `max_tokens` whole, its content is the shorter form
            that did fit (the summary, a cut, or the passage that matched) and this is true in either format.
        summary (str | Unset):
        metadata (MemoryMetadata | Unset):
        tags (list[str] | Unset):
        expires_at (datetime.datetime | None | Unset):
        superseded_by (None | str | Unset):
        valid_from (datetime.datetime | None | Unset): Start of the wall-clock interval the fact was true; null means
            open ("always, until valid_to"). Used by time-travel (as_of) recall.
        valid_to (datetime.datetime | None | Unset): End of the interval the fact was true; null means open ("still
            true"). Stamped automatically when a fact is superseded.
        confidence (float | None | Unset): Corroboration of a durable fact in [0,1]; null when not tracked.
        assessed_importance (float | None | Unset): System-generated: how intrinsically important the LLM judged this
            content to be, in [0.1,0.9]. Null when never assessed. It refines a tier-seeded importance and is cleared
            whenever a caller supplies an explicit importance, so it never overrides what you asked for.
        citations (list[Citation] | Unset): Code citations backing the fact. Omitted when there are none.
        validation (MemoryValidation | Unset): The latest verdict recorded with POST /v1/memories/{id}/validate. Omitted
            when the memory has never been validated.
        validated_at (datetime.datetime | Unset): When the memory was last confirmed. Present only while the confirmed
            text is still the stored content and summary; `validation: confirmed` without it means the text changed
            afterwards. It appears again if the text is restored to what was confirmed.
        merge_hint (MergeHint | Unset): Optional. Returned on POST /v1/memories when the write's nearest same-tier
            candidate scored at/above MEMINI_WRITE_DEDUP_SCORE and MEMINI_WRITE_DEDUP_ACTION is "hint". The caller can
            decide whether to merge into the near-duplicate via memory_update.
        auto_superseded (bool | Unset): Optional. Present only on POST /v1/memories responses when the write's nearest
            same-tier candidate scored at/above MEMINI_WRITE_DEDUP_SCORE with MEMINI_WRITE_DEDUP_ACTION="supersede" and the
            old memory was tombstoned in the background. The caller still receives the new memory.
        reinforced (bool | Unset): Optional. Present only on POST /v1/memories responses when the fact was already known
            and NO new memory was created: the existing memory was strengthened (reinforced and corroborated) and is what
            this response returns. Two paths reach it — the exact-restatement fingerprint fast path, and
            MEMINI_WRITE_DEDUP_ACTION="coalesce" when the incoming phrasing is not richer than the stored one. Without this
            flag a 201 would read as "created", which is exactly what did not happen, and the id would appear to belong to a
            memory the caller wrote when it does not.
        notices (list[WriteNotice] | Unset): Optional. Present only on POST /v1/memories responses when a character cap
            acted on the write: the content is longer than the embedder's per-item limit and is embedded truncated, or no
            tier was given and the content was too long to auto-classify so it was filed as working. Omitted when no cap
            acted.
    """

    id: str
    namespace: str
    tier: Tier
    content: str
    importance: float
    created_at: datetime.datetime
    updated_at: datetime.datetime
    last_accessed_at: datetime.datetime
    access_count: int
    authorship: Authorship
    embed_state: MemoryEmbedState | Unset = UNSET
    level: Level | Unset = UNSET
    content_hash: str | Unset = UNSET
    content_truncated: bool | Unset = UNSET
    summary: str | Unset = UNSET
    metadata: MemoryMetadata | Unset = UNSET
    tags: list[str] | Unset = UNSET
    expires_at: datetime.datetime | None | Unset = UNSET
    superseded_by: None | str | Unset = UNSET
    valid_from: datetime.datetime | None | Unset = UNSET
    valid_to: datetime.datetime | None | Unset = UNSET
    confidence: float | None | Unset = UNSET
    assessed_importance: float | None | Unset = UNSET
    citations: list[Citation] | Unset = UNSET
    validation: MemoryValidation | Unset = UNSET
    validated_at: datetime.datetime | Unset = UNSET
    merge_hint: MergeHint | Unset = UNSET
    auto_superseded: bool | Unset = UNSET
    reinforced: bool | Unset = UNSET
    notices: list[WriteNotice] | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        id = self.id

        namespace = self.namespace

        tier = self.tier.value

        content = self.content

        importance = self.importance

        created_at = self.created_at.isoformat()

        updated_at = self.updated_at.isoformat()

        last_accessed_at = self.last_accessed_at.isoformat()

        access_count = self.access_count

        authorship = self.authorship.value

        embed_state: str | Unset = UNSET
        if not isinstance(self.embed_state, Unset):
            embed_state = self.embed_state.value

        level: str | Unset = UNSET
        if not isinstance(self.level, Unset):
            level = self.level.value

        content_hash = self.content_hash

        content_truncated = self.content_truncated

        summary = self.summary

        metadata: dict[str, Any] | Unset = UNSET
        if not isinstance(self.metadata, Unset):
            metadata = self.metadata.to_dict()

        tags: list[str] | Unset = UNSET
        if not isinstance(self.tags, Unset):
            tags = self.tags

        expires_at: None | str | Unset
        if isinstance(self.expires_at, Unset):
            expires_at = UNSET
        elif isinstance(self.expires_at, datetime.datetime):
            expires_at = self.expires_at.isoformat()
        else:
            expires_at = self.expires_at

        superseded_by: None | str | Unset
        if isinstance(self.superseded_by, Unset):
            superseded_by = UNSET
        else:
            superseded_by = self.superseded_by

        valid_from: None | str | Unset
        if isinstance(self.valid_from, Unset):
            valid_from = UNSET
        elif isinstance(self.valid_from, datetime.datetime):
            valid_from = self.valid_from.isoformat()
        else:
            valid_from = self.valid_from

        valid_to: None | str | Unset
        if isinstance(self.valid_to, Unset):
            valid_to = UNSET
        elif isinstance(self.valid_to, datetime.datetime):
            valid_to = self.valid_to.isoformat()
        else:
            valid_to = self.valid_to

        confidence: float | None | Unset
        if isinstance(self.confidence, Unset):
            confidence = UNSET
        else:
            confidence = self.confidence

        assessed_importance: float | None | Unset
        if isinstance(self.assessed_importance, Unset):
            assessed_importance = UNSET
        else:
            assessed_importance = self.assessed_importance

        citations: list[dict[str, Any]] | Unset = UNSET
        if not isinstance(self.citations, Unset):
            citations = []
            for citations_item_data in self.citations:
                citations_item = citations_item_data.to_dict()
                citations.append(citations_item)

        validation: str | Unset = UNSET
        if not isinstance(self.validation, Unset):
            validation = self.validation.value

        validated_at: str | Unset = UNSET
        if not isinstance(self.validated_at, Unset):
            validated_at = self.validated_at.isoformat()

        merge_hint: dict[str, Any] | Unset = UNSET
        if not isinstance(self.merge_hint, Unset):
            merge_hint = self.merge_hint.to_dict()

        auto_superseded = self.auto_superseded

        reinforced = self.reinforced

        notices: list[dict[str, Any]] | Unset = UNSET
        if not isinstance(self.notices, Unset):
            notices = []
            for notices_item_data in self.notices:
                notices_item = notices_item_data.to_dict()
                notices.append(notices_item)

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "id": id,
                "namespace": namespace,
                "tier": tier,
                "content": content,
                "importance": importance,
                "created_at": created_at,
                "updated_at": updated_at,
                "last_accessed_at": last_accessed_at,
                "access_count": access_count,
                "authorship": authorship,
            }
        )
        if embed_state is not UNSET:
            field_dict["embed_state"] = embed_state
        if level is not UNSET:
            field_dict["level"] = level
        if content_hash is not UNSET:
            field_dict["content_hash"] = content_hash
        if content_truncated is not UNSET:
            field_dict["content_truncated"] = content_truncated
        if summary is not UNSET:
            field_dict["summary"] = summary
        if metadata is not UNSET:
            field_dict["metadata"] = metadata
        if tags is not UNSET:
            field_dict["tags"] = tags
        if expires_at is not UNSET:
            field_dict["expires_at"] = expires_at
        if superseded_by is not UNSET:
            field_dict["superseded_by"] = superseded_by
        if valid_from is not UNSET:
            field_dict["valid_from"] = valid_from
        if valid_to is not UNSET:
            field_dict["valid_to"] = valid_to
        if confidence is not UNSET:
            field_dict["confidence"] = confidence
        if assessed_importance is not UNSET:
            field_dict["assessed_importance"] = assessed_importance
        if citations is not UNSET:
            field_dict["citations"] = citations
        if validation is not UNSET:
            field_dict["validation"] = validation
        if validated_at is not UNSET:
            field_dict["validated_at"] = validated_at
        if merge_hint is not UNSET:
            field_dict["merge_hint"] = merge_hint
        if auto_superseded is not UNSET:
            field_dict["auto_superseded"] = auto_superseded
        if reinforced is not UNSET:
            field_dict["reinforced"] = reinforced
        if notices is not UNSET:
            field_dict["notices"] = notices

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        from ..models.citation import Citation  # noqa: PLC0415
        from ..models.memory_metadata import MemoryMetadata  # noqa: PLC0415
        from ..models.merge_hint import MergeHint  # noqa: PLC0415
        from ..models.write_notice import WriteNotice  # noqa: PLC0415

        d = dict(src_dict)
        id = d.pop("id")

        namespace = d.pop("namespace")

        tier = Tier(d.pop("tier"))

        content = d.pop("content")

        importance = d.pop("importance")

        created_at = datetime.datetime.fromisoformat(d.pop("created_at"))

        updated_at = datetime.datetime.fromisoformat(d.pop("updated_at"))

        last_accessed_at = datetime.datetime.fromisoformat(d.pop("last_accessed_at"))

        access_count = d.pop("access_count")

        authorship = Authorship(d.pop("authorship"))

        _embed_state = d.pop("embed_state", UNSET)
        embed_state: MemoryEmbedState | Unset
        if isinstance(_embed_state, Unset):
            embed_state = UNSET
        else:
            embed_state = MemoryEmbedState(_embed_state)

        _level = d.pop("level", UNSET)
        level: Level | Unset
        if isinstance(_level, Unset):
            level = UNSET
        else:
            level = Level(_level)

        content_hash = d.pop("content_hash", UNSET)

        content_truncated = d.pop("content_truncated", UNSET)

        summary = d.pop("summary", UNSET)

        _metadata = d.pop("metadata", UNSET)
        metadata: MemoryMetadata | Unset
        if isinstance(_metadata, Unset):
            metadata = UNSET
        else:
            metadata = MemoryMetadata.from_dict(_metadata)

        tags = cast(list[str], d.pop("tags", UNSET))

        def _parse_expires_at(data: object) -> datetime.datetime | None | Unset:
            if data is None:
                return data
            if isinstance(data, Unset):
                return data
            try:
                if not isinstance(data, str):
                    raise TypeError()
                expires_at_type_0 = datetime.datetime.fromisoformat(data)

                return expires_at_type_0
            except (TypeError, ValueError, AttributeError, KeyError):
                pass
            return cast(datetime.datetime | None | Unset, data)

        expires_at = _parse_expires_at(d.pop("expires_at", UNSET))

        def _parse_superseded_by(data: object) -> None | str | Unset:
            if data is None:
                return data
            if isinstance(data, Unset):
                return data
            return cast(None | str | Unset, data)

        superseded_by = _parse_superseded_by(d.pop("superseded_by", UNSET))

        def _parse_valid_from(data: object) -> datetime.datetime | None | Unset:
            if data is None:
                return data
            if isinstance(data, Unset):
                return data
            try:
                if not isinstance(data, str):
                    raise TypeError()
                valid_from_type_0 = datetime.datetime.fromisoformat(data)

                return valid_from_type_0
            except (TypeError, ValueError, AttributeError, KeyError):
                pass
            return cast(datetime.datetime | None | Unset, data)

        valid_from = _parse_valid_from(d.pop("valid_from", UNSET))

        def _parse_valid_to(data: object) -> datetime.datetime | None | Unset:
            if data is None:
                return data
            if isinstance(data, Unset):
                return data
            try:
                if not isinstance(data, str):
                    raise TypeError()
                valid_to_type_0 = datetime.datetime.fromisoformat(data)

                return valid_to_type_0
            except (TypeError, ValueError, AttributeError, KeyError):
                pass
            return cast(datetime.datetime | None | Unset, data)

        valid_to = _parse_valid_to(d.pop("valid_to", UNSET))

        def _parse_confidence(data: object) -> float | None | Unset:
            if data is None:
                return data
            if isinstance(data, Unset):
                return data
            return cast(float | None | Unset, data)

        confidence = _parse_confidence(d.pop("confidence", UNSET))

        def _parse_assessed_importance(data: object) -> float | None | Unset:
            if data is None:
                return data
            if isinstance(data, Unset):
                return data
            return cast(float | None | Unset, data)

        assessed_importance = _parse_assessed_importance(d.pop("assessed_importance", UNSET))

        _citations = d.pop("citations", UNSET)
        citations: list[Citation] | Unset = UNSET
        if _citations is not UNSET:
            citations = []
            for citations_item_data in _citations:
                citations_item = Citation.from_dict(citations_item_data)

                citations.append(citations_item)

        _validation = d.pop("validation", UNSET)
        validation: MemoryValidation | Unset
        if isinstance(_validation, Unset):
            validation = UNSET
        else:
            validation = MemoryValidation(_validation)

        _validated_at = d.pop("validated_at", UNSET)
        validated_at: datetime.datetime | Unset
        if isinstance(_validated_at, Unset):
            validated_at = UNSET
        else:
            validated_at = datetime.datetime.fromisoformat(_validated_at)

        _merge_hint = d.pop("merge_hint", UNSET)
        merge_hint: MergeHint | Unset
        if isinstance(_merge_hint, Unset):
            merge_hint = UNSET
        else:
            merge_hint = MergeHint.from_dict(_merge_hint)

        auto_superseded = d.pop("auto_superseded", UNSET)

        reinforced = d.pop("reinforced", UNSET)

        _notices = d.pop("notices", UNSET)
        notices: list[WriteNotice] | Unset = UNSET
        if _notices is not UNSET:
            notices = []
            for notices_item_data in _notices:
                notices_item = WriteNotice.from_dict(notices_item_data)

                notices.append(notices_item)

        memory = cls(
            id=id,
            namespace=namespace,
            tier=tier,
            content=content,
            importance=importance,
            created_at=created_at,
            updated_at=updated_at,
            last_accessed_at=last_accessed_at,
            access_count=access_count,
            authorship=authorship,
            embed_state=embed_state,
            level=level,
            content_hash=content_hash,
            content_truncated=content_truncated,
            summary=summary,
            metadata=metadata,
            tags=tags,
            expires_at=expires_at,
            superseded_by=superseded_by,
            valid_from=valid_from,
            valid_to=valid_to,
            confidence=confidence,
            assessed_importance=assessed_importance,
            citations=citations,
            validation=validation,
            validated_at=validated_at,
            merge_hint=merge_hint,
            auto_superseded=auto_superseded,
            reinforced=reinforced,
            notices=notices,
        )

        memory.additional_properties = d
        return memory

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
