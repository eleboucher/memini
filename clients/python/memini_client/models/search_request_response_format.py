from enum import StrEnum


class SearchRequestResponseFormat(StrEnum):
    CONCISE = "concise"
    DETAILED = "detailed"

    def __str__(self) -> str:
        return str(self.value)
