from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..models.client_settings_inject_labels_item import ClientSettingsInjectLabelsItem
from ..models.client_settings_namespace_scope import ClientSettingsNamespaceScope
from ..models.settings_defaults_response_managed_by import SettingsDefaultsResponseManagedBy
from ..types import UNSET, Unset

T = TypeVar("T", bound="SettingsDefaultsResponse")


@_attrs_define
class SettingsDefaultsResponse:
    """The server's global default ClientSettings (fully resolved — every field present) plus who manages this layer, so
    the admin UI can render an env-managed layer read-only.

        Attributes:
            managed_by (SettingsDefaultsResponseManagedBy): "api" means the layer is stored in the server's KV store and
                editable via PUT /v1/settings/defaults; "env" means it is pinned by the MEMINI_CLIENT_DEFAULTS environment
                variable, and PUT is refused with 409.
            capture_turns (bool | Unset): Capture each user→assistant turn as episodic memory. Default: True.
            session_digest (bool | Unset): Record a session-end/stop/pre-compact digest memory. Default: True.
            inline_extract (bool | Unset): Inject the directive asking the agent to save durable facts via memory_remember.
                 Default: True.
            auto_save (bool | Unset): Periodically nudge the agent to persist durable memories. Default: True.
            auto_save_interval (int | Unset): User-message interval between auto-save nudges. Default: 10.
            auto_save_min_events (int | Unset): Minimum buffered state-changing tool events since the last auto-save
                baseline for the interval nudge to fire; below this the nudge defers, then fires as a discussion-variant prompt
                at twice the interval. 0 disables the activity gate (interval-only cadence).
                 Default: 3.
            inject_briefing_pinned (int | Unset): Max pinned memories in the session-start briefing. Default: 5.
            inject_briefing_facts (int | Unset): Max durable semantic facts in the session-start briefing. Default: 5.
            inject_briefing_procedures (int | Unset): Max procedural how-tos in the session-start briefing. Default: 5.
            inject_briefing_recent (int | Unset): Max recent episodic entries in the session-start briefing. Default: 3.
            inject_briefing_max_tok (int | Unset): Hard ceiling on briefing injection tokens; 0 is uncapped. Sent to the
                server as the briefing's max_tokens (server-enforced budget) and kept as the client-side fallback trim for old
                servers.
                 Default: 600.
            inject_pretool_items (int | Unset): Max recalled items injected per file on PreToolUse. Default: 3.
            inject_pretool_max_tok (int | Unset): Hard ceiling on per-tool injection tokens; 0 is uncapped. Sent to the
                server as each per-file search's max_tokens (server-enforced budget) and kept as the client-side fallback trim
                for old servers.
                 Default: 200.
            inject_pretool_min_score (float | Unset): Floor on the composite post-rerank score — the final [0,1) scale the
                response score field and the activity feed show — for a PreToolUse injection. All bundled integrations enforce
                it server-side via min_rank_score (floored hits appear in the feed marked as filtered); a custom or older caller
                may still apply it as a pre-rank fused-score floor. 0 disables the floor.
                 Default: 0.5.
            inject_pretool_tools (list[str] | Unset): Tool-name allowlist that triggers a PreToolUse injection. Glob and
                Grep are deliberately not in the default: pattern-derived queries ("Grep on <pattern>") are near-zero-signal and
                each ungated call costs a server embed+rerank — list them here to restore the old behavior.
            inject_pretool_gate_ms (int | Unset): Skip the PreToolUse recall server call entirely for a file whose last call
                was younger than this many milliseconds. 0 always calls.
                 Default: 90000.
            inject_dedupe (bool | Unset): Suppress re-injecting a recalled memory that is still within its injection
                cooldown window (inject_cooldown_ms / inject_cooldown_prompts); with both windows 0, an unchanged memory stays
                suppressed for the rest of the session. This gates the injection; whether the PreToolUse recall call runs at all
                follows inject_pretool_gate_ms, but turning inject_dedupe off also disables that call gate, because the gate's
                clock lives in the dedupe state.
                 Default: True.
            inject_telemetry (bool | Unset): Report what each hook actually injected vs suppressed back to the server (POST
                /v1/activity/injected) so the activity feed and metrics reflect what reached model context instead of pre-
                suppression serves. Best-effort and bounded (the beacon never blocks or fails a hook); off disables reporting
                entirely.
                 Default: True.
            inject_cooldown_ms (int | Unset): Time window (milliseconds) within which an already-injected memory is not re-
                injected; 0 disables the time dimension.
                 Default: 1800000.
            inject_cooldown_prompts (int | Unset): Prompt-count window within which an already-injected memory is not re-
                injected; 0 disables the prompt dimension.
                 Default: 3.
            inject_labels (list[ClientSettingsInjectLabelsItem] | Unset): Which annotation labels to render alongside an
                injected memory.
            recall (bool | Unset): Enable recall-driven injection at all. Default: True.
            capture (bool | Unset): Enable capture (turns/digests) at all. Default: True.
            recall_limit (int | Unset): Max memories per recall call. Default: 3.
            inject_recall_max_tok (int | Unset): Hard ceiling on recall injection tokens; 0 is uncapped. Sent to the server
                as the prompt search's max_tokens (server-enforced budget) and kept as the client-side fallback trim for old
                servers.
                 Default: 250.
            inject_recall_min_score (float | Unset): Floor on the composite post-rerank score — the final [0,1) scale the
                response score field and the activity feed show — for a recall injection. All bundled integrations enforce it
                server-side via min_rank_score (floored hits appear in the feed marked as filtered); a custom or older caller
                may still apply it as a pre-rank fused-score floor. 0 disables the floor.
                 Default: 0.5.
            min_capture_chars (int | Unset): Minimum content length worth bothering to capture a turn. Default: 0.
            capture_user_max_chars (int | Unset): Truncate the user side of a captured turn to this many characters. The cut
                is marked with "[...truncated]" so a later reader can tell a fragment from a whole turn. 0 captures the user
                text whole — the server still applies its own limits, and a very long turn costs episodic storage and recall
                context.
                 Default: 1000.
            capture_assistant_max_chars (int | Unset): Truncate the assistant side of a captured turn to this many
                characters, marked like capture_user_max_chars. Larger than the user side because the answer usually carries the
                durable content. 0 captures the assistant text whole.
                 Default: 3000.
            prompt_query_max_chars (int | Unset): Cap on the prompt text a client sends as the recall query; the head is
                kept, since it carries the user's intent. A pasted stack trace or log file is a poor semantic query past its
                first part, and the server truncates embed input anyway. 0 sends the prompt whole.
                 Default: 2000.
            request_timeout_ms (int | Unset): How long a client waits on one memini HTTP call before giving up
                (MEMINI_TIMEOUT_MS locally). It must stay above the server's own MEMINI_RERANK_TIMEOUT (default 10s): the server
                bounds a slow reranker and degrades to composite order, but a client that hangs up first gets nothing at all
                instead of an unranked result. Raise it when a cross-encoder reranker, a deep MEMINI_RERANK_POOL, or a cold
                model pushes recall past the default. The handshake keeps its own short timeout and is not covered by this
                setting.
                 Default: 30000.
            namespace_scope (ClientSettingsNamespaceScope | Unset): "repo" derives the namespace from the bare repo name;
                "owner_repo" disambiguates same-named repos across owners with an owner-repo slug (owner + "-" + repo);
                "owner_tree" nests the repo under its owner (owner + "/" + repo), so the owner is an ancestor namespace shared
                by all of its repos.
                 Default: ClientSettingsNamespaceScope.REPO.
            namespace_prefix (str | Unset): Namespace path prepended ahead of the derived/declared namespace. Default: ''.
    """

    managed_by: SettingsDefaultsResponseManagedBy
    capture_turns: bool | Unset = True
    session_digest: bool | Unset = True
    inline_extract: bool | Unset = True
    auto_save: bool | Unset = True
    auto_save_interval: int | Unset = 10
    auto_save_min_events: int | Unset = 3
    inject_briefing_pinned: int | Unset = 5
    inject_briefing_facts: int | Unset = 5
    inject_briefing_procedures: int | Unset = 5
    inject_briefing_recent: int | Unset = 3
    inject_briefing_max_tok: int | Unset = 600
    inject_pretool_items: int | Unset = 3
    inject_pretool_max_tok: int | Unset = 200
    inject_pretool_min_score: float | Unset = 0.5
    inject_pretool_tools: list[str] | Unset = UNSET
    inject_pretool_gate_ms: int | Unset = 90000
    inject_dedupe: bool | Unset = True
    inject_telemetry: bool | Unset = True
    inject_cooldown_ms: int | Unset = 1800000
    inject_cooldown_prompts: int | Unset = 3
    inject_labels: list[ClientSettingsInjectLabelsItem] | Unset = UNSET
    recall: bool | Unset = True
    capture: bool | Unset = True
    recall_limit: int | Unset = 3
    inject_recall_max_tok: int | Unset = 250
    inject_recall_min_score: float | Unset = 0.5
    min_capture_chars: int | Unset = 0
    capture_user_max_chars: int | Unset = 1000
    capture_assistant_max_chars: int | Unset = 3000
    prompt_query_max_chars: int | Unset = 2000
    request_timeout_ms: int | Unset = 30000
    namespace_scope: ClientSettingsNamespaceScope | Unset = ClientSettingsNamespaceScope.REPO
    namespace_prefix: str | Unset = ""
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        managed_by = self.managed_by.value

        capture_turns = self.capture_turns

        session_digest = self.session_digest

        inline_extract = self.inline_extract

        auto_save = self.auto_save

        auto_save_interval = self.auto_save_interval

        auto_save_min_events = self.auto_save_min_events

        inject_briefing_pinned = self.inject_briefing_pinned

        inject_briefing_facts = self.inject_briefing_facts

        inject_briefing_procedures = self.inject_briefing_procedures

        inject_briefing_recent = self.inject_briefing_recent

        inject_briefing_max_tok = self.inject_briefing_max_tok

        inject_pretool_items = self.inject_pretool_items

        inject_pretool_max_tok = self.inject_pretool_max_tok

        inject_pretool_min_score = self.inject_pretool_min_score

        inject_pretool_tools: list[str] | Unset = UNSET
        if not isinstance(self.inject_pretool_tools, Unset):
            inject_pretool_tools = self.inject_pretool_tools

        inject_pretool_gate_ms = self.inject_pretool_gate_ms

        inject_dedupe = self.inject_dedupe

        inject_telemetry = self.inject_telemetry

        inject_cooldown_ms = self.inject_cooldown_ms

        inject_cooldown_prompts = self.inject_cooldown_prompts

        inject_labels: list[str] | Unset = UNSET
        if not isinstance(self.inject_labels, Unset):
            inject_labels = []
            for inject_labels_item_data in self.inject_labels:
                inject_labels_item = inject_labels_item_data.value
                inject_labels.append(inject_labels_item)

        recall = self.recall

        capture = self.capture

        recall_limit = self.recall_limit

        inject_recall_max_tok = self.inject_recall_max_tok

        inject_recall_min_score = self.inject_recall_min_score

        min_capture_chars = self.min_capture_chars

        capture_user_max_chars = self.capture_user_max_chars

        capture_assistant_max_chars = self.capture_assistant_max_chars

        prompt_query_max_chars = self.prompt_query_max_chars

        request_timeout_ms = self.request_timeout_ms

        namespace_scope: str | Unset = UNSET
        if not isinstance(self.namespace_scope, Unset):
            namespace_scope = self.namespace_scope.value

        namespace_prefix = self.namespace_prefix

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "managed_by": managed_by,
            }
        )
        if capture_turns is not UNSET:
            field_dict["capture_turns"] = capture_turns
        if session_digest is not UNSET:
            field_dict["session_digest"] = session_digest
        if inline_extract is not UNSET:
            field_dict["inline_extract"] = inline_extract
        if auto_save is not UNSET:
            field_dict["auto_save"] = auto_save
        if auto_save_interval is not UNSET:
            field_dict["auto_save_interval"] = auto_save_interval
        if auto_save_min_events is not UNSET:
            field_dict["auto_save_min_events"] = auto_save_min_events
        if inject_briefing_pinned is not UNSET:
            field_dict["inject_briefing_pinned"] = inject_briefing_pinned
        if inject_briefing_facts is not UNSET:
            field_dict["inject_briefing_facts"] = inject_briefing_facts
        if inject_briefing_procedures is not UNSET:
            field_dict["inject_briefing_procedures"] = inject_briefing_procedures
        if inject_briefing_recent is not UNSET:
            field_dict["inject_briefing_recent"] = inject_briefing_recent
        if inject_briefing_max_tok is not UNSET:
            field_dict["inject_briefing_max_tok"] = inject_briefing_max_tok
        if inject_pretool_items is not UNSET:
            field_dict["inject_pretool_items"] = inject_pretool_items
        if inject_pretool_max_tok is not UNSET:
            field_dict["inject_pretool_max_tok"] = inject_pretool_max_tok
        if inject_pretool_min_score is not UNSET:
            field_dict["inject_pretool_min_score"] = inject_pretool_min_score
        if inject_pretool_tools is not UNSET:
            field_dict["inject_pretool_tools"] = inject_pretool_tools
        if inject_pretool_gate_ms is not UNSET:
            field_dict["inject_pretool_gate_ms"] = inject_pretool_gate_ms
        if inject_dedupe is not UNSET:
            field_dict["inject_dedupe"] = inject_dedupe
        if inject_telemetry is not UNSET:
            field_dict["inject_telemetry"] = inject_telemetry
        if inject_cooldown_ms is not UNSET:
            field_dict["inject_cooldown_ms"] = inject_cooldown_ms
        if inject_cooldown_prompts is not UNSET:
            field_dict["inject_cooldown_prompts"] = inject_cooldown_prompts
        if inject_labels is not UNSET:
            field_dict["inject_labels"] = inject_labels
        if recall is not UNSET:
            field_dict["recall"] = recall
        if capture is not UNSET:
            field_dict["capture"] = capture
        if recall_limit is not UNSET:
            field_dict["recall_limit"] = recall_limit
        if inject_recall_max_tok is not UNSET:
            field_dict["inject_recall_max_tok"] = inject_recall_max_tok
        if inject_recall_min_score is not UNSET:
            field_dict["inject_recall_min_score"] = inject_recall_min_score
        if min_capture_chars is not UNSET:
            field_dict["min_capture_chars"] = min_capture_chars
        if capture_user_max_chars is not UNSET:
            field_dict["capture_user_max_chars"] = capture_user_max_chars
        if capture_assistant_max_chars is not UNSET:
            field_dict["capture_assistant_max_chars"] = capture_assistant_max_chars
        if prompt_query_max_chars is not UNSET:
            field_dict["prompt_query_max_chars"] = prompt_query_max_chars
        if request_timeout_ms is not UNSET:
            field_dict["request_timeout_ms"] = request_timeout_ms
        if namespace_scope is not UNSET:
            field_dict["namespace_scope"] = namespace_scope
        if namespace_prefix is not UNSET:
            field_dict["namespace_prefix"] = namespace_prefix

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        managed_by = SettingsDefaultsResponseManagedBy(d.pop("managed_by"))

        capture_turns = d.pop("capture_turns", UNSET)

        session_digest = d.pop("session_digest", UNSET)

        inline_extract = d.pop("inline_extract", UNSET)

        auto_save = d.pop("auto_save", UNSET)

        auto_save_interval = d.pop("auto_save_interval", UNSET)

        auto_save_min_events = d.pop("auto_save_min_events", UNSET)

        inject_briefing_pinned = d.pop("inject_briefing_pinned", UNSET)

        inject_briefing_facts = d.pop("inject_briefing_facts", UNSET)

        inject_briefing_procedures = d.pop("inject_briefing_procedures", UNSET)

        inject_briefing_recent = d.pop("inject_briefing_recent", UNSET)

        inject_briefing_max_tok = d.pop("inject_briefing_max_tok", UNSET)

        inject_pretool_items = d.pop("inject_pretool_items", UNSET)

        inject_pretool_max_tok = d.pop("inject_pretool_max_tok", UNSET)

        inject_pretool_min_score = d.pop("inject_pretool_min_score", UNSET)

        inject_pretool_tools = cast(list[str], d.pop("inject_pretool_tools", UNSET))

        inject_pretool_gate_ms = d.pop("inject_pretool_gate_ms", UNSET)

        inject_dedupe = d.pop("inject_dedupe", UNSET)

        inject_telemetry = d.pop("inject_telemetry", UNSET)

        inject_cooldown_ms = d.pop("inject_cooldown_ms", UNSET)

        inject_cooldown_prompts = d.pop("inject_cooldown_prompts", UNSET)

        _inject_labels = d.pop("inject_labels", UNSET)
        inject_labels: list[ClientSettingsInjectLabelsItem] | Unset = UNSET
        if _inject_labels is not UNSET:
            inject_labels = []
            for inject_labels_item_data in _inject_labels:
                inject_labels_item = ClientSettingsInjectLabelsItem(inject_labels_item_data)

                inject_labels.append(inject_labels_item)

        recall = d.pop("recall", UNSET)

        capture = d.pop("capture", UNSET)

        recall_limit = d.pop("recall_limit", UNSET)

        inject_recall_max_tok = d.pop("inject_recall_max_tok", UNSET)

        inject_recall_min_score = d.pop("inject_recall_min_score", UNSET)

        min_capture_chars = d.pop("min_capture_chars", UNSET)

        capture_user_max_chars = d.pop("capture_user_max_chars", UNSET)

        capture_assistant_max_chars = d.pop("capture_assistant_max_chars", UNSET)

        prompt_query_max_chars = d.pop("prompt_query_max_chars", UNSET)

        request_timeout_ms = d.pop("request_timeout_ms", UNSET)

        _namespace_scope = d.pop("namespace_scope", UNSET)
        namespace_scope: ClientSettingsNamespaceScope | Unset
        if isinstance(_namespace_scope, Unset):
            namespace_scope = UNSET
        else:
            namespace_scope = ClientSettingsNamespaceScope(_namespace_scope)

        namespace_prefix = d.pop("namespace_prefix", UNSET)

        settings_defaults_response = cls(
            managed_by=managed_by,
            capture_turns=capture_turns,
            session_digest=session_digest,
            inline_extract=inline_extract,
            auto_save=auto_save,
            auto_save_interval=auto_save_interval,
            auto_save_min_events=auto_save_min_events,
            inject_briefing_pinned=inject_briefing_pinned,
            inject_briefing_facts=inject_briefing_facts,
            inject_briefing_procedures=inject_briefing_procedures,
            inject_briefing_recent=inject_briefing_recent,
            inject_briefing_max_tok=inject_briefing_max_tok,
            inject_pretool_items=inject_pretool_items,
            inject_pretool_max_tok=inject_pretool_max_tok,
            inject_pretool_min_score=inject_pretool_min_score,
            inject_pretool_tools=inject_pretool_tools,
            inject_pretool_gate_ms=inject_pretool_gate_ms,
            inject_dedupe=inject_dedupe,
            inject_telemetry=inject_telemetry,
            inject_cooldown_ms=inject_cooldown_ms,
            inject_cooldown_prompts=inject_cooldown_prompts,
            inject_labels=inject_labels,
            recall=recall,
            capture=capture,
            recall_limit=recall_limit,
            inject_recall_max_tok=inject_recall_max_tok,
            inject_recall_min_score=inject_recall_min_score,
            min_capture_chars=min_capture_chars,
            capture_user_max_chars=capture_user_max_chars,
            capture_assistant_max_chars=capture_assistant_max_chars,
            prompt_query_max_chars=prompt_query_max_chars,
            request_timeout_ms=request_timeout_ms,
            namespace_scope=namespace_scope,
            namespace_prefix=namespace_prefix,
        )

        settings_defaults_response.additional_properties = d
        return settings_defaults_response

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
