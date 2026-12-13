from enum import StrEnum


class MemoryEmbedState(StrEnum):
    ENRICH = "enrich"
    FAILED = "failed"
    PENDING = "pending"
    VALUE_0 = ""

    def __str__(self) -> str:
        return str(self.value)
