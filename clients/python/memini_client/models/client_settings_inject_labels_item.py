from enum import StrEnum


class ClientSettingsInjectLabelsItem(StrEnum):
    INJECT_LABEL_AGE = "age"
    INJECT_LABEL_CONFIDENCE = "confidence"
    INJECT_LABEL_REASON = "reason"
    INJECT_LABEL_TIER = "tier"

    def __str__(self) -> str:
        return str(self.value)
