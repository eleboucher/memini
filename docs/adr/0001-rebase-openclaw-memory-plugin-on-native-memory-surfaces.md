# ADR-0001: Re-base the OpenClaw memory plugin on OpenClaw's native memory surfaces

## Status

Accepted

## Date

2026-12-26

## Context

`integrations/openclaw/plugin/` is memini's native memory-slot plugin for OpenClaw. It claims the memory slot via `plugins.slots.memory` (`api.registerMemoryCapability`), implements `before_prompt_build` and `agent_end` hooks, exposes five optional `memory_*` tools, slash commands, a Control UI panel, a sender-access matrix, per-sender namespaces, and a per-model recall policy.

The target host is the latest stable OpenClaw (installed 2026.12.12; the workspace lockfile pins 2026.12.17). All current SDK imports (`openclaw/plugin-sdk/plugin-entry`, `gateway-runtime`, `control-ui`) remain valid on the target host — this is not a breakage repair. However, the host has introduced newer native memory surfaces that a memory-slot plugin is expected to integrate with:

1. `MemoryPluginCapability.providerRuntime` — a provider-neutral memory runtime (open/search/get/health/store/close handle) that feeds gateway `memory.search` v2, `memory.status`, doctor, the Control UI Memory overview, post-compaction refresh, project recall, and the Active Memory trigger/deep-recall path.
2. `recallToolNames` on the capability (gated on `expose_tools`), so Active Memory deep recall can use `memory_recall`.
3. `providerFlushPlanResolver` — pre-compaction flush tool arming (`persistenceToolNames: [memory_remember]`, `lookupToolNames: [memory_recall, memory_list]`) with flushId-based idempotency via the state store's `registerIfAbsent`.
4. `registerLearnContribution` (medium `memory`, toolNames `[memory_remember]`) for the `/learn` "remember this" flow.
5. Optional additive surfaces `registerMemoryPromptSupplement` and `registerMemoryCorpusSupplement`, which work even when memini does not own the memory slot.
6. A prompt-cache-friendly channel: static plugin guidance can move from per-turn prepend/appendContext into `PluginHookBeforePromptBuildResult.appendSystemContext`.

Two prerequisites constrain the work. First, the toolchain: `node_modules` is a broken pnpm-symlink hybrid and must be restored via `pnpm install` at the repo root (the workspace lockfile is canonical; pinned `openclaw` is 2026.12.17); the npm cache requires `--cache /tmp/npm-cache-memini` because `~/.npm` is root-owned. Second, manifest hygiene: a configSchema-parity test must assert that `openclaw.plugin.json`'s `configSchema` deep-equals `buildJsonPluginConfigSchema(typeboxConfigSchema)`, and `package.json` OpenClaw compat/build/minHostVersion metadata must be refreshed to the targeted host version.

## Decision Drivers

- Deep integration: memini should participate in the gateway's memory subsystem (search v2, status, doctor, Control UI overview, Active Memory, pre-compaction flush), not just inject context via hooks.
- Security preservation: every existing security semantic (sender access matrix, per-sender namespaces, per-model recall floor, opt-outs, guards) must stay byte-compatible and layer under the new surfaces.
- Backwards compatibility: the plugin must keep working on older hosts that lack the new surfaces.
- Prompt-cache efficiency: static guidance should not churn the prompt on every turn.
- Operability: doctor/status integration should use the supported external-plugin route rather than bundled-consumer-only APIs.

## Scope

In scope: the integration strategy for the OpenClaw memory plugin's use of the host's native memory surfaces, including the namespace deviation of `providerRuntime`, retention of the hook/tool path, health-route selection, flush-degradation behavior, the `appendSystemContext` migration, and the toolchain/manifest prerequisites.

Out of scope: changes to memini's server-side memory semantics, the sender-access policy design itself, any change to the host-version floor (kept as-is unless a later phase mandates more), and `plugin.yaml` (ClawHub packaging metadata only; no OpenClaw surface references it, so it is left alone).

## Considered Options

- Option A — Status quo: keep hooks + tools only; do not adopt the new native memory surfaces.
- Option B — Re-base on the native memory surfaces (providerRuntime, recallToolNames, providerFlushPlanResolver, registerLearnContribution, optional supplements, appendSystemContext) while retaining the existing hook/tool path underneath.
- Option C — Rewrite the plugin around `providerRuntime` only, dropping the hook/tool path.

## Decision

We will choose Option B: adopt OpenClaw's newer native memory surfaces so the plugin is more deeply integrated as a memory plugin, while keeping the existing hook-based recall/capture path intact as the fallback and security-enforcement layer.

Concretely:

