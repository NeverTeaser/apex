"""Dedicated zero-dependency Sandbox & Versioned File Storage clients for Apex."""

from __future__ import annotations

import asyncio
import json
import mimetypes
import ssl
import urllib.request
import uuid
from dataclasses import dataclass, field
from typing import Any, AsyncGenerator, Generator, Mapping, Optional, Sequence, Union

from .client import ApexClient, AsyncApexClient, _async_iter_sse, _iter_sse
from .types import ArtifactDownload, ArtifactInfo, CallOptions, StreamEvent


def _str(d: Mapping[str, Any], key: str, default: str = "") -> str:
    val = d.get(key)
    return str(val) if val is not None else default


def _int(d: Mapping[str, Any], key: str, default: int = 0) -> int:
    val = d.get(key)
    try:
        return int(val) if val is not None else default
    except (TypeError, ValueError):
        return default


def _opt_int(d: Mapping[str, Any], key: str) -> Optional[int]:
    val = d.get(key)
    if val is None:
        return None
    try:
        return int(val)
    except (TypeError, ValueError):
        return None


def _str_list(d: Mapping[str, Any], key: str) -> list[str]:
    raw = d.get(key)
    if not isinstance(raw, list):
        return []
    return [str(x) for x in raw if x is not None]


@dataclass
class SandboxTemplate:
    id: str = ""
    atespace: str = ""
    name: str = ""
    description: str = ""
    image: str = ""
    resolved_image: str = ""
    cpu: str = ""
    memory: str = ""
    gateway_name: str = ""
    env_profile_ids: list[str] = field(default_factory=list)
    startup_script: str = ""
    default_timeout_sec: int = 60
    max_timeout_sec: int = 600
    warm_pool_size: int = 0
    is_shared: bool = False
    owner_id: str = ""
    created_at: str = ""
    updated_at: str = ""

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> SandboxTemplate:
        return cls(
            id=_str(d, "id"),
            atespace=_str(d, "atespace"),
            name=_str(d, "name"),
            description=_str(d, "description"),
            image=_str(d, "image"),
            resolved_image=_str(d, "resolved_image"),
            cpu=_str(d, "cpu"),
            memory=_str(d, "memory"),
            gateway_name=_str(d, "gateway_name"),
            env_profile_ids=_str_list(d, "env_profile_ids"),
            startup_script=_str(d, "startup_script"),
            default_timeout_sec=_int(d, "default_timeout_sec", 60),
            max_timeout_sec=_int(d, "max_timeout_sec", 600),
            warm_pool_size=_int(d, "warm_pool_size", 0),
            is_shared=bool(d.get("is_shared", False)),
            owner_id=_str(d, "owner_id"),
            created_at=_str(d, "created_at"),
            updated_at=_str(d, "updated_at"),
        )


@dataclass
class SandboxExecInput:
    path: str
    file_ref: Optional[str] = None
    content: Optional[str] = None
    content_base64: Optional[str] = None

    def to_dict(self) -> dict[str, Any]:
        out: dict[str, Any] = {"path": self.path}
        if self.file_ref:
            out["file_ref"] = self.file_ref
        if self.content is not None:
            out["content"] = self.content
        if self.content_base64:
            out["content_base64"] = self.content_base64
        return out


@dataclass
class SandboxExecRequest:
    command: Sequence[str]
    template: Optional[str] = None
    workdir: Optional[str] = None
    timeout_seconds: Optional[int] = None
    wait_seconds: Optional[int] = None
    idempotency_key: Optional[str] = None
    env: Optional[Mapping[str, str]] = None
    inputs: Optional[Sequence[Union[SandboxExecInput, Mapping[str, Any]]]] = None
    outputs: Optional[Sequence[str]] = None
    storage_key: Optional[str] = None
    storage_mode: Optional[str] = None
    mount_paths: Optional[Sequence[str]] = None
    commit_policy: Optional[str] = None

    def to_dict(self) -> dict[str, Any]:
        out: dict[str, Any] = {"command": list(self.command)}
        if self.template:
            out["template"] = self.template
        if self.workdir:
            out["workdir"] = self.workdir
        if self.timeout_seconds is not None:
            out["timeout_seconds"] = self.timeout_seconds
        if self.wait_seconds is not None:
            out["wait_seconds"] = self.wait_seconds
        if self.idempotency_key:
            out["idempotency_key"] = self.idempotency_key
        if self.env:
            out["env"] = dict(self.env)
        if self.inputs:
            out["inputs"] = [i.to_dict() if isinstance(i, SandboxExecInput) else dict(i) for i in self.inputs]
        if self.outputs:
            out["outputs"] = list(self.outputs)
        if self.storage_key:
            out["storage_key"] = self.storage_key
        if self.storage_mode:
            out["storage_mode"] = self.storage_mode
        if self.mount_paths:
            out["mount_paths"] = list(self.mount_paths)
        if self.commit_policy:
            out["commit_policy"] = self.commit_policy
        return out


