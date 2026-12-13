from enum import StrEnum


class Level(StrEnum):
    DEDUCED = "deduced"
    EXPLICIT = "explicit"

    def __str__(self) -> str:
        return str(self.value)
