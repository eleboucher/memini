from enum import StrEnum


class ListMemoriesSort(StrEnum):
    ACCESS_COUNT = "access_count"
    CREATED_AT = "created_at"
    IMPORTANCE = "importance"
    LAST_ACCESSED_AT = "last_accessed_at"
    UPDATED_AT = "updated_at"

    def __str__(self) -> str:
        return str(self.value)