@dataclass
class SandboxExecution:
    exec_id: str = ""
    atespace: str = ""
    caller_id: str = ""
    end_user_id: str = ""
    idempotency_key: str = ""
    template: str = ""
    command: list[str] = field(default_factory=list)
    workdir: str = ""
    status: str = ""
    exit_code: Optional[int] = None
    output: str = ""
    error: str = ""
    storage_key: str = ""
    storage_mode: str = ""
    commit_policy: str = ""
    commit_status: str = ""
    commit_error: str = ""
    base_version: int = 0
    committed_version: int = 0
    artifacts: list[ArtifactInfo] = field(default_factory=list)
    duration_ms: int = 0
    started_at: str = ""
    finished_at: str = ""
    created_at: str = ""
    updated_at: str = ""

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> SandboxExecution:
        raw_arts = d.get("artifacts")
        arts = [ArtifactInfo.from_dict(a) for a in raw_arts if isinstance(a, Mapping)] if isinstance(raw_arts, list) else []
        return cls(
            exec_id=_str(d, "exec_id"),
            atespace=_str(d, "atespace"),
            caller_id=_str(d, "caller_id"),
            end_user_id=_str(d, "end_user_id"),
            idempotency_key=_str(d, "idempotency_key"),
            template=_str(d, "template"),
            command=_str_list(d, "command"),
            workdir=_str(d, "workdir"),
            status=_str(d, "status"),
            exit_code=_opt_int(d, "exit_code"),
            output=_str(d, "output"),
            error=_str(d, "error"),
            storage_key=_str(d, "storage_key"),
            storage_mode=_str(d, "storage_mode"),
            commit_policy=_str(d, "commit_policy"),
            commit_status=_str(d, "commit_status"),
            commit_error=_str(d, "commit_error"),
            base_version=_int(d, "base_version"),
            committed_version=_int(d, "committed_version"),
            artifacts=arts,
            duration_ms=_int(d, "duration_ms"),
            started_at=_str(d, "started_at"),
            finished_at=_str(d, "finished_at"),
            created_at=_str(d, "created_at"),
            updated_at=_str(d, "updated_at"),
        )


@dataclass
class StorageSpace:
    storage_id: str = ""
    atespace: str = ""
    caller_id: str = ""
    end_user_id: str = ""
    storage_key: str = ""
    head_version: int = 0
    lease_gen: int = 0
    writer_owner: str = ""
    writer_expires_at: str = ""
    total_bytes: int = 0
    file_count: int = 0
    max_bytes: int = 0
    max_files: int = 0
    warm_sandbox_task: str = ""
    warm_version: int = 0
    warm_template_hash: str = ""
    warm_last_used_at: str = ""
    recovery_state: str = ""
    recovery_sandbox_task: str = ""
    recovery_error: str = ""
    created_at: str = ""
    updated_at: str = ""

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> StorageSpace:
        return cls(
            storage_id=_str(d, "storage_id"),
            atespace=_str(d, "atespace"),
            caller_id=_str(d, "caller_id"),
            end_user_id=_str(d, "end_user_id"),
            storage_key=_str(d, "storage_key"),
            head_version=_int(d, "head_version"),
            lease_gen=_int(d, "lease_gen"),
            writer_owner=_str(d, "writer_owner"),
            writer_expires_at=_str(d, "writer_expires_at"),
            total_bytes=_int(d, "total_bytes"),
            file_count=_int(d, "file_count"),
            max_bytes=_int(d, "max_bytes"),
            max_files=_int(d, "max_files"),
            warm_sandbox_task=_str(d, "warm_sandbox_task"),
            warm_version=_int(d, "warm_version"),
            warm_template_hash=_str(d, "warm_template_hash"),
            warm_last_used_at=_str(d, "warm_last_used_at"),
            recovery_state=_str(d, "recovery_state"),
            recovery_sandbox_task=_str(d, "recovery_sandbox_task"),
            recovery_error=_str(d, "recovery_error"),
            created_at=_str(d, "created_at"),
            updated_at=_str(d, "updated_at"),
        )


