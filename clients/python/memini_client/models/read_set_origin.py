from enum import StrEnum


class ReadSetOrigin(StrEnum):
    ANCESTOR = "ancestor"
    CALL = "call"
    HOME = "home"
    LINK = "link"
    PRIMARY = "primary"

    def __str__(self) -> str:
        return str(self.value)
