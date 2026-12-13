from enum import StrEnum


class HandshakeResponseSettingsSourcesAdditionalProperty(StrEnum):
    DEFAULT = "default"
    GLOBAL = "global"
    KEY = "key"

    def __str__(self) -> str:
        return str(self.value)