1. Implement `MemoryPluginCapability.providerRuntime` (open/search/get/health/store/close handle) to feed gateway `memory.search` v2, `memory.status`, doctor, the Control UI Memory overview, post-compaction refresh, project recall, and Active Memory trigger/deep recall.
2. Declare `recallToolNames` on the capability (gated on `expose_tools`) so Active Memory deep recall uses `memory_recall`.
3. Implement `providerFlushPlanResolver` to arm pre-compaction flush tools (`persistenceToolNames: [memory_remember]`, `lookupToolNames: [memory_recall, memory_list]`), with flushId-based idempotency via the state store's `registerIfAbsent`.
4. Register a learn contribution via `registerLearnContribution` (medium `memory`, toolNames `[memory_remember]`) for `/learn` "remember this".
5. Optionally register `registerMemoryPromptSupplement` and `registerMemoryCorpusSupplement` (additive; they work even when memini does not own the slot).
6. Move static plugin guidance from per-turn prepend/appendContext into `PluginHookBeforePromptBuildResult.appendSystemContext` (prompt-cache friendly); dynamic recall blocks remain unchanged.
7. Restore the toolchain with `pnpm install` at the repo root before any code work (workspace lockfile canonical; pinned `openclaw` 2026.12.17; npm cache at `/tmp/npm-cache-memini`).
8. Add the configSchema-parity test (`openclaw.plugin.json` `configSchema` deep-equals `buildJsonPluginConfigSchema(typeboxConfigSchema)`) and refresh `package.json` OpenClaw compat/build/minHostVersion metadata to the targeted host version.

## Rationale

- Option B satisfies the deep-integration driver without sacrificing any security semantic: all existing controls stay byte-compatible and layer under the new surfaces — sender_access matrix, per-sender namespaces plus the `openclaw_identities` registry (fail-closed), the `recall_per_model_provider` floor, per-agent opt-outs, namespace precedence, handshake memoization, injection cooldown/dedupe, echo guard, `reinforce:false` on automatic search, and bearer transport guards.
- The hook/tool path is never removed because it is the fallback for older hosts and carries the sender_access and model-recall enforcement that the neutral runtime lacks.
- `providerRuntime` serves only the agent-level resolved namespace (`MemoryCallerContext` carries no `requesterSenderId`); per-sender isolation therefore remains a tool/hook-path feature. This deviation is documented rather than worked around.
- For health, `providerRuntime.health()` is the supported doctor/status route for external plugins; the `registerHealthCheck` (`openclaw/plugin-sdk/health`) surface is documented for bundled consumers only and is deliberately not built.
- The host-version floor stays as-is unless a phase mandates more; older hosts ignore `providerRuntime` gracefully, so Option B is backwards-compatible and reversible surface-by-surface.

## Consequences

Positive:
- memini participates in gateway `memory.search` v2, `memory.status`, doctor, the Control UI Memory overview, post-compaction refresh, project recall, and Active Memory trigger/deep recall.
- Static guidance becomes prompt-cache friendly via `appendSystemContext`; dynamic recall blocks are unaffected.
- Flush-time persistence becomes idempotent via flushId + `registerIfAbsent`, avoiding duplicate memories across retried flushes.
- Config-schema drift is caught by the parity test; host-version metadata stays accurate.

Negative:
- Two parallel integration paths (native surfaces plus hooks/tools) must be maintained and kept consistent.
- The `providerRuntime` agent-level-only namespace is a documented deviation from per-sender isolation; operators must understand that slot-level memory.search traffic is not per-sender filtered.
- The flush-tools arm degrades when `expose_tools:false` (host warns, plan is skipped) — accepted and documented.
- The toolchain repair (`pnpm install` with a redirected npm cache) is a prerequisite operational step that blocks code work until done.

Neutral or operational:
- Older hosts ignore `providerRuntime` gracefully; no host-version floor change is made by this decision.
- `plugin.yaml` is ClawHub packaging metadata only and is left alone.
- The hook-based recall/capture path remains the security-enforcement layer; any future change to it must re-validate the security semantics listed above.

## Alternatives Considered

### Option A: Status quo (hooks + tools only)

Keeps the current integration unchanged. Rejected: it leaves gateway `memory.search` v2, doctor, the Control UI Memory overview, Active Memory, and pre-compaction flush unimplemented for memini, so the plugin is a second-class memory provider on the target host.

### Option C: Rewrite around providerRuntime only

Maximum integration surface with a single path. Rejected: older-host fallback and sender-level security enforcement live in the hook/tool paths; dropping them would break compatibility and weaken the sender_access / model-recall guarantees.

### Adopting registerHealthCheck / doctorContract surfaces

A doctor-specific contribution on top of `providerRuntime.health()`. Rejected: these are bundled-consumer-only and unsupported for external plugins; `providerRuntime.health()` is the supported route.

## Follow-Ups

- Implementation tracking lives outside this ADR.
- Related ADRs: none (initial ADR for this topic).
- If a later phase mandates raising the host-version floor, or if `providerRuntime` gains requester-level context that changes the namespace deviation, a follow-up ADR must supersede or amend this one; this ADR is otherwise immutable once accepted.
