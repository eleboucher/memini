# ADR-0002: Migrate the memini static-guidance carrier to the host workspacePromptBuilder surface on OpenClaw >= 2026.12.18

## Status

Accepted — Amends ADR-0001 (decision 6: the `appendSystemContext` carrier for static guidance)

## Date

2026-12-26

## Relationship to Prior Decisions

This ADR AMENDS ADR-0001 (`0001-rebase-openclaw-memory-plugin-on-native-memory-surfaces.md`, Status: Accepted, immutable). ADR-0001 decision 6 moved static plugin guidance from per-turn prepend/appendContext into `PluginHookBeforePromptBuildResult.appendSystemContext`. This ADR replaces that carrier on host generations >= 2026.12.18 with the host-native `MemoryPluginCapability.workspacePromptBuilder` surface; the `appendSystemContext` carrier stands for host generations below 2026.12.18. Every other ADR-0001 decision (providerRuntime, recallToolNames, providerFlushPlanResolver, learn contribution, supplements, toolchain, manifest parity) is reaffirmed and unaffected.

## Context

openclaw/openclaw PR #218290 (merged 2026-12-16, first shipped in host release 2026.12.18; latest stable 2026.12.21) added `MemoryPluginCapability.workspacePromptBuilder`: a `MemoryPromptSectionBuilder` with params `{availableTools, citationsMode?, agentId?, agentSessionKey?, sandboxed?, projectKey?}` returning `string[]`, intended for the selected memory plugin's workspace guidance.

Verified against the 2026.12.21 host dist and the host docs (`sdk-overview/memory-and-context.md`: "Use promptBuilder for recall instructions and workspacePromptBuilder for workspace guidance… still includes the selected plugin's workspace guidance"):

- The system-prompt memory section is composed of the recall section (full mode only) plus workspace guidance. Workspace guidance renders in BOTH full and minimal/subagent modes, outside the `includeMemorySection` gate.
- Workspace guidance also lands in the workspace bootstrap context (`prepareAgentWorkspaceContext`) and survives recall-preparation failure.
- Only the SELECTED slot owner's builder renders: the host registrar strips `workspacePromptBuilder` from non-selected registrations.
- The bundled `memory-core` plugin itself now uses `workspacePromptBuilder` for its file instructions — the host's model is "the selected plugin guides".

Current memini state (ADR-0001 decision 6): the static guidance (the two "Long-term memory: memini …" lines from `staticPluginGuidance`) rides `PluginHookBeforePromptBuildResult.appendSystemContext` on every `recallHandler` return except the `enabled:false` kill switch. That channel is per-turn prepend/append-style context; it does not reach the canonical system-prompt memory section, minimal/subagent prompt modes, or the workspace bootstrap context.

Version-detection facts: the host exports the version as `OPENCLAW_VERSION` from `openclaw/plugin-sdk/agent-harness-runtime` (verified present in 2026.12.17/18/21; the package root import does NOT export it). Plugin floors are unchanged from ADR-0001: `peerDependencies` >= 2026.12.10 and `compat.pluginApi/install.minHostVersion` >= 2026.5.17 — the plugin must keep working across that whole window.

## Decision Drivers

- Host-native integration: static guidance should render on the surface the host provides for memory-plugin guidance, not on a hook-carried side channel.
- Coverage: guidance must appear in full AND minimal (subagent/cron) prompt modes and in the workspace bootstrap context, and survive recall-preparation failure.
- Backwards compatibility: hosts within the declared compatibility window (>= 2026.12.10) must not lose guidance, and >= 2026.12.18 hosts must not double-render.
- Fail-safe behavior: unknown, prerelease, or import-failure hosts must degrade to the legacy carrier, never crash plugin load or prompt rendering.
- Prompt-cache friendliness (inherited from ADR-0001 decision 6): static guidance must not churn the prompt per turn.

## Scope

In scope: the carrier and gating mechanism for memini's static guidance lines on OpenClaw hosts — the version gate, the capability re-registration strategy, the config source used by the builder, kill-switch semantics, slot-ownership behavior, the transition window, and the `openclaw` dependency bump to 2026.12.21.