@dataclass
class SandboxInstance:
    task_name: str = ""
    atespace: str = ""
    kind: str = ""
    state: str = ""
    online: bool = False
    active_run: bool = False
    template: str = ""
    image: str = ""
    cpu: str = ""
    memory: str = ""
    gateway_name: str = ""
    storage_key: str = ""
    storage_id: str = ""
    head_version: int = 0
    warm_version: int = 0
    agent_name: str = ""
    session_id: str = ""
    exec_id: str = ""
    exec_status: str = ""
    recovery_state: str = ""
    recovery_error: str = ""
    idle_seconds: int = 0
    created_at: str = ""
    last_used_at: str = ""

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> SandboxInstance:
        return cls(
            task_name=_str(d, "task_name"),
            atespace=_str(d, "atespace"),
            kind=_str(d, "kind"),
            state=_str(d, "state"),
            online=bool(d.get("online", False)),
            active_run=bool(d.get("active_run", False)),
            template=_str(d, "template"),
            image=_str(d, "image"),
            cpu=_str(d, "cpu"),
            memory=_str(d, "memory"),
            gateway_name=_str(d, "gateway_name"),
            storage_key=_str(d, "storage_key"),
            storage_id=_str(d, "storage_id"),
            head_version=_int(d, "head_version"),
            warm_version=_int(d, "warm_version"),
            agent_name=_str(d, "agent_name"),
            session_id=_str(d, "session_id"),
            exec_id=_str(d, "exec_id"),
            exec_status=_str(d, "exec_status"),
            recovery_state=_str(d, "recovery_state"),
            recovery_error=_str(d, "recovery_error"),
            idle_seconds=_int(d, "idle_seconds"),
            created_at=_str(d, "created_at"),
            last_used_at=_str(d, "last_used_at"),
        )


@dataclass
class SandboxInstanceDetail:
    instance: SandboxInstance = field(default_factory=SandboxInstance)
    storage_space: Optional[StorageSpace] = None
    executions: list[SandboxExecution] = field(default_factory=list)

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> SandboxInstanceDetail:
        inst = SandboxInstance.from_dict(d["instance"]) if isinstance(d.get("instance"), Mapping) else SandboxInstance()
        sp = StorageSpace.from_dict(d["storage_space"]) if isinstance(d.get("storage_space"), Mapping) else None
        raw_ex = d.get("executions")
        execs = [SandboxExecution.from_dict(x) for x in raw_ex if isinstance(x, Mapping)] if isinstance(raw_ex, list) else []
        return cls(instance=inst, storage_space=sp, executions=execs)


@dataclass
class SandboxDebugExecResult:
    task_name: str = ""
    exit_code: int = 0
    output: str = ""
    duration_ms: int = 0

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> SandboxDebugExecResult:
        return cls(
            task_name=_str(d, "task_name"),
            exit_code=_int(d, "exit_code"),
            output=_str(d, "output"),
            duration_ms=_int(d, "duration_ms"),
        )


@dataclass
class SandboxPolicyDefaults:
    ephemeral_idle_seconds: int = 1800
    persistent_idle_seconds: int = 1800
    storage_warm_idle_seconds: int = 180
    default_warm_pool_size: int = 0

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> SandboxPolicyDefaults:
        return cls(
            ephemeral_idle_seconds=_int(d, "ephemeral_idle_seconds", 1800),
            persistent_idle_seconds=_int(d, "persistent_idle_seconds", 1800),
            storage_warm_idle_seconds=_int(d, "storage_warm_idle_seconds", 180),
            default_warm_pool_size=_int(d, "default_warm_pool_size", 0),
        )


