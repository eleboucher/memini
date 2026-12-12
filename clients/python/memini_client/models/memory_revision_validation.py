from enum import StrEnum


class MemoryRevisionValidation(StrEnum):
    CONFIRMED = "confirmed"
    INVALID = "invalid"
    VALUE_0 = ""

    def __str__(self) -> str:
        return str(self.value)
