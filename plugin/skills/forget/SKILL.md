---
name: forget
description: Delete a specific memini memory safely. Use when the user asks to forget, remove, or permanently delete stored memory.
---

# forget (memini)

Find the target first with `memory_get` when given an id, or `memory_recall`
when given a description. Copy the returned `namespace` verbatim.

Before deletion, show the full memory content and obtain explicit user
confirmation. Never delete more than one memory per confirmation, and never
guess between multiple candidates. Only after confirmation call
`memory_forget` with the id and returned namespace.

Prefer `memory_validate` (verdict `invalid`, reason `refuted` if it was never
true or `outdated` if it changed) when the fact is merely wrong or outdated: it
leaves recall and stays in history. Deleting is for what must not be stored at
all; it is also the only call that removes the text, because an update keeps
the old version as a revision. After deletion, say that the memory
is permanently removed from memini and may still remain in the current chat
transcript.
