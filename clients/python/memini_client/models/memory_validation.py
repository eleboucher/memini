from enum import StrEnum


class MemoryValidation(StrEnum):
    CONFIRMED = "confirmed"
    INVALID = "invalid"

    def __str__(self) -> str:
        return str(self.value)
