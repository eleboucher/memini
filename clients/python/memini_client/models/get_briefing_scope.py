from enum import StrEnum


class GetBriefingScope(StrEnum):
    EVERYWHERE = "everywhere"
    EXACT = "exact"
    FULL = "full"
    PROJECT = "project"
    SUBTREE = "subtree"

    def __str__(self) -> str:
        return str(self.value)
