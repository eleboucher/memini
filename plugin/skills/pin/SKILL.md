---
name: pin
description: Pin or unpin a memini memory while preserving its existing tags. Use when the user wants a memory in every briefing.
---

# pin (memini)

Locate the memory with `memory_get` or `memory_recall` and copy its id and
namespace verbatim. Read its current tags: `memory_update` replaces rather than
merges the tag list.

To pin, call `memory_update` with the existing tags plus `pinned`, preserving
order and avoiding duplicates. If it is already pinned, say so and stop. To
unpin, pass the existing tags minus `pinned`. If several candidates match, ask
the user which one. Report the updated memory.

Pins are exempt from retro-tiering demotion, but not confidence decay or the
briefing token/item budget: pinned entries are dropped last, not never. Warn
when the pinned set is becoming large — the briefing shows 5 pinned memories by
default (`MEMINI_INJECT_BRIEFING_PINNED`), so beyond that some pins stop
surfacing and the user does not choose which. Pins are for durable identity and
preferences, not for anything merely important.
