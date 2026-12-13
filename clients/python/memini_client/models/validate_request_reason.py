from enum import StrEnum


class ValidateRequestReason(StrEnum):
    OUTDATED = "outdated"
    REFUTED = "refuted"

    def __str__(self) -> str:
        return str(self.value)
