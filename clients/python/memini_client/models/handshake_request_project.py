from __future__ import annotations

from collections.abc import Mapping
from typing import Any, TypeVar

from attrs import define as _attrs_define
from attrs import field as _attrs_field

from ..types import UNSET, Unset

T = TypeVar("T", bound="HandshakeRequestProject")


@_attrs_define
class HandshakeRequestProject:
    """
    Attributes:
        cwd_basename (str): Basename of the working directory — the last-resort derivation fallback, always present.
        remote_url (str | Unset): Raw git remote URL, exactly as `git remote get-url origin` reports it — unnormalized.
        toplevel_path (str | Unset): Absolute git toplevel directory — the machine-local pin key (path:<toplevel_path>).
        toplevel_basename (str | Unset): Basename of toplevel_path, for the toplevel fallback derivation.
        agent (str | Unset): Per-agent suffix (e.g. "reviewer"), sanitized and appended as a nested namespace segment.
        env_namespace (str | Unset): The client's MEMINI_NAMESPACE, when set. Sent so a pin can still beat it server-
            side — the client cannot make that call itself without knowing whether a pin exists.
        env_namespace_prefix (str | Unset): The client's MEMINI_NAMESPACE_PREFIX, when set. A client-side override of
            the namespace_prefix behavioral setting: it is prepended to the derived name (personal/<repo>) exactly as the
            setting would be, but wins over the server-merged setting the same way any client env override does. Lets one
            credential serve several namespace trees selected per shell/directory (e.g. a per-tree .envrc) without a pin or
            a second key.
        declared_namespace (str | Unset): For gateway/integration callers with no meaningful cwd (a webhook relay, a CI
            job) to declare their namespace directly. Wins over derivation but not over a pin or env_namespace.
    """

    cwd_basename: str
    remote_url: str | Unset = UNSET
    toplevel_path: str | Unset = UNSET
    toplevel_basename: str | Unset = UNSET
    agent: str | Unset = UNSET
    env_namespace: str | Unset = UNSET
    env_namespace_prefix: str | Unset = UNSET
    declared_namespace: str | Unset = UNSET
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        cwd_basename = self.cwd_basename

        remote_url = self.remote_url

        toplevel_path = self.toplevel_path

        toplevel_basename = self.toplevel_basename

        agent = self.agent

        env_namespace = self.env_namespace

        env_namespace_prefix = self.env_namespace_prefix

        declared_namespace = self.declared_namespace

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "cwd_basename": cwd_basename,
            }
        )
        if remote_url is not UNSET:
            field_dict["remote_url"] = remote_url
        if toplevel_path is not UNSET:
            field_dict["toplevel_path"] = toplevel_path
        if toplevel_basename is not UNSET:
            field_dict["toplevel_basename"] = toplevel_basename
        if agent is not UNSET:
            field_dict["agent"] = agent
        if env_namespace is not UNSET:
            field_dict["env_namespace"] = env_namespace
        if env_namespace_prefix is not UNSET:
            field_dict["env_namespace_prefix"] = env_namespace_prefix
        if declared_namespace is not UNSET:
            field_dict["declared_namespace"] = declared_namespace

        return field_dict

    @classmethod
    def from_dict(cls: type[T], src_dict: Mapping[str, Any]) -> T:
        d = dict(src_dict)
        cwd_basename = d.pop("cwd_basename")

        remote_url = d.pop("remote_url", UNSET)

        toplevel_path = d.pop("toplevel_path", UNSET)

        toplevel_basename = d.pop("toplevel_basename", UNSET)

        agent = d.pop("agent", UNSET)

        env_namespace = d.pop("env_namespace", UNSET)

        env_namespace_prefix = d.pop("env_namespace_prefix", UNSET)

        declared_namespace = d.pop("declared_namespace", UNSET)

        handshake_request_project = cls(
            cwd_basename=cwd_basename,
            remote_url=remote_url,
            toplevel_path=toplevel_path,
            toplevel_basename=toplevel_basename,
            agent=agent,
            env_namespace=env_namespace,
            env_namespace_prefix=env_namespace_prefix,
            declared_namespace=declared_namespace,
        )

        handshake_request_project.additional_properties = d
        return handshake_request_project

    @property
    def additional_keys(self) -> list[str]:
        return list(self.additional_properties.keys())

    def __getitem__(self, key: str) -> Any:
        return self.additional_properties[key]

    def __setitem__(self, key: str, value: Any) -> None:
        self.additional_properties[key] = value

    def __delitem__(self, key: str) -> None:
        del self.additional_properties[key]

    def __contains__(self, key: str) -> bool:
        return key in self.additional_properties
