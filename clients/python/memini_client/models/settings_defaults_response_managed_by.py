from enum import StrEnum


class SettingsDefaultsResponseManagedBy(StrEnum):
    API = "api"
    ENV = "env"

    def __str__(self) -> str:
        return str(self.value)
