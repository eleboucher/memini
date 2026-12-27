# memini + OpenClaw

OpenClaw is a self-hosted gateway that drives coding agents and exposes a
pluggable **memory slot** (`plugins.slots.memory`). memini ships a native
extension in [`plugin/`](plugin/) that claims that slot: it recalls relevant
memories before the agent starts and captures completed turns afterwards, with
no tool calls required from the agent.

## Recommended: native memory-slot extension

What it wires (via `api.registerMemoryCapability` + two hooks):

- **`before_prompt_build`** — searches memini for the incoming prompt and
  injects the matches as context. It excludes the current session's own
  captured turns (via `exclude_metadata`), so a turn still in the live transcript
  isn't echoed back as "long-term memory" the next turn; captures from earlier
  sessions are still recalled. Automatic searches send `reinforce: false`, so
  injection does not increase access counts or extend memory retention; explicit
  `memory_recall` tool calls still reinforce. The injected `<memini-recall>`
  block labels memories as historical reference data, not current user input
  or instructions.
- **`agent_end`** — stores the completed user/assistant turn back into memini
  (episodic, tagged with the session id) so it can be recalled later. This is a
  raw-conversation hook, so it requires `hooks.allowConversationAccess: true`
  (see config below); without it OpenClaw withholds `event.messages` and capture
  silently no-ops.

### Install

Upgrade the memini server alongside the plugin: servers without the search
`reinforce` field reject automatic recall. The plugin keeps the flag on retries
so it cannot silently restore reinforcement. To keep captured turns without
building durable facts at write time, set `MEMINI_DISTILL_ON_WRITE=false` on the
server. Usage-driven promotion remains enabled.

From ClawHub (recommended) — a tracked install OpenClaw's plugin updater keeps
current (`openclaw plugins update @eleboucher/memini`):

```bash
openclaw plugins install clawhub:@eleboucher/memini
```

Or from a checkout of this repo — the plugin is a TypeScript source tree that
needs a build before it can be loaded:

```bash
cd integrations/openclaw/plugin
npm install
npm run build
mkdir -p ~/.openclaw/extensions/memini
cp -r dist openclaw.plugin.json package.json plugin.yaml ~/.openclaw/extensions/memini/
```

### Publish to ClawHub

Publish the packed npm artifact, not the checkout directory. A local dependency
tree can be hundreds of megabytes, while the release archive contains only the
built bundle and plugin metadata:

```bash
cd integrations/openclaw/plugin
npm run publish:clawhub
```

The command requires the authenticated `clawhub` CLI and writes its temporary
archive under `.clawhub/`. To inspect the exact artifact without publishing,
run `npm run pack:clawhub`.

Claim the memory slot in `~/.openclaw/openclaw.json`:

```json
{
  "plugins": {
    "slots": { "memory": "memini" },
    "entries": {
      "memini": {
        "enabled": true,
        "hooks": { "allowConversationAccess": true },
        "config": {
          "base_url": "http://localhost:8080",
          "namespace": "openclaw",
          "namespace_per_agent": true,
          "namespace_template": "{namespace}-{agent}",
          "fallback_on_error": true,
          "timeout_ms": 30000,
          "expose_tools": true
        },
        "tools": {
          "allow": ["memory_recall", "memory_list", "memory_remember", "memory_forget"]
        }
      }
    }
  }
}
```

The `tools.allow` allowlist is required for the four explicit tools to be sent
to the model — they're declared `optional: true` in the manifest so OpenClaw
won't auto-expose them.

If memini requires auth, set `MEMINI_API_KEY` in the gateway environment (the
plugin sends it as `Authorization: Bearer …`; set `MEMINI_REQUIRE_HTTPS=1` to
refuse sending it over plaintext HTTP). Restart OpenClaw.

`base_url` can also be omitted from `config` and supplied via the
`MEMINI_BASE_URL` env var; the `config` value wins when both are present.

Set `home` (or the `MEMINI_HOME` env var, `config` wins) to the caller's
personal namespace — every request then carries `X-Memini-Home`, which server-side
`visibility: "personal"` writes and the read-set's home leg land in. Unset
means no home leg; there is no derivation, just this explicit config/env pair.

### Namespace resolution

```
1. MEMINI_NAMESPACE       local env override, wins outright
2. server-side pin        set with memini-namespace, stored on the memini server
3. the `namespace` config sent to the server as the declared namespace
4. "openclaw"             the default
```

Then `namespace_prefix`, `namespace_template` and per-agent nesting apply on top,
exactly as before.

The plugin resolves its namespace through the config handshake
(`POST /v1/handshake`): each session it sends the server a small set of gateway
facts — the daemon's working directory path and the declared namespace (the
`namespace` config value, else `openclaw`) — and uses whatever the server
resolves. A **pin** recorded for this install's working directory beats the
declared value (that is the point of pinning); otherwise the declared value
stands. When the server is unreachable, the plugin falls back to the declared
value, so behavior degrades to exactly what the config says. The handshake is
memoized in memory for ten minutes; setting or clearing a pin drops the memo,
so a change applies on the very next turn.

Note what is _not_ in that list: OpenClaw does **no git derivation**, and that
is deliberate. It is a gateway harness, where the working directory is the
daemon's, not a project's, so the default is the literal `openclaw` rather
than a guess at a repo. The pin's identity is that same daemon working
directory (`path:<cwd>` on the server) — stable per install, and never
confused with a git checkout the daemon happens to sit inside.

