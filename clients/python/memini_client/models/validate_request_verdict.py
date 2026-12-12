from enum import StrEnum


class ValidateRequestVerdict(StrEnum):
    CONFIRMED = "confirmed"
    INVALID = "invalid"

    def __str__(self) -> str:
        return str(self.value)