@dataclass
class SandboxPolicy:
    atespace: str = "default"
    ephemeral_idle_seconds: int = 1800
    persistent_idle_seconds: int = 1800
    storage_warm_idle_seconds: int = 180
    default_warm_pool_size: int = 0
    custom_configured: bool = False
    defaults: SandboxPolicyDefaults = field(default_factory=SandboxPolicyDefaults)
    updated_at: str = ""

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> SandboxPolicy:
        defs = SandboxPolicyDefaults.from_dict(d["defaults"]) if isinstance(d.get("defaults"), Mapping) else SandboxPolicyDefaults()
        return cls(
            atespace=_str(d, "atespace", "default"),
            ephemeral_idle_seconds=_int(d, "ephemeral_idle_seconds", 1800),
            persistent_idle_seconds=_int(d, "persistent_idle_seconds", 1800),
            storage_warm_idle_seconds=_int(d, "storage_warm_idle_seconds", 180),
            default_warm_pool_size=_int(d, "default_warm_pool_size", 0),
            custom_configured=bool(d.get("custom_configured", False)),
            defaults=defs,
            updated_at=_str(d, "updated_at"),
        )


@dataclass
class StorageEntry:
    path: str = ""
    size: int = 0
    mode: int = 0
    sha256: str = ""
    content_type: str = ""
    updated_at: str = ""

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> StorageEntry:
        return cls(
            path=_str(d, "path"),
            size=_int(d, "size"),
            mode=_int(d, "mode"),
            sha256=_str(d, "sha256"),
            content_type=_str(d, "content_type"),
            updated_at=_str(d, "updated_at"),
        )


@dataclass
class StorageListResult:
    storage_key: str = ""
    version: int = 0
    total_bytes: int = 0
    file_count: int = 0
    entries: list[StorageEntry] = field(default_factory=list)

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> StorageListResult:
        raw = d.get("entries")
        items = [StorageEntry.from_dict(x) for x in raw if isinstance(x, Mapping)] if isinstance(raw, list) else []
        return cls(
            storage_key=_str(d, "storage_key"),
            version=_int(d, "version"),
            total_bytes=_int(d, "total_bytes"),
            file_count=_int(d, "file_count"),
            entries=items,
        )


@dataclass
class StorageReadResult:
    storage_key: str = ""
    version: int = 0
    path: str = ""
    size: int = 0
    sha256: str = ""
    content_type: str = ""
    encoding: str = "utf8"
    content: str = ""

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> StorageReadResult:
        return cls(
            storage_key=_str(d, "storage_key"),
            version=_int(d, "version"),
            path=_str(d, "path"),
            size=_int(d, "size"),
            sha256=_str(d, "sha256"),
            content_type=_str(d, "content_type"),
            encoding=_str(d, "encoding", "utf8"),
            content=_str(d, "content"),
        )


@dataclass
class StorageWriteResult:
    storage_key: str = ""
    version: int = 0
    path: str = ""
    size: int = 0
    sha256: str = ""

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> StorageWriteResult:
        return cls(
            storage_key=_str(d, "storage_key"),
            version=_int(d, "version"),
            path=_str(d, "path"),
            size=_int(d, "size"),
            sha256=_str(d, "sha256"),
        )


@dataclass
class StorageDeleteResult:
    storage_key: str = ""
    version: int = 0
    deleted: bool = False

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> StorageDeleteResult:
        return cls(
            storage_key=_str(d, "storage_key"),
            version=_int(d, "version"),
            deleted=bool(d.get("deleted", False)),
        )


@dataclass
class StorageUploadInputResult:
    file_ref: str = ""
    filename: str = ""
    size: int = 0
    sha256: str = ""
    content_type: str = ""

    @classmethod
    def from_dict(cls, d: Mapping[str, Any]) -> StorageUploadInputResult:
        return cls(
            file_ref=_str(d, "file_ref"),
            filename=_str(d, "filename"),
            size=_int(d, "size"),
            sha256=_str(d, "sha256"),
            content_type=_str(d, "content_type"),
        )


