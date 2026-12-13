from enum import StrEnum


class Tier(StrEnum):
    EPISODIC = "episodic"
    PROCEDURAL = "procedural"
    SEMANTIC = "semantic"
    WORKING = "working"

    def __str__(self) -> str:
        return str(self.value)
