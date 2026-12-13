from enum import StrEnum


class ClientSettingsNamespaceScope(StrEnum):
    OWNER_REPO = "owner_repo"
    OWNER_TREE = "owner_tree"
    REPO = "repo"

    def __str__(self) -> str:
        return str(self.value)
