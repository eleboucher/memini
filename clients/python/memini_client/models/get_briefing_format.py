from enum import StrEnum


class GetBriefingFormat(StrEnum):
    CONCISE = "concise"
    DETAILED = "detailed"

    def __str__(self) -> str:
        return str(self.value)