Out of scope: dynamic recall blocks (unchanged), the sender-access matrix and per-sender namespace enforcement (hook/tool path unchanged), the host-version floors (`peerDependencies`, `compat.pluginApi/install.minHostVersion` — kept as-is per the ADR-0001 stance), and any ADR-0001 decision other than decision 6.

## Considered Options

- Option A — Status quo: keep `appendSystemContext` as the sole carrier on all hosts.
- Option B — Version-gated migration: add `workspacePromptBuilder` on hosts >= 2026.12.18 (numeric-segment gate on `OPENCLAW_VERSION`), keeping `appendSystemContext` for older hosts, with exactly one carrier active per host generation.
- Option C — Unconditional migration: drop `appendSystemContext` and use `workspacePromptBuilder` everywhere.
- Option D — Register both carriers simultaneously on all hosts.
- Option E — Live per-session config closure feeding the builder.

## Decision

We will choose Option B: migrate the static-guidance carrier to `capability.workspacePromptBuilder` on hosts >= 2026.12.18, AMENDING ADR-0001 decision 6. The `appendSystemContext` carrier stands for host generations below 2026.12.18. Exactly one carrier is active per host generation — no double-render.

Concretely:

1. Gate mechanism: numeric-segment comparison (NOT lexicographic — `2026.12.9 < 2026.12.18`) of `OPENCLAW_VERSION` against `2026.12.18`, read via dynamic import of `openclaw/plugin-sdk/agent-harness-runtime` in try/catch. Only clean stable versions match pure `^\d+\.\d+\.\d+$`; prereleases, garbage, empty, undefined, or import failure evaluate to false and select the legacy carrier. This is fail-safe: `appendSystemContext` still renders on those hosts, avoiding both guidance loss and double-render.
2. No top-level await (Node `require(esm)` rejects TLA modules, and the host loading mechanism is not contractually await-import) and no static named import (a link error on old hosts would break module load). Instead: a per-registration async settle after synchronous `register()` re-registers the capability with `workspacePromptBuilder` added, flipping the carrier state ONLY on successful re-registration (the host resolves same-pluginId registrations last-wins, so the re-registration replaces the prior capability wholesale — verified by tracing `resolveMemoryCapabilityRegistration`; the observable behavior is identical: the second registration wins wholesale, no double-render, no field loss). Failure logs a warning and keeps the legacy carrier.
3. Config source: the builder uses the register-time baseline (`resolveConfig(api.pluginConfig)` + `client.baseUrl`), NOT per-session live config. Documented deviation: with `namespace_per_agent:false` and a server/env pin, the guidance line shows the DECLARED namespace (orientation text only; security-critical recall/capture routing still uses the resolved namespace on the hook path). In the default per-agent mode the text is byte-identical to the legacy carrier (template + baseUrl are config-declared, not handshake-overridable). `params.availableTools` is deliberately UNUSED — static-text doctrine; the two lines make no tool-dependent claims.
4. Kill switch: `enabled:false` makes the builder return `[]` (the hook path already returns `undefined`) — guidance-free semantics are unchanged on both carriers.
5. Slot ownership caveat: on >= 2026.12.18 hosts where another plugin owns `plugins.slots.memory`, the host strips memini's `workspacePromptBuilder` (the registrar strips non-selected registrations), so static guidance disappears for a sidecar memini. Hooks/tools/recall are unaffected. Accepted: the README/Install already instruct claiming the slot; the host's model is "the selected plugin guides".
6. Transition window: a prompt build in flight during the one-time settle microtask (hot reload with an active session) could duplicate guidance for at most one system prompt; it self-heals next turn. Probability ~0 (the settle resolves ~one microtask at plugin load). Documented, accepted.
7. The builder is wrapped in a thin try/catch returning `[]` — the host's system-prompt render path calls the builder UNWRAPPED, so a throwing builder would crash prompt rendering. Defense-in-depth.
8. Dependency bump: `openclaw` devDep and `build.openclawVersion` move 2026.12.17 -> 2026.12.21 (latest stable; AGENTS.md rule 3). `peerDependencies` and the `compat`/`minHostVersion` floors are UNCHANGED (ADR-0001 stance).