`MEMINI_NAMESPACE` overrides everything **including a pin** for this plugin. A
gateway is a long-lived, per-machine install, and an operator's explicit local
env pin should never be silently shadowed by server state. Prefer a pin (or
the `namespace` config) for a durable choice; keep `MEMINI_NAMESPACE` as the
temporary big hammer.

### Commands

| Command            | What it does                                                         |
| ------------------ | -------------------------------------------------------------------- |
| `memini-status`    | Effective settings, resolved namespace **with provenance**, warnings |
| `memini-namespace` | Show, set, or clear the server-side namespace pin for this install   |

Recall shaping (both optional, matching the opencode/Claude Code plugins):
`recall_limit` (max memories per turn, default **5**) and `recall_max_tokens`
(hard token ceiling on the recall block, default **250** — an explicit `0` is
treated as unset and falls back to that shared default, so the cap cannot be
disabled from config; set a higher value to fit a raised `recall_limit`, the
tail is dropped with a truncation footer). `recall_max_tokens` also reads
`MEMINI_INJECT_RECALL_MAX_TOK`, and `MEMINI_INJECT_LABELS` (`tier`, `confidence`,
`age`) toggles the per-bullet tag prefix.

`recall_budget_ms` (config; also `MEMINI_RECALL_BUDGET_MS`, config wins,
default **2000**) is how long automatic recall may hold up a turn. Past it the
turn proceeds without recalled memories; set a value above your server's search
latency if it reranks slowly, or `0` to wait for `timeout_ms`. Capture and the
explicit tools keep `timeout_ms`. When the ten-minute handshake cache has
expired and the server does not answer, the turn can wait up to 2.5 seconds for
the handshake instead. The host's own limit on `before_prompt_build`
is `timeout_ms` (the plugin passes it when registering the hook); OpenClaw's
`hooks.timeouts.before_prompt_build` or `hooks.timeoutMs` in the plugin entry
override it.

`recall_position` controls where automatic recall is placed. It defaults to
`"prepend"`, preserving existing behavior. Set it to `"append"` to place recall
after the current prompt, keeping the existing conversation prefix stable for
provider prefix caching.

The **repeat-injection cooldown** keeps an already-injected memory from being
re-served on every step. It is windowed on two dimensions, and an injected id
is suppressed while inside _either_ window and re-served once **both** lapse:

- `inject_cooldown_ms` (config; also `MEMINI_INJECT_COOLDOWN_MS`, default
  **1800000** = 30 min, `0` disables it) — the **time** window an injected id
  is held back before it may re-serve.
- `inject_cooldown_prompts` (config; also `MEMINI_INJECT_COOLDOWN_PROMPTS`,
  default **3**, `0` disables it) — the **prompt** window. OpenClaw's
  `before_prompt_build` fires per agent _step_, not per user message, so this
  window **counts completed agent turns** (`agent_end`, which fires once per
  turn) — the closest thing to "user prompts" this host can honestly count.
  Steps within a turn never advance it, and until the session's first turn
  completes the prompt dimension is inert (time-only), so a host that never
  fires `agent_end` degrades to the time window rather than to
  suppress-forever.

Setting **both** knobs to `0` restores the prior suppress-forever behavior.

Capture filtering: cron/heartbeat turns are skipped by default (`skip_system_turns`),
runtime `(untrusted metadata)` preambles are stripped, and turns beginning with a
`[cron:` / `[Subagent Context]` marker (even behind a `User:` label) are dropped.
As an extra backstop, `min_capture_chars` (env `MEMINI_MIN_CAPTURE_CHARS`, default
**0** = off) drops a capture whose stripped user turn is shorter than N characters —
set it (e.g. `30`) if a gateway still emits short residual-noise turns.

`capture_skip_patterns` (a list of substrings, default empty) drops any turn that
contains one of them, matched case-insensitively across both the user and assistant
text. Unlike the `[cron:` / `[Subagent Context]` markers above — which must prefix the
user turn — these match anywhere, so they catch structured markers an integration emits
mid-reply (e.g. a tool-invocation block like `type: image generation task`) that would
otherwise be captured verbatim as a durable "fact".

Text wrapped in `<private>…</private>` is removed from the recall query and from
both sides of a captured turn before anything is sent, ahead of the filters
above. An unclosed `<private>` removes everything after it; a prompt that is
private in full is not searched, and a turn whose user message or reply is private
in full is not captured. The message still reaches the model.

**Relevance is floored server-side, not here.** Recall requests carry
`min_rank_score`, which floors the final composite score — the value the
response `score` field and the activity feed show — after re-ranking.
`recall_min_score` (config; also `MEMINI_INJECT_RECALL_MIN_SCORE`, and the
same-named server settings key) defaults to **0.5**; `0` disables it. The
server enforces the floor, floored hits stay visible in the activity feed
marked as filtered, and a server too old for `min_rank_score` pays one
400-retry before the client applies the same cut locally — as do values ≥ 1,
which sit outside the server's valid `[0,1)`.

> > > > > > > eaccee5 (docs: correct relevance-floor and recall-cap documentation)

