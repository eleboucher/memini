from enum import StrEnum


class EventKind(StrEnum):
    BRIEFING = "briefing"
    FORGET = "forget"
    GET = "get"
    INJECT = "inject"
    PIN = "pin"
    RECALL = "recall"
    REMEMBER = "remember"
    SETTINGS = "settings"
    SUPERSEDE = "supersede"
    UNPIN = "unpin"
    UPDATE = "update"
    VALIDATE = "validate"

    def __str__(self) -> str:
        return str(self.value)