Phrasing correction note: the system-prompt memory section manifest entry is `region:'dynamic'` with stable content. ADR-0001 decision 6's "prompt-cache-friendly" meant "not on the per-turn prepend/append channel", which still holds — the new carrier keeps that property and adds minimal/subagent-mode rendering plus workspace-bootstrap inclusion.

## Rationale

- Option B is the only option that simultaneously satisfies host-native rendering (canonical memory section, minimal/subagent modes, workspace bootstrap, survival of recall-preparation failure), zero regression on hosts 2026.12.10–2026.12.17 (legacy carrier byte-identical), and no guidance loss on prerelease/unknown hosts (fail-safe to legacy).
- The numeric-segment gate is required because lexicographic comparison misorders `2026.12.9` vs `2026.12.18`; the pure-stable regex plus try/catch makes every non-clean input fall back to the carrier that is already proven on those hosts.
- The async settle after synchronous `register()` avoids both TLA and static-import crash risks on old hosts, and the flip-on-success rule guarantees exactly one active carrier: a failed re-registration leaves the legacy path untouched.
- The register-time config baseline avoids cross-session contamination and first-render ordering races; the only observable cost is the declared-vs-resolved namespace cosmetic deviation, which is documented and does not touch routing.
- This follows the host's own precedent: the bundled memory-core plugin uses `workspacePromptBuilder` for its file instructions.

## Consequences

Positive:

- Guidance renders on the host-native surface: canonical system-prompt memory section in full AND minimal (subagent/cron) prompt modes, workspace bootstrap context, and it survives recall-preparation failure.
- No regression on hosts 2026.12.10–2026.12.17: the legacy `appendSystemContext` carrier is byte-identical there.
- No guidance loss on prerelease/unknown hosts: every non-clean version or import failure falls back to the legacy carrier (fail-safe).
- Consistent with how the host expects memory plugins to guide (memory-core precedent).

Negative:

- Sidecar installs on >= 2026.12.18 hosts (another plugin owns `plugins.slots.memory`) lose the static guidance line, because the host strips non-selected registrations' builders. Documented; claiming the slot is operator-instructed in README/Install.
- Base-mode (`namespace_per_agent:false`) with a server/env pin shows the DECLARED namespace in the guidance line. Cosmetic — orientation text only; security-critical recall/capture routing is unaffected (hook path uses the resolved namespace).
- Theoretical one-prompt transition duplication on hot reload while a prompt build is in flight; self-heals next turn.
- Larger lockfile churn for the 2026.12.21 bump (new transitive deps); the churn must stay confined to the openclaw subtree.

Neutral or operational:

- Exactly one carrier is active per host generation; no host runs both. Kill-switch (`enabled:false`) semantics are identical on both carriers.
- The ADR-0001 host-version floors are unchanged; this is a surface migration, not a floor raise.
- The lockfile bump must remain openclaw-subtree-confined and be verified with the existing configSchema-parity test.

## Alternatives Considered

### Option A: Status quo (appendSystemContext everywhere)

Rejected: it misses the host-native workspace-guidance surface — the canonical system-prompt memory section, minimal/subagent-mode rendering, and workspace-bootstrap inclusion. `appendSystemContext` remains only as the legacy fallback for hosts below 2026.12.18.

### Option C: Unconditional migration (drop appendSystemContext)

Rejected: hosts < 2026.12.18 within the declared compatibility window (floors >= 2026.12.10) would silently lose static guidance.

### Option D: Register both carriers simultaneously

Rejected: double-render on >= 2026.12.18 hosts, where both channels are active.

### Option E: Live per-session config closure for the builder

Rejected: cross-session contamination and first-render ordering races; it would degrade to the register-time baseline anyway.

### Static import of OPENCLAW_VERSION / top-level await

Rejected: a static named import link-errors on old hosts and breaks module load; TLA modules are rejected by Node `require(esm)` and the host loading mechanism is not contractually await-import. Either risks a plugin-load crash on the older half of the compatibility window.

## Follow-Ups

- Implementation tracking lives outside this ADR.
- Related ADRs: ADR-0001 (amended at decision 6; all other decisions reaffirmed).
- When the plugin's minimum supported host generation eventually rises to 2026.12.18, a future ADR may retire the legacy `appendSystemContext` carrier; until then both carriers are maintained deliberately.
