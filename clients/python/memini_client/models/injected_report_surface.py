from enum import StrEnum


class InjectedReportSurface(StrEnum):
    INJECT_SURFACE_BRIEFING = "briefing"
    INJECT_SURFACE_PRETOOL = "pretool"
    INJECT_SURFACE_PROMPT = "prompt"

    def __str__(self) -> str:
        return str(self.value)
