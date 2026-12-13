from enum import StrEnum


class ActivityMemoryFiltered(StrEnum):
    RANK_FLOOR = "rank_floor"

    def __str__(self) -> str:
        return str(self.value)
