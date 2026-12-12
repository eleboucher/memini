from enum import StrEnum


class MemoryRevisionAuthorship(StrEnum):
    AGENT = "agent"
    CAPTURED = "captured"
    IMPORTED = "imported"
    VALUE_0 = ""

    def __str__(self) -> str:
        return str(self.value)
