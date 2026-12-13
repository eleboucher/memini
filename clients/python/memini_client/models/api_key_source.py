from enum import StrEnum


class ApiKeySource(StrEnum):
    DB = "db"
    FILE = "file"

    def __str__(self) -> str:
        return str(self.value)
