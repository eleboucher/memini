from enum import StrEnum


class WriteNoticeCode(StrEnum):
    EMBED_TRUNCATED = "embed_truncated"
    UNCLASSIFIED_WORKING = "unclassified_working"

    def __str__(self) -> str:
        return str(self.value)