Treat `0.5` as a serve-guard, not a relevance verdict. It is calibrated
against near-zero-signal queries landing in the low composite range, not
against any model's score distribution — and the composite scale is
backend-relative. With a cross-encoder reranker the composite rides that
model's scale: a saturating reranker (jina-reranker-v2 class) puts essentially
every candidate above 0.5, and a cut that bites sits far higher (measured on
one such backend: 20/20 candidates clear 0.5, none clear 0.95). Sample the
scale before raising it — the response `score` field and the feed's floored
entries are exactly what the server compares — and note that precision
gating on a reranked backend belongs to the server's `MEMINI_RERANK_MIN_SCORE`
(see the tuning-recall guide for the bench sweep), not this knob.

Why the default is not a calibrated quality bar: with the default MiniLM
embedder, neither score separates relevance (`cmd/bench -vec-gate`): the
**fused score** is min-max-normalised within its candidate pool
(`internal/search/fusion.go`), so the pool's best lands ~1.0 regardless of
absolute relevance, and the **raw vector score** doesn't separate either —
across 240 LongMemEval queries the top score for a relevant namespace (median
0.469) overlaps the top for a foreign one (median 0.448), so any floor tuned
to suppress the irrelevant case guts real recall (at 0.46, recall drops
98%→61%). Bounding per-turn volume stays `recall_limit`'s job.

Memory is isolated **per agent by default** (`namespace_per_agent: true`): each
agent reads and writes its own scope, resolved from the agent id on each hook
event and formatted by `namespace_template`. This prevents subagents sharing one
gateway from poisoning each other's memory:

- `"{namespace}-{agent}"` (default) → `openclaw-miso`, `openclaw-saffron`, …
- `"{agent}"` → `miso`, `saffron`, `matcha`

When an event carries no agent identity, it falls back to the base `namespace`
(`openclaw`), so unattributable sessions (cron, heartbeat) still get shared
memory rather than being dropped. Set `"skip_without_agent": true` to skip those
sessions entirely instead.

`skip_without_agent` only drops turns with **no** agent identity. A heartbeat or
cron run _is_ agent-attributed (it reuses the agent's main session), so without
further gating it would pull long-term memory into the poll and get captured as
episodic noise. To prevent that, `"skip_system_turns"` is **on by default**:
recall **and** capture are skipped for system-initiated runs. Set
`"skip_system_turns": false` to recall/capture on them as before. A run is
system-initiated when OpenClaw's `ctx.trigger` (set per run to `user`,
`heartbeat`, or `cron`) matches one of `system_kinds` (default
`["heartbeat", "cron"]`, matched case-insensitively; override for custom
triggers).

To share **one** memory across all agents (the previous default), set
`"namespace_per_agent": false`. If you previously ran with shared memory and want
to separate already-pooled agents, see `memini namespace split` below.

### Per-agent capture/recall (`agents`)

The slot's automatic capture and recall run for every agent on the gateway, and
the tuning knobs (`min_capture_chars`, `recall_limit`, `inject_cooldown_*`, …)
are global — silencing a lightweight utility bot whose turns are trivial
("thanks!" → "you're welcome") would also degrade persona agents whose
turn-fed memory is healthy. The `agents` map opts individual agents out,
keyed by the agent id OpenClaw resolves (the `agentId` on hook contexts, or
the agent segment of the session key):

```json
"config": {
  "namespace_per_agent": true,
  "agents": {
    "utils":    { "capture": false, "recall": false },
    "digest":   { "capture": false }
  }
}
```

- `capture: false` — `agent_end` stops capturing that agent's turns. With
  `recall` left on the agent is **recall-only**: it still gets automatic
  injection, and its memories accumulate only from its own explicit
  `memory_remember` calls.
- `recall: false` — no automatic injection for that agent, and no search
  request at all. The **explicit tools are unaffected**: `memory_recall` /
  `memory_remember` still work, because they are deliberate model actions —
  `expose_tools` is the lever that hides those.

Matching is per agent id, verbatim and case-sensitive; unset flags default to
on, unlisted agents keep full behavior. A capture-off agent that still recalls
keeps its completed turns counted for the `inject_cooldown_prompts` window, so
its repeat-injection cooldown stays correct.

### Per-sender namespaces (`namespace_per_user_or_sender`, `openclaw_identities`)

Both keys are **off/empty by default**. When `namespace_per_user_or_sender`
is true, the sender detected on each turn becomes a third namespace leg:

```
<parent>/<agent>/<sender>
```

e.g. with `namespace: "acme"` (plus an optional `namespace_prefix`), agent
`main`, and a Discord sender the registry knows as `alice`, recall and capture
land on `acme/main/alice`; a channel sender the registry does NOT know keeps
its raw leg: `acme/main/discord-100000000000000001`. `/memini-status` shows
the feature, the resolved child namespace for the status surface, and the
registry size.

**`namespace_template` is superseded while the feature is on**: the agent is a
mandated segment of `<parent>/<agent>/<sender>`, not a template substitution —
`namespace_per_agent`/`namespace_template` keep configuring the off path only.

The keys come as a pair because a raw channel sender id (`100000000000000001`
on Discord) is not human-meaningful — the `openclaw_identities` registry lets
the operator attest which OpenClaw person that id belongs to, so memory can
be scoped per person instead of per channel account:

