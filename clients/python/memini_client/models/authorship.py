from enum import StrEnum


class Authorship(StrEnum):
    AGENT = "agent"
    CAPTURED = "captured"
    IMPORTED = "imported"

    def __str__(self) -> str:
        return str(self.value)
