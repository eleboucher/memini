from enum import StrEnum


class ActivityEventActorKind(StrEnum):
    ENV = "env"
    KEY = "key"
    NONE = "none"

    def __str__(self) -> str:
        return str(self.value)
