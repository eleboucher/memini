from enum import StrEnum


class SearchRequestScope(StrEnum):
    EVERYWHERE = "everywhere"
    EXACT = "exact"
    FULL = "full"
    PROJECT = "project"
    SUBTREE = "subtree"

    def __str__(self) -> str:
        return str(self.value)
