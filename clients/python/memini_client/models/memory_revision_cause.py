from enum import StrEnum


class MemoryRevisionCause(StrEnum):
    CONSOLIDATE = "consolidate"
    DEDUP_MERGE = "dedup_merge"
    REVERT = "revert"
    UPDATE = "update"
    WRITE = "write"

    def __str__(self) -> str:
        return str(self.value)
