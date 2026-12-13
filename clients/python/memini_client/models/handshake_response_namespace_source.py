from enum import StrEnum


class HandshakeResponseNamespaceSource(StrEnum):
    CWD = "cwd"
    DECLARED = "declared"
    ENV = "env"
    KEY_DEFAULT = "key_default"
    PIN = "pin"
    REMOTE = "remote"
    SERVER_DEFAULT = "server_default"
    TOPLEVEL = "toplevel"

    def __str__(self) -> str:
        return str(self.value)