```json
"config": {
  "namespace_per_user_or_sender": true,
  "openclaw_identities": {
    "alice": {
      "profile_id": "prof_8f2c…",
      "channel_accounts": [
        { "channel": "discord", "account_id": "team-bot", "sender_id": "100000000000000001" }
      ]
    },
    "bob": {
      "channel_accounts": [ { "channel": "telegram", "sender_id": "777" } ]
    }
  }
}
```

- `namespace_per_user_or_sender` — when true, the sender detected on the turn
  becomes a third namespace leg: `<parent>/<agent>/<sender>`. Off by default.
- `openclaw_identities` — a Record<identity name, row>. Each row may carry a
  `profile_id` (the person's OpenClaw profile id, so their Control UI turns
  converge on the same identity) and `channel_accounts` (the channel accounts
  that sender was seen on).

Matching is **exact and case-sensitive** on the raw `(channel, account_id,
sender_id)` triple — no normalization, no fuzzy matching. An omitted
`account_id` means OpenClaw's `default` account. If two identities claim the
same triple, the first wins and the collision is reported — at gateway startup
in the log, and under `/memini-status` WARNINGS
(`openclaw-identity-collisions`). The same warning fires when two identity
names sanitize to one namespace segment (`bob!` and `bob@` both place at
`bob`, so their memory would merge), or when a name has no usable segment.

Resolution is **config-declared on purpose**: OpenClaw's channel-identity-link
gateway methods require `operator.admin` and reject external plugins, so this
plugin cannot ask the host whether a channel sender is a known person. The
registry is the operator's attestation instead — the same trust model as the
`agents` map above. Treat it as an access-control-relevant declaration: only
list links you have verified.

#### Fail-closed turns

Automatic recall and capture fail **closed**: when a sender cannot be
attributed, the turn makes no memini call at all instead of pooling into
shared memory — that pooling is exactly the leak this feature prevents. Every
skip is logged once per session at warn level, with the reason code only (raw
sender ids are untrusted, provider-scoped input and are never logged):

| Situation                                                                                            | Result                               |
| ---------------------------------------------------------------------------------------------------- | ------------------------------------ |
| channel context present, host labeled no sender (`no_channel_sender_id`)                             | recall + capture skipped             |
| sender id present, host labeled no channel (`sender_without_channel`)                                | recall + capture skipped             |
| no agent id on the turn (`no_agent_id`) — `<parent>/<agent>/<sender>` cannot be built                | skipped                              |
| sender id sanitizes to an empty segment (`invalid_segment`)                                          | skipped                              |
| composed namespace fails validation or exceeds 256 bytes (`invalid_namespace`, `namespace_too_long`) | skipped                              |
| no sender signal AND no channel context (`no_sender`)                                                | **falls back** to agent-level memory |

The `no_sender` fallback is deliberate: the surfaces that carry no sender
signal at all are the operator's own — Control UI hooks, the CLI, system
turns — and host admission already gates them; they are not external-sender
turns. A channel context WITHOUT a sender is the opposite case — external
traffic the host failed to label — and is never fallen back onto. OpenClaw's
own `webchat` channel (Control UI, TUI) does not count as channel context
unless the turn carries a sender id. If a Control UI turn reports another
channel, it is indistinguishable from unlabeled external traffic and is skipped.

**Control UI hooks vs tools**: a Control UI turn carries the host-verified
`requesterProfile`, so its leg converges on the person's identity when the
registry maps that profile id. The AUTOMATIC path additionally has the
`no_sender` fallback above; the explicit `memory_*` tools have **no fallback**
— a fail-closed tool call returns its existing empty/error result carrying the
reason (`memini: per-sender memory unavailable for this turn (<reason>)`) and
makes no server call, because a deliberate model action must never silently
write into a shared pool.

#### What per-sender isolation does NOT cover

- **`scope: "full"` ancestor inheritance** — a recall still reads the
  ancestors of the child namespace; the feature scopes the project leg, not
  the read width.
- **The `home` leg** — `home`/`MEMINI_HOME` contents merge into EVERY sender's
  read set. Unset `home` for strict isolation (`/memini-status` notes this
  when the feature is on).
- **Group sessions** — the recall toggle is keyed by session, so a group chat
  sharing one session key toggles recall for all its senders. Sender legs
  still separate what each sender writes and recalls.
- **`memory_remember` `visibility`** — when the feature is on, a non-`project`
  `visibility` is not forwarded: the write lands in the sender's own namespace,
  where an ancestor/personal chain does not exist, and the result carries a
  `visibility_note` saying so. With the feature off, visibility is forwarded
  verbatim as before.
- **Identity name collisions** — two registry names that sanitize to the same
  leg share ONE pool and are warned about at startup (see above). Raw channel
  sender ids do not collide: one that sanitizing would change (`a!b`, `+1555…`,
  `@bob:example.org`) gets a hash of the raw id appended
  (`irc-a-b-<16 hex digits>`). A registry name shaped like an
  unresolved channel leg (e.g. `discord-123`) also shares the pool of the raw
  Discord sender `123`; avoid `<channel>-<id>` shaped identity names.

#### Migration

Flipping the key on relocates memory: existing turns live under the old
`<parent>-<agent>` (or base) namespaces and are not recalled from the new
child namespaces. Split them first with `memini namespace split --from <base>`
(the same migration the per-agent flip above uses), or keep the key off.