class SandboxClient:
    """Focused synchronous client for Apex standalone sandboxes and versioned file storage."""

    def __init__(
        self,
        base_url: Optional[str] = None,
        *,
        api_key: Optional[str] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = 300.0,
        stream_timeout: Optional[float] = None,
        ssl_context: Optional[ssl.SSLContext] = None,
        opener: Optional[urllib.request.OpenerDirector] = None,
        client: Optional[ApexClient] = None,
    ) -> None:
        if client is not None:
            self._client = client
        elif base_url is not None:
            self._client = ApexClient(
                base_url,
                api_key=api_key,
                tenant_id=tenant_id,
                end_user_id=end_user_id,
                trace_id=trace_id,
                timeout=timeout,
                stream_timeout=stream_timeout,
                ssl_context=ssl_context,
                opener=opener,
            )
        else:
            raise ValueError("Either base_url or client must be provided")

    def __enter__(self) -> SandboxClient:
        return self

    def __exit__(self, exc_type: Any, exc: Any, tb: Any) -> None:
        self.close()

    def close(self) -> None:
        self._client.close()

    def list_templates(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[SandboxTemplate]:
        data = self._client.call_rpc("sandboxTemplate.list", {}, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        raw = data.get("items") if isinstance(data, Mapping) else None
        return [SandboxTemplate.from_dict(x) for x in raw if isinstance(x, Mapping)] if isinstance(raw, list) else []

    def get_template(
        self,
        name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxTemplate:
        data = self._client.call_rpc("sandboxTemplate.get", {"name": name}, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return SandboxTemplate.from_dict(data if isinstance(data, Mapping) else {})

    def upsert_template(
        self,
        req: Mapping[str, Any],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxTemplate:
        data = self._client.call_rpc("sandboxTemplate.upsert", dict(req), tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return SandboxTemplate.from_dict(data if isinstance(data, Mapping) else {})

    def delete_template(
        self,
        name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> None:
        self._client.call_rpc("sandboxTemplate.delete", {"name": name}, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    def exec(
        self,
        req: Union[SandboxExecRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxExecution:
        payload = req.to_dict() if isinstance(req, SandboxExecRequest) else dict(req)
        data = self._client.call_rpc("sandbox.exec", payload, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return SandboxExecution.from_dict(data if isinstance(data, Mapping) else {})

    def status(
        self,
        exec_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxExecution:
        data = self._client.call_rpc("sandbox.status", {"exec_id": exec_id}, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return SandboxExecution.from_dict(data if isinstance(data, Mapping) else {})

    def list_executions(
        self,
        *,
        limit: int = 30,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[SandboxExecution]:
        data = self._client.call_rpc("sandbox.list", {"limit": limit}, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        raw = data.get("executions") if isinstance(data, Mapping) else None
        return [SandboxExecution.from_dict(x) for x in raw if isinstance(x, Mapping)] if isinstance(raw, list) else []

    def cancel(
        self,
        exec_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxExecution:
        data = self._client.call_rpc("sandbox.cancel", {"exec_id": exec_id}, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return SandboxExecution.from_dict(data if isinstance(data, Mapping) else {})

    def stream(
        self,
        exec_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> Generator[StreamEvent, None, None]:
        body = json.dumps({"exec_id": exec_id}).encode("utf-8")
        resp = self._client._open_request(
            "POST",
            "/rpc/v1/sandbox.stream",
            body=body,
            extra_headers={"Content-Type": "application/json", "Accept": "text/event-stream"},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
            streaming=True,
        )
        return _iter_sse(resp)

    def list_instances(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[SandboxInstance]:
        data = self._client.call_rpc("sandbox.instances", {}, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        raw = data.get("instances") if isinstance(data, Mapping) else None
        return [SandboxInstance.from_dict(x) for x in raw if isinstance(x, Mapping)] if isinstance(raw, list) else []

    def get_instance(
        self,
        task_name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxInstanceDetail:
        data = self._client.call_rpc("sandbox.instance", {"task_name": task_name}, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return SandboxInstanceDetail.from_dict(data if isinstance(data, Mapping) else {})

    def destroy_instance(
        self,
        task_name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> None:
        self._client.call_rpc("sandbox.destroy", {"task_name": task_name}, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    def debug_exec(
        self,
        task_name: str,
        command: Sequence[str],
        *,
        workdir: Optional[str] = None,
        timeout_seconds: Optional[int] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxDebugExecResult:
        payload: dict[str, Any] = {"task_name": task_name, "command": list(command)}
        if workdir:
            payload["workdir"] = workdir
        if timeout_seconds is not None:
            payload["timeout_seconds"] = timeout_seconds
        data = self._client.call_rpc("sandbox.debugExec", payload, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return SandboxDebugExecResult.from_dict(data if isinstance(data, Mapping) else {})

    def get_policy(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxPolicy:
        data = self._client.call_rpc("sandbox.getPolicy", {}, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return SandboxPolicy.from_dict(data if isinstance(data, Mapping) else {})

    def update_policy(
        self,
        *,
        ephemeral_idle_seconds: Optional[int] = None,
        persistent_idle_seconds: Optional[int] = None,
        storage_warm_idle_seconds: Optional[int] = None,
        default_warm_pool_size: Optional[int] = None,
        reset: bool = False,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxPolicy:
        payload: dict[str, Any] = {}
        if reset:
            payload["reset"] = True
        else:
            if ephemeral_idle_seconds is not None:
                payload["ephemeral_idle_seconds"] = ephemeral_idle_seconds
            if persistent_idle_seconds is not None:
                payload["persistent_idle_seconds"] = persistent_idle_seconds
            if storage_warm_idle_seconds is not None:
                payload["storage_warm_idle_seconds"] = storage_warm_idle_seconds
            if default_warm_pool_size is not None:
                payload["default_warm_pool_size"] = default_warm_pool_size
        data = self._client.call_rpc("sandbox.updatePolicy", payload, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return SandboxPolicy.from_dict(data if isinstance(data, Mapping) else {})

    def list_spaces(
        self,
        *,
        limit: int = 50,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[StorageSpace]:
        data = self._client.call_rpc("files.spaces", {"limit": limit}, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        raw = data.get("spaces") if isinstance(data, Mapping) else None
        return [StorageSpace.from_dict(x) for x in raw if isinstance(x, Mapping)] if isinstance(raw, list) else []

    def upload_input(
        self,
        filename: str,
        data: bytes,
        *,
        content_type: Optional[str] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> StorageUploadInputResult:
        boundary = f"----ApexSandbox{uuid.uuid4().hex}"
        safe_name = (filename or "input.bin").replace('"', "_")
        guessed_ct = content_type or mimetypes.guess_type(safe_name)[0] or "application/octet-stream"
        body = (
            f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="{safe_name}"\r\nContent-Type: {guessed_ct}\r\n\r\n'.encode("utf-8")
            + data
            + f"\r\n--{boundary}--\r\n".encode("utf-8")
        )
        with self._client._open_request(
            "POST",
            "/rpc/v1/sandbox/files/upload",
            body=body,
            extra_headers={"Content-Type": f"multipart/form-data; boundary={boundary}"},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        ) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
        parsed = json.loads(raw) if raw.strip() else {}
        if isinstance(parsed, Mapping) and isinstance(parsed.get("data"), Mapping):
            parsed = parsed["data"]
        return StorageUploadInputResult.from_dict(parsed if isinstance(parsed, Mapping) else {})

    def list_files(
        self,
        storage_key: str = "",
        *,
        storage_id: Optional[str] = None,
        prefix: Optional[str] = None,
        version: Optional[int] = None,
        limit: Optional[int] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> StorageListResult:
        payload: dict[str, Any] = {}
        if storage_id:
            payload["storage_id"] = storage_id
        if storage_key:
            payload["storage_key"] = storage_key
        if prefix:
            payload["prefix"] = prefix
        if version is not None:
            payload["version"] = version
        if limit is not None:
            payload["limit"] = limit
        data = self._client.call_rpc("files.list", payload, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return StorageListResult.from_dict(data if isinstance(data, Mapping) else {})

    def read_file(
        self,
        storage_key: str = "",
        path: str = "",
        *,
        storage_id: Optional[str] = None,
        version: Optional[int] = None,
        encoding: Optional[str] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> StorageReadResult:
        payload: dict[str, Any] = {"path": path}
        if storage_id:
            payload["storage_id"] = storage_id
        if storage_key:
            payload["storage_key"] = storage_key
        if version is not None:
            payload["version"] = version
        if encoding:
            payload["encoding"] = encoding
        data = self._client.call_rpc("files.read", payload, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return StorageReadResult.from_dict(data if isinstance(data, Mapping) else {})

    def write_file(
        self,
        storage_key: str = "",
        path: str = "",
        *,
        storage_id: Optional[str] = None,
        content: Optional[str] = None,
        content_base64: Optional[str] = None,
        content_type: Optional[str] = None,
        mode: Optional[int] = None,
        expected_version: Optional[int] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> StorageWriteResult:
        payload: dict[str, Any] = {"path": path}
        if storage_id:
            payload["storage_id"] = storage_id
        if storage_key:
            payload["storage_key"] = storage_key
        if content is not None:
            payload["content"] = content
        if content_base64 is not None:
            payload["content_base64"] = content_base64
        if content_type:
            payload["content_type"] = content_type
        if mode is not None:
            payload["mode"] = mode
        if expected_version is not None:
            payload["expected_version"] = expected_version
        data = self._client.call_rpc("files.write", payload, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return StorageWriteResult.from_dict(data if isinstance(data, Mapping) else {})

    def delete_file(
        self,
        storage_key: str = "",
        path: str = "",
        *,
        storage_id: Optional[str] = None,
        expected_version: Optional[int] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> StorageDeleteResult:
        payload: dict[str, Any] = {"path": path}
        if storage_id:
            payload["storage_id"] = storage_id
        if storage_key:
            payload["storage_key"] = storage_key
        if expected_version is not None:
            payload["expected_version"] = expected_version
        data = self._client.call_rpc("files.delete", payload, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return StorageDeleteResult.from_dict(data if isinstance(data, Mapping) else {})

    def publish_file(
        self,
        storage_key: str = "",
        path: str = "",
        *,
        storage_id: Optional[str] = None,
        version: Optional[int] = None,
        filename: Optional[str] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> ArtifactInfo:
        payload: dict[str, Any] = {"path": path}
        if storage_id:
            payload["storage_id"] = storage_id
        if storage_key:
            payload["storage_key"] = storage_key
        if version is not None:
            payload["version"] = version
        if filename:
            payload["filename"] = filename
        data = self._client.call_rpc("files.publish", payload, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
        return ArtifactInfo.from_dict(data if isinstance(data, Mapping) else {})

    def download_artifact(
        self,
        key: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> ArtifactDownload:
        return self._client.download_artifact(key, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)


class AsyncSandboxClient:
    """Focused asyncio client for Apex standalone sandboxes and versioned file storage."""

    def __init__(
        self,
        base_url: Optional[str] = None,
        *,
        api_key: Optional[str] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = 300.0,
        stream_timeout: Optional[float] = None,
        ssl_context: Optional[ssl.SSLContext] = None,
        opener: Optional[urllib.request.OpenerDirector] = None,
        client: Optional[AsyncApexClient] = None,
    ) -> None:
        if client is not None:
            self._sync = SandboxClient(client=client._sync)
        else:
            self._sync = SandboxClient(
                base_url,
                api_key=api_key,
                tenant_id=tenant_id,
                end_user_id=end_user_id,
                trace_id=trace_id,
                timeout=timeout,
                stream_timeout=stream_timeout,
                ssl_context=ssl_context,
                opener=opener,
            )

    async def __aenter__(self) -> AsyncSandboxClient:
        return self

    async def __aexit__(self, exc_type: Any, exc: Any, tb: Any) -> None:
        await self.aclose()

    async def aclose(self) -> None:
        self._sync.close()

    async def list_templates(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[SandboxTemplate]:
        return await asyncio.to_thread(self._sync.list_templates, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def get_template(
        self,
        name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxTemplate:
        return await asyncio.to_thread(self._sync.get_template, name, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def upsert_template(
        self,
        req: Mapping[str, Any],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxTemplate:
        return await asyncio.to_thread(self._sync.upsert_template, req, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def delete_template(
        self,
        name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> None:
        await asyncio.to_thread(self._sync.delete_template, name, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def exec(
        self,
        req: Union[SandboxExecRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxExecution:
        return await asyncio.to_thread(self._sync.exec, req, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def status(
        self,
        exec_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxExecution:
        return await asyncio.to_thread(self._sync.status, exec_id, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def list_executions(
        self,
        *,
        limit: int = 30,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[SandboxExecution]:
        return await asyncio.to_thread(self._sync.list_executions, limit=limit, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def cancel(
        self,
        exec_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxExecution:
        return await asyncio.to_thread(self._sync.cancel, exec_id, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def stream(
        self,
        exec_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> AsyncGenerator[StreamEvent, None]:
        body = json.dumps({"exec_id": exec_id}).encode("utf-8")
        async for ev in _async_iter_sse(
            lambda: self._sync._client._open_request(
                "POST",
                "/rpc/v1/sandbox.stream",
                body=body,
                extra_headers={"Content-Type": "application/json", "Accept": "text/event-stream"},
                tenant_id=tenant_id,
                end_user_id=end_user_id,
                trace_id=trace_id,
                timeout=timeout,
                options=options,
                streaming=True,
            )
        ):
            yield ev

    async def list_instances(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[SandboxInstance]:
        return await asyncio.to_thread(self._sync.list_instances, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def get_instance(
        self,
        task_name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxInstanceDetail:
        return await asyncio.to_thread(self._sync.get_instance, task_name, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def destroy_instance(
        self,
        task_name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> None:
        await asyncio.to_thread(self._sync.destroy_instance, task_name, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def debug_exec(
        self,
        task_name: str,
        command: Sequence[str],
        *,
        workdir: Optional[str] = None,
        timeout_seconds: Optional[int] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxDebugExecResult:
        return await asyncio.to_thread(self._sync.debug_exec, task_name, command, workdir=workdir, timeout_seconds=timeout_seconds, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def get_policy(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxPolicy:
        return await asyncio.to_thread(self._sync.get_policy, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def update_policy(
        self,
        *,
        ephemeral_idle_seconds: Optional[int] = None,
        persistent_idle_seconds: Optional[int] = None,
        storage_warm_idle_seconds: Optional[int] = None,
        default_warm_pool_size: Optional[int] = None,
        reset: bool = False,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> SandboxPolicy:
        return await asyncio.to_thread(
            self._sync.update_policy,
            ephemeral_idle_seconds=ephemeral_idle_seconds,
            persistent_idle_seconds=persistent_idle_seconds,
            storage_warm_idle_seconds=storage_warm_idle_seconds,
            default_warm_pool_size=default_warm_pool_size,
            reset=reset,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def list_spaces(
        self,
        *,
        limit: int = 50,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[StorageSpace]:
        return await asyncio.to_thread(self._sync.list_spaces, limit=limit, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def upload_input(
        self,
        filename: str,
        data: bytes,
        *,
        content_type: Optional[str] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> StorageUploadInputResult:
        return await asyncio.to_thread(self._sync.upload_input, filename, data, content_type=content_type, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def list_files(
        self,
        storage_key: str = "",
        *,
        storage_id: Optional[str] = None,
        prefix: Optional[str] = None,
        version: Optional[int] = None,
        limit: Optional[int] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> StorageListResult:
        return await asyncio.to_thread(self._sync.list_files, storage_key, storage_id=storage_id, prefix=prefix, version=version, limit=limit, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def read_file(
        self,
        storage_key: str = "",
        path: str = "",
        *,
        storage_id: Optional[str] = None,
        version: Optional[int] = None,
        encoding: Optional[str] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> StorageReadResult:
        return await asyncio.to_thread(self._sync.read_file, storage_key, path, storage_id=storage_id, version=version, encoding=encoding, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def write_file(
        self,
        storage_key: str = "",
        path: str = "",
        *,
        storage_id: Optional[str] = None,
        content: Optional[str] = None,
        content_base64: Optional[str] = None,
        content_type: Optional[str] = None,
        mode: Optional[int] = None,
        expected_version: Optional[int] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> StorageWriteResult:
        return await asyncio.to_thread(self._sync.write_file, storage_key, path, storage_id=storage_id, content=content, content_base64=content_base64, content_type=content_type, mode=mode, expected_version=expected_version, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def delete_file(
        self,
        storage_key: str = "",
        path: str = "",
        *,
        storage_id: Optional[str] = None,
        expected_version: Optional[int] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> StorageDeleteResult:
        return await asyncio.to_thread(self._sync.delete_file, storage_key, path, storage_id=storage_id, expected_version=expected_version, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def publish_file(
        self,
        storage_key: str = "",
        path: str = "",
        *,
        storage_id: Optional[str] = None,
        version: Optional[int] = None,
        filename: Optional[str] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> ArtifactInfo:
        return await asyncio.to_thread(self._sync.publish_file, storage_key, path, storage_id=storage_id, version=version, filename=filename, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)

    async def download_artifact(
        self,
        key: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> ArtifactDownload:
        return await asyncio.to_thread(self._sync.download_artifact, key, tenant_id=tenant_id, end_user_id=end_user_id, trace_id=trace_id, timeout=timeout, options=options)