Memory captured under v0.7.48 or earlier for an unregistered sender whose id
contains characters outside `A-Z a-z 0-9 . _ -` stays under the old leg without
the hash. That leg may mix several senders, so check it before moving it.

### Access matrix (`sender_access`)

An **allow/deny floor** for recall and capture, keyed by `(agent, sender)`.
Independent of `namespace_per_user_or_sender` — it works with shared
namespaces too — and **absent/empty means off** (every path stays
byte-identical; the two keys compose, see below).

```jsonc
"sender_access": {
  "default": "allow",            // "allow" | "deny" — policy for UNLISTED pairs (default "allow")
  "agents": {
    "main": {
      "alice": {},                                    // openclaw identity label
      "discord/100000000000000001": {},               // channel + raw sender id (any account)
      "discord/team-bot/100000000000000001": {},      // exact raw triple
      "*": { "capture": false }                       // agent-wide fallback row
    }
  }
}
```

Flags are `capture` (the save side) and `recall`, mirroring the
[per-agent vocabulary](#per-agent-capturerecall-agents) above; **unset flags
within a matched row default ON**. Sender keys are parsed at normalize time
into structured specs:

| Key form                     | Matches                                                                                                                                                                                                               |
| ---------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `alice`                      | an openclaw-kind **resolved** identity with that exact raw id — a channel sender the `openclaw_identities` registry resolved to `alice` matches this row (this is how "allowlist specific OpenClaw identities" works) |
| `channel/senderId`           | channel equality AND raw senderId equality, any account — also when the registry resolved that sender to a label                                                                                                      |
| `channel/accountId/senderId` | exact raw triple — the same native id on a **different account does NOT match** (mirrors OpenClaw's binding model); also when the registry resolved that sender to a label                                            |
| `*`                          | the agent-wide fallback row (reserved: never a valid sender segment)                                                                                                                                                  |

Malformed keys (not 1-3 slash-separated non-empty parts) are **dropped with a
warning** — surfaced under `/memini-status` WARNINGS
(`sender-access-config-problems`) — drop-don't-coerce, same as the `agents`
and `openclaw_identities` maps. Sender keys that collide after trimming (e.g.
`"alice"` and `" alice "`) are **first-wins**: the first row is kept, the
duplicate is dropped with a warning (agent keys such as `"main"` and
`" main "` follow the same rule) — the same doctrine as the `openclaw_identities`
registry. Matching is **raw, case-sensitive `===` on trimmed components — never
sanitized forms**: a sanitized namespace segment could collide two distinct
senders onto one row, which is how an allowlist would be spoofed (the
anti-spoof invariant).

**Matching order**: exact row for the resolved sender → the agent's `*` row →
the global `default`. When a sender matches more than one exact row (a channel
row `discord/123` AND a triple row `discord/acct/123`), the most specific kind
wins regardless of config key order: **triple > channel > label**. A sender
the registry resolved to `alice` still matches rows written for its raw
account, so registering an account never silently disables its rows, and a
`discord/123` row beats the `alice` row for that account. A matched
row replaces the `*` row; rows are never merged.

**Precedence** (each layer AND-ed with the next; the matrix is the OUTER,
STRICTER floor):

```
enabled kill switch > skip_system_turns > MATRIX DENY >
per-sender namespaces > per-session toggle / agents policy > execution
```

The matrix deny **precedes the toggle** because the toggle is a SOFT layer: a
`/memini-recall on` (or the Control UI toggle) can never re-grant a sender the
matrix denied — the matrix check runs before the toggle store is even
consulted. That is what makes the matrix a security boundary rather than
another tuning knob.

#### DENY-BY-DEFAULT recipe

```jsonc
"config": {
  "sender_access": {
    "default": "deny",
    "agents": {
      "main": {
        "alice": {},   // only identities you have verified via openclaw_identities
        "bob": {}
      }
    }
  }
}
```

Unlisted channel senders get **no recall and no capture**; the listed
identities flow normally. `/memini-status` notes the deny default (and flags
label rows that can likely never match because `openclaw_identities` is
empty).

**Documented bypasses** (by design): senderless operator surfaces — Control UI
hooks, the CLI, system turns — never consult the matrix, so deny-by-default
cannot self-lock-out the operator. A channel context WITHOUT a sender, or a
sender id WITHOUT a channel, is the opposite case: external traffic the host
failed to fully label — it falls to the `default` policy (a deny default
denies it), closing the bypass hole.

**Control UI TOOL turns are NOT a bypass**: a Control UI tool call carries the
host-verified `requesterProfile` — a sender signal — so under `default: "deny"`
it is subject to the matrix and DENIED unless allowlisted. Allowlist it with a
label row keyed by the profile's registry label (when its `profile_id` is
registered) or by its raw profile id:

```jsonc
"sender_access": {
  "default": "deny",
  "agents": {
    "main": {
      "alice": {},         // registry label: profile_id "prof_8f2c…" registered under "alice"
      "prof_9d11abcd": {}  // or the raw profile id, when not registered
    }
  }
}
```

The bypass applies only to senderless surfaces — Control UI HOOK turns, the
CLI, system turns; anything carrying a `requesterProfile` or a channel sender
runs the matrix.

#### Tool gating

The explicit `memory_*` tools are gated too — a **deliberate deviation** from
the tuning doctrine ("tools follow `expose_tools`"): the matrix is a security
boundary, not a preference. `memory_recall` / `memory_briefing` /
`memory_list` gate on `recall`; `memory_remember` / `memory_forget` gate on
`capture` (`forget` is a destructive write-side action). A denied call
returns its existing empty/error tool shape with a generic note (no config
details) and makes **no server call**; the check runs before namespace
resolution. Slash commands and the Control UI recall toggle are NOT gated —
operator/UX surfaces (the host gates command senders via
`isAuthorizedSender`); the toggle they write is a soft layer the matrix can
never re-grant through. The same tool-gating pattern applies to the
[per-model / per-provider recall policy](#per-model--per-provider-recall-recall_per_model_provider)
below — with one difference: there only the three READ tools are gated,
because capture and the write tools write to the user's own store, not to
the model provider.

**Interaction with `namespace_per_user_or_sender`**: independent keys that
compose. The matrix decides WHETHER a sender gets memory at all; per-sender
namespaces decide WHERE it lands. Either, both, or neither can be on.

### Per-model / per-provider recall (`recall_per_model_provider`)

A **model-keyed recall floor**: which model providers / models may RECEIVE
recalled memories at all. Recall injection and the `memory_recall` /
`memory_briefing` / `memory_list` results are delivered into prompts sent
to whatever model provider the host resolved for the turn — a
personal-subscription or free-tier cloud provider that lacks
zero-data-retention (ZDR) or trains on inputs by default is a leak risk for
your personal/sensitive memories. This key keeps recall for local models
and ZDR-certified cloud models while shutting it off for the rest.
**Opt-in**: absent, the feature is off and every path stays byte-identical.

```jsonc
"recall_per_model_provider": {
  "default": "allow",             // "allow" | "deny" — policy for UNLISTED providers/models (default "allow")
  "local-model": { "enabled": true },                 // provider-level default for this provider
  "openai-codex-subscription": { "enabled": false },  // deny every model on this provider
  "my-llm-gateway-proxy": {                            // per-model entries inside a provider row
    "qwen-local-model-2": true,
    "gpt-5.6-sol": false,
    "claude-opus-5.5-zdr": true
  }
}
```

Semantics:

- `default: "allow"` (the default) is **denylist** behavior: unlisted
  providers/models keep full recall. `default: "deny"` is **allowlist**
  behavior and **fails closed** — including on turns the host cannot
  attribute a model to (no provider/model identity reported).
- Each provider row carries the reserved boolean key `enabled` (the
  provider-level default) plus any number of `modelId: boolean` per-model
  entries. Reserved names: `default` (the policy slot) and `enabled` (the
  row key) cannot be used as literal provider/model ids inside these keys;
  a provider literally named `default` is dropped with a warning.
- The **specificity ladder** resolves each turn (first match wins):
  1. exact provider+model entry (inside the provider row);
  2. the provider row's `enabled`;
  3. the `default` policy.
- Per-model rules live INSIDE their provider row on purpose: the same model
  id can be served by different providers with different data-retention
  terms — you may have BOTH a personal Codex subscription providing
  `gpt-5.6-sol` with no ZDR AND a work enterprise subscription providing a
  ZDR `gpt-5.6-sol`. A model id only ever means something under its parent
  provider, so a per-model exception goes inside the provider row (ladder 1)
  and beats that provider's own default (ladder 2).
- **Hard floor**: a denied model/provider cannot be re-granted by
  `/memini-recall on`, the Control UI toggle, or `agents.<id>.recall` — the
  policy check runs before the toggle store is even consulted (same doctrine
  as the [access matrix](#access-matrix-sender_access)). An **allowed**
  model is NOT a re-grant either: the soft layers still decide within what
  the table permits (a `/memini-recall off` session stays off).
- **Scope**: the floor gates automatic recall injection and the three READ
  tools (`memory_recall`, `memory_briefing`, `memory_list` — a denied call
  returns its existing empty/error shape with a generic note and makes no
  server call). Capture (`agent_end`) and the write tools (`memory_remember`,
  `memory_forget`) are NOT gated: they write to the memini server — the
  user's own store — not to the model provider. The floor gates new
  retrieval only: recall results already in the session transcript are not
  withdrawn, so after switching (or failing over) to a denied model, start a
  new session.
- **Matching** is exact, trimmed, and case-sensitive (no case folding,
  prefix, or wildcard in v1): copy provider/model ids verbatim from your
  host's catalog, and use the bare model id, not `provider/model`. A rule
  that does not match is silently ignored, so under `default: "allow"` a
  mistyped id fails open and recall still reaches that provider. For
  privacy-critical setups prefer `default: "deny"`, where a mistyped id
  fails closed instead.
- **Absent identity / older hosts**: a turn that carries no model identity
  falls through to the `default` policy — denylist users are unaffected;
  allowlist users (`default: "deny"`) fail closed by explicit opt-in. Hosts
  that do not report model identity at all behave as if every turn were
  unattributed.
- Normalize-time damage (non-boolean values, malformed rows, reserved keys)
  is **dropped with a warning** — drop-don't-coerce, same doctrine as the
  matrix above — and surfaces under `/memini-status` WARNINGS
  (`model-recall-config-problems`); a `default: "deny"` install also gets
  the `model-recall-deny-default` note. `/memini-status` reports the
  compiled policy and the counts, not a per-turn live verdict (command
  contexts carry no model identity).

Honest trust boundary: the host-supplied model identity (`modelProviderId`/
`modelId` on hook contexts, `activeModel` on tool-factory contexts) is
advisory metadata, not a security boundary against the local operator — this
policy is a floor against accidental disclosure, not an anti-tamper boundary.

### Explicit tools (`expose_tools`)

**On by default as of 0.6.9** (it was opt-in before). The plugin fills the memory
slot — recall and capture are automatic — and _also_ registers explicit tools the
agent can call on demand. Set `"expose_tools": false` to restore the slot-only
surface.

The default flipped because the slot cannot express what the tools carry: `scope`
(how wide to read), `visibility` (who should know a fact), and the session
briefing with its ancestor `Scope:` line. With the tools off, an agent on this
harness simply does not have those capabilities — its only fallback is the
curl-based [memory skill](../skills/memory/SKILL.md), which sends the _base_
namespace and so cannot see per-agent memory at all.

- **`memory_briefing`** — query-less session-start orientation: pinned context,
  durable facts, how-to procedures, recent activity, plus a `scope_header`
  (`Scope: acme/phoenix/api ← acme/phoenix(3) ← acme(4) ← personal(2)`) naming
  the ancestor chain this namespace inherits from. Those ancestor names are what
  `visibility` accepts — the agent reads them, never guesses them.
- **`memory_recall`** — search, with optional `tags` / `metadata` filters and
  `scope`: `project` (this project only), `full` (default — plus ancestors, the
  user's personal namespace, and links), or `everywhere` (plus nested
  sub-projects). Results carry `from` provenance; an absent `from` means the
  memory is this project's own. A `degraded: "keyword_only"` field means semantic
  search was unavailable and results came from keyword matching alone.
- **`memory_list`** — query-less browse by tier / tags / metadata category
  (e.g. "all procedural memories" or "everything categorized `bug_fixes`").
- **`memory_remember`** — store a fact, with optional `tags`, a `category`, and
  `visibility`: `project` (default), `personal` (follows the user everywhere), or
  an ancestor name read off the briefing's Scope line. An unrecognized name is
  rejected with an error listing the valid chain. Episodic/working writes always
  stay in the project regardless. To correct an existing memory, pass its `id`
  (from recall/list) — the write updates it in place (`POST /v1/memories` upserts
  by id). A `reinforced: true` result means the fact was already known and no new
  memory was created.
- **`memory_forget`** — permanently delete a memory by `id` (from recall/list)
  when it's wrong, outdated, or poisoned. There is no `memory_update` here —
  this plugin talks to memini over REST, which has no partial-update
  endpoint; re-remember with the memory's `id` to correct it, and reserve
  forget for memories that shouldn't exist at all.

Each tool resolves the same per-agent namespace as the hooks, and is registered
`optional`. Parameter schemas use [typebox](https://github.com/sinclairzx81/typebox),
a plugin dependency loaded lazily — if it can't be loaded the tools are skipped
and the memory slot keeps working.

### Native memory surfaces (`providerRuntime`, flush, `/learn`)

Beyond the hooks and tools above, the plugin registers OpenClaw's newer native
memory surfaces.
They are additive: automatic recall and capture still run through the hooks.

- **`providerRuntime`** — a provider-neutral memory runtime on the memory
  capability. It serves the gateway's `memory.search` v2, `memory.get` /
  `memory.status`, doctor, and other host features that search memory directly,
  such as voice fast context. Active Memory's trigger recall and project recall
  need candidates, which memini does not declare, and there is no `refresh()`;
  Active Memory's deep recall goes through the `memory_recall` tool instead
  (`recallToolNames` below). Declared capabilities: `sources: ["memory"]`, no
  pagination, no automatic-recall candidates, no project filtering, store
  enabled. Search enforces `minScore` client-side, never counts as explicit use
  (`reinforce: false`), and maps the server's `degraded` state to an honest
  `coverage`/`warning`. A lease opened with purpose `status` is health-only
  (doctor/CLI status); search/get/store deny on it. `get` also opens hits
  inherited from an ancestor, `home` or a link, as long as the namespace is in
  the caller's read set, and reports `not_found` only when the server does.
  - **Agent-level namespace (documented deviation):** the runtime's caller
    context carries no `requesterSenderId`, so it resolves the AGENT-level
    namespace (`namespace_per_agent` template with the caller's `agentId`) —
    never a per-sender child namespace. Per-sender isolation
    (`namespace_per_user_or_sender`) stays a tool/hook-path feature; slot-level
    `memory.search` traffic is NOT per-sender filtered.
  - **Caller authority:** operator callers (the gateway methods) can read and
    write. A session caller needs a host-issued memory audience for the same
    agent. Host operations only get health.
  - **Floors:** the `agents.<id>` opt-outs apply here — a `recall: false` agent
    gets no reads, a `capture: false` agent no writes. `sender_access`,
    `namespace_per_user_or_sender` and `recall_per_model_provider` need
    sender/model facts the caller context does not carry, so session callers are
    denied while one is configured (`recall_per_model_provider` denies reads
    only). The hooks and tools keep evaluating them per turn.
  - Older hosts ignore `providerRuntime` gracefully — the hooks keep working.
- **`recallToolNames`** — `["memory_recall"]` is declared on the capability when
  `expose_tools` is on, so Active Memory deep recall can use it; omitted when
  `expose_tools: false` (the tool does not exist then).
- **Pre-compaction flush (tools arm)** — `providerFlushPlanResolver` arms the
  host's pre-compaction flush with memini's own tools: persistence via
  `memory_remember`, lookup via `memory_recall` / `memory_list`. The host runs it
  as an extra silent turn on the session model, on by default; set
  `agents.defaults.compaction.memoryFlush.enabled: false` in `openclaw.json` to
  turn it off. The plugin's own
  kill switch (`enabled: false`) and `skip_without_agent` return no plan (the
  resolver carries no agent identity, and the plugin's doctrine is no memory
  operation without a confirmed one). The per-agent capture opt-out is enforced
  on the flush's persistence tool call, where an agent identity exists. Retried
  flushes are idempotent: each flush cycle carries a host-minted `flushId`, and
  the plugin claims each `(flushId, mutation)` once through the host state
  store's `registerIfAbsent` — a retry is answered as already-stored instead of
  writing a duplicate (the claim is released when the write itself fails, so a
  dead attempt never starves a retry). A failed or denied write is reported to
  the host as a failed tool call, so it does not count as a completed flush.
  - **`expose_tools: false` degradation (accepted):** the persistence tool does
    not exist, so the host skips the tools-arm plan with a warning naming the
    missing tools. The rest of the plugin is unaffected.
- **`/learn` contribution** — `registerLearnContribution` (medium `memory`,
  toolNames `["memory_remember"]`) joins the `/learn` "remember this" flow with
  deterministic guidance. Only the selected memory slot owner can register a
  memory contribution; the host ignores it when memini does not own the slot.
- **Dual-carrier static guidance** — the fixed "Long-term memory:
  memini …" orientation lines ride exactly ONE carrier per host generation, so
  they never render twice. On hosts **>= 2026.12.18** the carrier is the memory
  capability's `workspacePromptBuilder` — the host's workspace-guidance surface:
  the canonical system-prompt memory section in both full AND minimal/subagent
  prompt modes, plus the workspace bootstrap context, and it survives
  recall-preparation failure. On hosts **< 2026.12.18** the legacy
  `before_prompt_build` result's `appendSystemContext` (stable system-context
  material) carries them. The version gate is a numeric-segment comparison of
  `OPENCLAW_VERSION` read via a dynamic import after registration, fail-safe:
  prerelease, garbage, empty, or import-failure hosts fall back to the legacy
  carrier, and the carrier flips only after a successful capability
  re-registration. The dynamic recall block is unchanged and stays on
  `prependContext`/`appendContext` per `recall_position`. The `enabled:
  false` kill switch is the one path that carries no guidance on either
  carrier. Two caveats: (1) slot ownership — on hosts >= 2026.12.18
  where another plugin owns `plugins.slots.memory`, the host strips the
  builder from non-selected registrations (only the selected slot owner's
  guidance renders), so a sidecar memini loses the static guidance lines;
  hooks/tools/recall are unaffected, and claiming the slot is instructed in
  Install above. (2) Base-mode deviation — with `namespace_per_agent: false`
  and a server/env pin, the guidance line shows the DECLARED namespace
  (orientation text only; security-critical recall/capture routing still uses
  the resolved namespace on the hook path).

**Host versions:** built and tested against the workspace-locked OpenClaw
2026.12.21 (the build target); the static-guidance carrier boundary is
2026.12.18 (`workspacePromptBuilder` on hosts at or above it,
`appendSystemContext` below). The plugin API / minimum host floor
(`compat.pluginApi` / `install.minHostVersion`) stays `>=2026.5.17` —
these changes make no host-version floor change — while `peerDependencies`
stays `>=2026.12.10`. Older hosts ignore the new fields above without breaking
the hook/tool path.

### On Kubernetes

For a containerized gateway, install the extension from ClawHub into the data
volume — either once by hand (`kubectl exec … -- openclaw plugins install
clawhub:@eleboucher/memini`) or at rollout with an initContainer guarded so it
only runs on a fresh volume:

```sh
openclaw plugins install clawhub:@eleboucher/memini
```

This is a tracked install, so the gateway updater (and `openclaw plugins update`)
keeps it current — unlike a raw `git clone`, which is never tracked and never
updates. Enablement is handled by `openclaw.json`, not the install command:
claim `slots.memory: memini`, set `entries.memini.enabled`, and set
`entries.memini.hooks.allowConversationAccess: true` (capture needs it). Put
`base_url`/`namespace` there (templated from your ConfigMap) and inject
`MEMINI_API_KEY` as a container env var from a Secret.

## Alternatives

1. **Through the managed agent.** OpenClaw runs Claude Code / Codex — configure
   memini there using the [`plugin/`](../../plugin/) or [`codex/`](../codex/)
   recipes, and the managed sessions inherit memory.

2. **As a skill.** [`skills/memory/SKILL.md`](skills/memory/SKILL.md) teaches
   OpenClaw to remember/recall via memini's REST API on demand. Lighter than the
   slot extension (no automatic recall/capture); useful if you don't want memini
   to own the memory slot.
