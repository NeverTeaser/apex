"""Typed data models for the Apex Cloud Agent Platform Python SDK."""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any, Callable, Mapping, Optional, TypeVar, Union

T = TypeVar("T")


def _omit_none(data: dict[str, Any]) -> dict[str, Any]:
    return {k: v for k, v in data.items() if v is not None}


def _str(value: Any, default: str = "") -> str:
    if value is None:
        return default
    return str(value)


def _opt_str(value: Any) -> Optional[str]:
    if value is None:
        return None
    s = str(value)
    return s if s != "" else None


def _int(value: Any, default: int = 0) -> int:
    if value is None or isinstance(value, bool):
        return default
    try:
        return int(value)
    except (TypeError, ValueError):
        return default


def _opt_int(value: Any) -> Optional[int]:
    if value is None or isinstance(value, bool):
        return None
    try:
        return int(value)
    except (TypeError, ValueError):
        return None


def _float(value: Any, default: float = 0.0) -> float:
    if value is None or isinstance(value, bool):
        return default
    try:
        return float(value)
    except (TypeError, ValueError):
        return default


def _opt_float(value: Any) -> Optional[float]:
    if value is None or isinstance(value, bool):
        return None
    try:
        return float(value)
    except (TypeError, ValueError):
        return None


def _bool(value: Any, default: bool = False) -> bool:
    if value is None:
        return default
    return bool(value)


def _opt_bool(value: Any) -> Optional[bool]:
    if value is None:
        return None
    return bool(value)


def _list_of(items: Any, parser: Callable[[Mapping[str, Any]], T]) -> list[T]:
    if not isinstance(items, list):
        return []
    return [parser(item) for item in items if isinstance(item, Mapping)]


def _str_list(items: Any) -> list[str]:
    if not isinstance(items, list):
        return []
    return [str(item) for item in items if item is not None]


@dataclass
class CallOptions:
    """Per-request header and timeout overrides."""

    tenant_id: Optional[str] = None
    end_user_id: Optional[str] = None
    trace_id: Optional[str] = None
    timeout: Optional[float] = None


@dataclass
class HealthStatus:
    """Response from GET /healthz."""

    status: str = ""
    time: Optional[str] = None

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> HealthStatus:
        return cls(
            status=_str(data.get("status")),
            time=_opt_str(data.get("time")),
        )


@dataclass
class MCPBinding:
    """MCP server capability binding for an agent task."""

    mcp_id: str
    allowed_tools: Optional[list[str]] = None

    def to_dict(self) -> dict[str, Any]:
        return _omit_none(
            {
                "mcp_id": self.mcp_id,
                "allowed_tools": self.allowed_tools,
            }
        )

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> MCPBinding:
        allowed = data.get("allowed_tools")
        return cls(
            mcp_id=_str(data.get("mcp_id")),
            allowed_tools=_str_list(allowed) if isinstance(allowed, list) else None,
        )


@dataclass
class CreateTaskRequest:
    """Request payload for POST /rpc/v1/agent.create."""

    name: str
    atespace: Optional[str] = None
    runner: Optional[str] = None
    workspace_name: Optional[str] = None
    gateway_name: Optional[str] = None
    model_config_id: Optional[str] = None
    model: Optional[str] = None
    system_prompt: Optional[str] = None
    cpu_limit: Optional[str] = None
    memory_limit: Optional[str] = None
    tool_preset: Optional[str] = None
    enabled_tools: Optional[list[str]] = None
    approval_tools: Optional[list[str]] = None
    tool_permissions: Optional[dict[str, str]] = None
    skill_ids: Optional[list[str]] = None
    mcp_bindings: Optional[list[Union[MCPBinding, Mapping[str, Any]]]] = None
    enable_collab: Optional[bool] = None
    collab_allowed_agents: Optional[list[str]] = None
    env_profile_ids: Optional[list[str]] = None
    extra_env: Optional[dict[str, str]] = None

    def to_dict(self) -> dict[str, Any]:
        bindings: Optional[list[dict[str, Any]]] = None
        if self.mcp_bindings is not None:
            bindings = [
                item.to_dict() if isinstance(item, MCPBinding) else dict(item)
                for item in self.mcp_bindings
            ]
        return _omit_none(
            {
                "name": self.name,
                "atespace": self.atespace,
                "runner": self.runner,
                "workspace_name": self.workspace_name,
                "gateway_name": self.gateway_name,
                "model_config_id": self.model_config_id,
                "model": self.model,
                "system_prompt": self.system_prompt,
                "cpu_limit": self.cpu_limit,
                "memory_limit": self.memory_limit,
                "tool_preset": self.tool_preset,
                "enabled_tools": self.enabled_tools,
                "approval_tools": self.approval_tools,
                "tool_permissions": self.tool_permissions,
                "skill_ids": self.skill_ids,
                "mcp_bindings": bindings,
                "enable_collab": self.enable_collab,
                "collab_allowed_agents": self.collab_allowed_agents,
                "env_profile_ids": self.env_profile_ids,
                "extra_env": self.extra_env,
            }
        )


@dataclass
class Attachment:
    """Multimodal input attachment (image or PDF)."""

    artifact_key: Optional[str] = None
    data_base64: Optional[str] = None
    url: Optional[str] = None
    mime_type: Optional[str] = None
    filename: Optional[str] = None

    def to_dict(self) -> dict[str, Any]:
        return _omit_none(
            {
                "artifact_key": self.artifact_key,
                "data_base64": self.data_base64,
                "url": self.url,
                "mime_type": self.mime_type,
                "filename": self.filename,
            }
        )


@dataclass
class ResponseFormat:
    """Structured output constraint (text, json_object, or json_schema)."""

    type: str = "text"
    json_schema: Optional[dict[str, Any]] = None

    def to_dict(self) -> dict[str, Any]:
        return _omit_none({"type": self.type, "json_schema": self.json_schema})


@dataclass
class InvokeRequest:
    """Request payload for POST /rpc/v1/agent.invoke.

    Note: ``async_mode`` is serialized to the JSON field ``"async"`` because
    ``async`` is a reserved keyword in Python.
    """

    message: str = ""
    session_id: Optional[str] = None
    model: Optional[str] = None
    reasoning_effort: Optional[str] = None
    workspace_name: Optional[str] = None
    env_profile_ids: Optional[list[str]] = None
    auto_resume: Optional[bool] = None
    timeout_seconds: Optional[int] = None
    input_artifacts: Optional[list[str]] = None
    attachments: Optional[list[Union[Attachment, Mapping[str, Any]]]] = None
    response_format: Optional[Union[ResponseFormat, Mapping[str, Any]]] = None
    async_mode: Optional[bool] = None
    callback_url: Optional[str] = None
    callback_secret: Optional[str] = None
    callback_headers: Optional[dict[str, str]] = None

    def to_dict(self) -> dict[str, Any]:
        atts = (
            [a.to_dict() if isinstance(a, Attachment) else dict(a) for a in self.attachments]
            if self.attachments is not None
            else None
        )
        rf = (
            self.response_format.to_dict()
            if isinstance(self.response_format, ResponseFormat)
            else (dict(self.response_format) if self.response_format is not None else None)
        )
        return _omit_none(
            {
                "message": self.message or None,
                "session_id": self.session_id,
                "model": self.model,
                "reasoning_effort": self.reasoning_effort,
                "workspace_name": self.workspace_name,
                "env_profile_ids": self.env_profile_ids,
                "auto_resume": self.auto_resume,
                "timeout_seconds": self.timeout_seconds,
                "input_artifacts": self.input_artifacts,
                "attachments": atts,
                "response_format": rf,
                "async": self.async_mode,
                "callback_url": self.callback_url,
                "callback_secret": self.callback_secret,
                "callback_headers": self.callback_headers,
            }
        )


@dataclass
class ChatRequest:
    """Request payload for POST /rpc/v1/agent.invokeStream."""

    message: str = ""
    session_id: Optional[str] = None
    model: Optional[str] = None
    reasoning_effort: Optional[str] = None
    workspace_name: Optional[str] = None
    env_profile_ids: Optional[list[str]] = None
    auto_resume: Optional[bool] = None
    attachments: Optional[list[Union[Attachment, Mapping[str, Any]]]] = None
    response_format: Optional[Union[ResponseFormat, Mapping[str, Any]]] = None

    def to_dict(self) -> dict[str, Any]:
        atts = (
            [a.to_dict() if isinstance(a, Attachment) else dict(a) for a in self.attachments]
            if self.attachments is not None
            else None
        )
        rf = (
            self.response_format.to_dict()
            if isinstance(self.response_format, ResponseFormat)
            else (dict(self.response_format) if self.response_format is not None else None)
        )
        return _omit_none(
            {
                "message": self.message or None,
                "session_id": self.session_id,
                "model": self.model,
                "reasoning_effort": self.reasoning_effort,
                "workspace_name": self.workspace_name,
                "env_profile_ids": self.env_profile_ids,
                "auto_resume": self.auto_resume,
                "attachments": atts,
                "response_format": rf,
            }
        )


@dataclass
class ArtifactInfo:
    """Metadata describing a durable MinIO artifact."""

    key: str = ""
    filename: str = ""
    task: Optional[str] = None
    atespace: Optional[str] = None
    size: Optional[int] = None
    content_type: Optional[str] = None
    download_path: Optional[str] = None
    last_modified: Optional[str] = None

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> ArtifactInfo:
        return cls(
            key=_str(data.get("key")),
            filename=_str(data.get("filename")),
            task=_opt_str(data.get("task")),
            atespace=_opt_str(data.get("atespace")),
            size=_opt_int(data.get("size")),
            content_type=_opt_str(data.get("content_type")),
            download_path=_opt_str(data.get("download_path")),
            last_modified=_opt_str(data.get("last_modified")),
        )


@dataclass
class ArtifactDownload:
    """Binary content and response metadata for a downloaded artifact."""

    data: bytes
    content_type: str = "application/octet-stream"
    filename: str = ""

    def text(self, encoding: str = "utf-8") -> str:
        """Decode artifact bytes as text."""
        return self.data.decode(encoding)


@dataclass
class TurnMessage:
    """One user-visible assistant progress or final message inside a logical turn."""

    id: str = ""
    kind: str = ""
    content: str = ""
    step: Optional[int] = None
    timestamp: Optional[str] = None

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> TurnMessage:
        return cls(
            id=_str(data.get("id")),
            kind=_str(data.get("kind")),
            content=_str(data.get("content")),
            step=_opt_int(data.get("step")),
            timestamp=_opt_str(data.get("timestamp")),
        )


@dataclass
class TranscriptStep:
    """A single reasoning or tool step inside a turn transcript."""

    kind: str = ""
    step: Optional[int] = None
    tool: Optional[str] = None
    tool_call_id: Optional[str] = None
    input: Optional[str] = None
    content: Optional[str] = None
    exit_code: Optional[int] = None

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> TranscriptStep:
        return cls(
            kind=_str(data.get("kind")),
            step=_opt_int(data.get("step")),
            tool=_opt_str(data.get("tool")),
            tool_call_id=_opt_str(data.get("tool_call_id")),
            input=_opt_str(data.get("input")),
            content=_opt_str(data.get("content")),
            exit_code=_opt_int(data.get("exit_code")),
        )


@dataclass
class TranscriptMessage:
    """A user or assistant message stored in a session transcript."""

    role: str = ""
    runner: Optional[str] = None
    run_id: Optional[str] = None
    trace_id: Optional[str] = None
    source: Optional[str] = None
    model: Optional[str] = None
    duration_ms: Optional[int] = None
    first_token_ms: Optional[int] = None
    input_tokens: Optional[int] = None
    output_tokens: Optional[int] = None
    estimated_cost: Optional[float] = None
    cost_currency: Optional[str] = None
    content: Optional[str] = None
    messages: list[TurnMessage] = field(default_factory=list)
    steps: list[TranscriptStep] = field(default_factory=list)
    artifacts: list[ArtifactInfo] = field(default_factory=list)
    timestamp: Optional[str] = None

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> TranscriptMessage:
        return cls(
            role=_str(data.get("role")),
            runner=_opt_str(data.get("runner")),
            run_id=_opt_str(data.get("run_id")),
            trace_id=_opt_str(data.get("trace_id")),
            source=_opt_str(data.get("source")),
            model=_opt_str(data.get("model")),
            duration_ms=_opt_int(data.get("duration_ms")),
            first_token_ms=_opt_int(data.get("first_token_ms")),
            input_tokens=_opt_int(data.get("input_tokens")),
            output_tokens=_opt_int(data.get("output_tokens")),
            estimated_cost=_opt_float(data.get("estimated_cost")),
            cost_currency=_opt_str(data.get("cost_currency")),
            content=data.get("content") if isinstance(data.get("content"), str) else None,
            messages=_list_of(data.get("messages"), TurnMessage.from_dict),
            steps=_list_of(data.get("steps"), TranscriptStep.from_dict),
            artifacts=_list_of(data.get("artifacts"), ArtifactInfo.from_dict),
            timestamp=_opt_str(data.get("timestamp")),
        )


@dataclass
class InvokeResult:
    """Result from POST /rpc/v1/agent.invoke."""

    task: str = ""
    atespace: str = ""
    req_id: str = ""
    run_id: Optional[str] = None
    trace_id: Optional[str] = None
    status: Optional[str] = None
    runner: str = ""
    model: Optional[str] = None
    session_id: str = ""
    end_user_id: Optional[str] = None
    current_step: Optional[str] = None
    step_summary: Optional[str] = None
    content: str = ""
    messages: list[TurnMessage] = field(default_factory=list)
    steps: list[TranscriptStep] = field(default_factory=list)
    artifacts: list[ArtifactInfo] = field(default_factory=list)
    duration_ms: int = 0
    first_token_ms: Optional[int] = None
    input_tokens: Optional[int] = None
    output_tokens: Optional[int] = None
    estimated_cost: Optional[float] = None
    cost_currency: Optional[str] = None
    callback_url: Optional[str] = None
    error: Optional[str] = None

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> InvokeResult:
        return cls(
            task=_str(data.get("task")),
            atespace=_str(data.get("atespace")),
            req_id=_str(data.get("req_id")),
            run_id=_opt_str(data.get("run_id")),
            trace_id=_opt_str(data.get("trace_id")),
            status=_opt_str(data.get("status")),
            runner=_str(data.get("runner")),
            model=_opt_str(data.get("model")),
            session_id=_str(data.get("session_id")),
            end_user_id=_opt_str(data.get("end_user_id")),
            current_step=_opt_str(data.get("current_step")),
            step_summary=_opt_str(data.get("step_summary")),
            content=_str(data.get("content")),
            messages=_list_of(data.get("messages"), TurnMessage.from_dict),
            steps=_list_of(data.get("steps"), TranscriptStep.from_dict),
            artifacts=_list_of(data.get("artifacts"), ArtifactInfo.from_dict),
            duration_ms=_int(data.get("duration_ms")),
            first_token_ms=_opt_int(data.get("first_token_ms")),
            input_tokens=_opt_int(data.get("input_tokens")),
            output_tokens=_opt_int(data.get("output_tokens")),
            estimated_cost=_opt_float(data.get("estimated_cost")),
            cost_currency=_opt_str(data.get("cost_currency")),
            callback_url=_opt_str(data.get("callback_url")),
            error=_opt_str(data.get("error")),
        )


@dataclass
class StreamEvent:
    """One Server-Sent Event frame emitted by /rpc/v1/agent.invokeStream or /rpc/v1/run.stream."""

    event: str = "message"
    id: Optional[str] = None
    type: Optional[str] = None
    seq: Optional[int] = None
    step: Optional[int] = None
    message_id: Optional[str] = None
    message_kind: Optional[str] = None
    run_id: Optional[str] = None
    req_id: Optional[str] = None
    trace_id: Optional[str] = None
    task: Optional[str] = None
    session_id: Optional[str] = None
    end_user_id: Optional[str] = None
    content: Optional[str] = None
    message: Optional[str] = None
    tool: Optional[str] = None
    tool_call_id: Optional[str] = None
    tool_input: Optional[str] = None
    approval_id: Optional[str] = None
    exit_code: Optional[int] = None
    exec_id: Optional[str] = None
    stream: Optional[str] = None
    status: Optional[str] = None
    commit_status: Optional[str] = None
    committed_version: Optional[int] = None
    artifact: Optional[ArtifactInfo] = None
    artifacts: list[ArtifactInfo] = field(default_factory=list)
    timestamp: Optional[str] = None
    error: Optional[str] = None
    meta: Optional[dict[str, Any]] = None
    raw_data: Optional[str] = None

    @classmethod
    def from_dict(
        cls,
        data: Mapping[str, Any],
        *,
        event_name: str = "",
        event_id: str = "",
        raw_data: Optional[str] = None,
    ) -> StreamEvent:
        art = data.get("artifact")
        meta = data.get("meta")
        ev_type = _opt_str(data.get("type"))
        resolved_event = event_name or ev_type or _opt_str(data.get("event")) or "message"
        resolved_id = event_id or _opt_str(data.get("id"))
        content_raw = data.get("content")
        return cls(
            event=resolved_event,
            id=resolved_id,
            type=ev_type,
            seq=_opt_int(data.get("seq")),
            step=_opt_int(data.get("step")),
            message_id=_opt_str(data.get("message_id")),
            message_kind=_opt_str(data.get("message_kind")),
            run_id=_opt_str(data.get("run_id")),
            req_id=_opt_str(data.get("req_id")),
            trace_id=_opt_str(data.get("trace_id")),
            task=_opt_str(data.get("task")),
            session_id=_opt_str(data.get("session_id")),
            end_user_id=_opt_str(data.get("end_user_id")),
            content=content_raw if isinstance(content_raw, str) else None,
            message=_opt_str(data.get("message")),
            tool=_opt_str(data.get("tool")),
            tool_call_id=_opt_str(data.get("tool_call_id")),
            tool_input=_opt_str(data.get("tool_input")),
            approval_id=_opt_str(data.get("approval_id")),
            exit_code=_opt_int(data.get("exit_code")),
            exec_id=_opt_str(data.get("exec_id")),
            stream=_opt_str(data.get("stream")),
            status=_opt_str(data.get("status")),
            commit_status=_opt_str(data.get("commit_status")),
            committed_version=_opt_int(data.get("committed_version")),
            artifact=ArtifactInfo.from_dict(art) if isinstance(art, Mapping) else None,
            artifacts=_list_of(data.get("artifacts"), ArtifactInfo.from_dict),
            timestamp=_opt_str(data.get("timestamp")),
            error=_opt_str(data.get("error")),
            meta=dict(meta) if isinstance(meta, Mapping) else None,
            raw_data=raw_data,
        )


@dataclass
class TaskSessionSummary:
    """Summary of a session belonging to a single task instance."""

    session_id: str = ""
    title: Optional[str] = None
    end_user_id: Optional[str] = None
    system_prompt: Optional[str] = None
    system_prompt_mode: Optional[str] = None
    collab_enabled: Optional[bool] = None
    collab_allowed_agents: Optional[list[str]] = None
    message_count: int = 0
    last_message: Optional[str] = None
    last_updated_at: Optional[str] = None

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> TaskSessionSummary:
        raw_collab = data.get("collab_enabled")
        raw_allowed = data.get("collab_allowed_agents")
        return cls(
            session_id=_str(data.get("session_id")),
            title=_opt_str(data.get("title")),
            end_user_id=_opt_str(data.get("end_user_id")),
            system_prompt=_opt_str(data.get("system_prompt")),
            system_prompt_mode=_opt_str(data.get("system_prompt_mode")),
            collab_enabled=bool(raw_collab) if isinstance(raw_collab, bool) else None,
            collab_allowed_agents=_str_list(raw_allowed) if isinstance(raw_allowed, list) else None,
            message_count=_int(data.get("message_count")),
            last_message=_opt_str(data.get("last_message")),
            last_updated_at=_opt_str(data.get("last_updated_at")),
        )


@dataclass
class MessagesResponse:
    """Transcript messages and optional active run for a session."""

    session_id: str = ""
    end_user_id: Optional[str] = None
    messages: list[TranscriptMessage] = field(default_factory=list)
    active_run: Optional[dict[str, Any]] = None

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> MessagesResponse:
        active = data.get("active_run")
        return cls(
            session_id=_str(data.get("session_id")),
            end_user_id=_opt_str(data.get("end_user_id")),
            messages=_list_of(data.get("messages"), TranscriptMessage.from_dict),
            active_run=dict(active) if isinstance(active, Mapping) else None,
        )


@dataclass
class AgentRun:
    """Observability record for a single agent run."""

    id: str = ""
    trace_id: Optional[str] = None
    parent_run_id: Optional[str] = None
    atespace: str = ""
    task_name: str = ""
    team_id: Optional[str] = None
    source: Optional[str] = None
    caller_type: Optional[str] = None
    caller_id: Optional[str] = None
    caller_name: Optional[str] = None
    end_user_id: Optional[str] = None
    runner: Optional[str] = None
    model: Optional[str] = None
    prompt: str = ""
    status: str = ""
    content: Optional[str] = None
    steps: list[TranscriptStep] = field(default_factory=list)
    artifacts: list[ArtifactInfo] = field(default_factory=list)
    session_id: Optional[str] = None
    error_message: Optional[str] = None
    created_at: str = ""
    finished_at: Optional[str] = None
    duration_ms: Optional[int] = None
    first_token_ms: Optional[int] = None
    input_tokens: Optional[int] = None
    output_tokens: Optional[int] = None
    estimated_cost: Optional[float] = None
    cost_currency: Optional[str] = None
    tool_call_count: Optional[int] = None

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> AgentRun:
        content_raw = data.get("content")
        return cls(
            id=_str(data.get("id")),
            trace_id=_opt_str(data.get("trace_id")),
            parent_run_id=_opt_str(data.get("parent_run_id")),
            atespace=_str(data.get("atespace")),
            task_name=_str(data.get("task_name")),
            team_id=_opt_str(data.get("team_id")),
            source=_opt_str(data.get("source")),
            caller_type=_opt_str(data.get("caller_type")),
            caller_id=_opt_str(data.get("caller_id")),
            caller_name=_opt_str(data.get("caller_name")),
            end_user_id=_opt_str(data.get("end_user_id")),
            runner=_opt_str(data.get("runner")),
            model=_opt_str(data.get("model")),
            prompt=_str(data.get("prompt")),
            status=_str(data.get("status")),
            content=content_raw if isinstance(content_raw, str) else None,
            steps=_list_of(data.get("steps"), TranscriptStep.from_dict),
            artifacts=_list_of(data.get("artifacts"), ArtifactInfo.from_dict),
            session_id=_opt_str(data.get("session_id")),
            error_message=_opt_str(data.get("error_message")),
            created_at=_str(data.get("created_at")),
            finished_at=_opt_str(data.get("finished_at")),
            duration_ms=_opt_int(data.get("duration_ms")),
            first_token_ms=_opt_int(data.get("first_token_ms")),
            input_tokens=_opt_int(data.get("input_tokens")),
            output_tokens=_opt_int(data.get("output_tokens")),
            estimated_cost=_opt_float(data.get("estimated_cost")),
            cost_currency=_opt_str(data.get("cost_currency")),
            tool_call_count=_opt_int(data.get("tool_call_count")),
        )


@dataclass
class ListRunsQuery:
    """Query filters for POST /rpc/v1/run.list."""

    task: Optional[str] = None
    session_id: Optional[str] = None
    end_user_id: Optional[str] = None
    source: Optional[str] = None
    status: Optional[str] = None
    trace_id: Optional[str] = None
    q: Optional[str] = None
    limit: Optional[int] = None
    offset: Optional[int] = None

    def to_params(self) -> dict[str, Any]:
        return _omit_none(
            {
                "task": self.task,
                "session_id": self.session_id,
                "end_user_id": self.end_user_id,
                "source": self.source,
                "status": self.status,
                "trace_id": self.trace_id,
                "q": self.q,
                "limit": self.limit,
                "offset": self.offset,
            }
        )


@dataclass
class RunListResult:
    """Paginated response from POST /rpc/v1/run.list."""

    runs: list[AgentRun] = field(default_factory=list)
    total: int = 0
    limit: int = 0
    offset: int = 0

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> RunListResult:
        return cls(
            runs=_list_of(data.get("runs"), AgentRun.from_dict),
            total=_int(data.get("total")),
            limit=_int(data.get("limit")),
            offset=_int(data.get("offset")),
        )


@dataclass
class EndUserStatsBreakdown:
    """Per-end-user usage and cost summary inside RunStats."""

    end_user_id: str = ""
    total_runs: int = 0
    completed_runs: int = 0
    failed_runs: int = 0
    avg_duration_ms: int = 0
    input_tokens: int = 0
    output_tokens: int = 0
    estimated_cost: float = 0.0
    cost_currency: str = ""

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> EndUserStatsBreakdown:
        return cls(
            end_user_id=_str(data.get("end_user_id")),
            total_runs=_int(data.get("total_runs")),
            completed_runs=_int(data.get("completed_runs")),
            failed_runs=_int(data.get("failed_runs")),
            avg_duration_ms=_int(data.get("avg_duration_ms")),
            input_tokens=_int(data.get("input_tokens")),
            output_tokens=_int(data.get("output_tokens")),
            estimated_cost=_float(data.get("estimated_cost")),
            cost_currency=_str(data.get("cost_currency")),
        )


@dataclass
class RunStatsQuery:
    """Query filters for POST /rpc/v1/run.stats."""

    task: Optional[str] = None
    end_user_id: Optional[str] = None
    range: Optional[str] = None

    def to_params(self) -> dict[str, Any]:
        return _omit_none(
            {
                "task": self.task,
                "end_user_id": self.end_user_id,
                "range": self.range,
            }
        )


@dataclass
class RunStats:
    """Aggregated run volume, latency, token, and cost statistics."""

    atespace: str = ""
    task_name: Optional[str] = None
    end_user_id: Optional[str] = None
    range: str = ""
    total_runs: int = 0
    completed_runs: int = 0
    failed_runs: int = 0
    canceled_runs: int = 0
    running_runs: int = 0
    success_rate: float = 0.0
    avg_duration_ms: int = 0
    p50_duration_ms: int = 0
    p95_duration_ms: int = 0
    avg_first_token_ms: int = 0
    input_tokens: int = 0
    output_tokens: int = 0
    total_tokens: int = 0
    estimated_cost: float = 0.0
    cost_currency: str = ""
    by_end_user: list[EndUserStatsBreakdown] = field(default_factory=list)

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> RunStats:
        return cls(
            atespace=_str(data.get("atespace")),
            task_name=_opt_str(data.get("task_name")),
            end_user_id=_opt_str(data.get("end_user_id")),
            range=_str(data.get("range")),
            total_runs=_int(data.get("total_runs")),
            completed_runs=_int(data.get("completed_runs")),
            failed_runs=_int(data.get("failed_runs")),
            canceled_runs=_int(data.get("canceled_runs")),
            running_runs=_int(data.get("running_runs")),
            success_rate=_float(data.get("success_rate")),
            avg_duration_ms=_int(data.get("avg_duration_ms")),
            p50_duration_ms=_int(data.get("p50_duration_ms")),
            p95_duration_ms=_int(data.get("p95_duration_ms")),
            avg_first_token_ms=_int(data.get("avg_first_token_ms")),
            input_tokens=_int(data.get("input_tokens")),
            output_tokens=_int(data.get("output_tokens")),
            total_tokens=_int(data.get("total_tokens")),
            estimated_cost=_float(data.get("estimated_cost")),
            cost_currency=_str(data.get("cost_currency")),
            by_end_user=_list_of(data.get("by_end_user"), EndUserStatsBreakdown.from_dict),
        )


@dataclass
class LifecycleQuery:
    """Query filters for POST /rpc/v1/run.lifecycle."""

    task: Optional[str] = None
    end_user_id: Optional[str] = None
    range: Optional[str] = None
    kind: Optional[str] = None
    limit: Optional[int] = None
    offset: Optional[int] = None

    def to_params(self) -> dict[str, Any]:
        return _omit_none(
            {
                "task": self.task,
                "end_user_id": self.end_user_id,
                "range": self.range,
                "kind": self.kind,
                "limit": self.limit,
                "offset": self.offset,
            }
        )


@dataclass
class LifecycleEvent:
    """A single sandbox start or session creation lifecycle event."""

    id: int = 0
    task_name: str = ""
    kind: str = ""
    source: str = ""
    session_id: Optional[str] = None
    caller_name: Optional[str] = None
    end_user_id: Optional[str] = None
    runner: Optional[str] = None
    started_at: str = ""
    status: str = ""
    failure: Optional[str] = None
    duration_ms: int = 0
    retired: Optional[bool] = None

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> LifecycleEvent:
        return cls(
            id=_int(data.get("id")),
            task_name=_str(data.get("task_name")),
            kind=_str(data.get("kind")),
            source=_str(data.get("source")),
            session_id=_opt_str(data.get("session_id")),
            caller_name=_opt_str(data.get("caller_name")),
            end_user_id=_opt_str(data.get("end_user_id")),
            runner=_opt_str(data.get("runner")),
            started_at=_str(data.get("started_at")),
            status=_str(data.get("status")),
            failure=_opt_str(data.get("failure")),
            duration_ms=_int(data.get("duration_ms")),
            retired=_opt_bool(data.get("retired")),
        )


@dataclass
class LifecycleReport:
    """Aggregated lifecycle startup & session metrics plus paginated events."""

    starts: int = 0
    ready: int = 0
    failed: int = 0
    avg_ready_ms: int = 0
    sessions: int = 0
    historical: int = 0
    total: int = 0
    events: list[LifecycleEvent] = field(default_factory=list)

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> LifecycleReport:
        return cls(
            starts=_int(data.get("starts")),
            ready=_int(data.get("ready")),
            failed=_int(data.get("failed")),
            avg_ready_ms=_int(data.get("avg_ready_ms")),
            sessions=_int(data.get("sessions")),
            historical=_int(data.get("historical")),
            total=_int(data.get("total")),
            events=_list_of(data.get("events"), LifecycleEvent.from_dict),
        )


@dataclass
class GlobalSessionsQuery:
    """Query filters for POST /rpc/v1/session.list."""

    task: Optional[str] = None
    session_id: Optional[str] = None
    end_user_id: Optional[str] = None
    q: Optional[str] = None
    limit: Optional[int] = None
    offset: Optional[int] = None

    def to_params(self) -> dict[str, Any]:
        return _omit_none(
            {
                "task": self.task,
                "session_id": self.session_id,
                "end_user_id": self.end_user_id,
                "q": self.q,
                "limit": self.limit,
                "offset": self.offset,
            }
        )


@dataclass
class GlobalSessionSummary:
    """Cross-task session summary returned by POST /rpc/v1/session.list."""

    atespace: str = ""
    task_name: str = ""
    session_id: str = ""
    end_user_id: Optional[str] = None
    message_count: int = 0
    run_count: int = 0
    last_duration_ms: int = 0
    total_duration_ms: int = 0
    avg_duration_ms: int = 0
    avg_first_token_ms: int = 0
    running: bool = False
    last_prompt: Optional[str] = None
    last_message: Optional[str] = None
    total_tokens: int = 0
    estimated_cost: float = 0.0
    cost_currency: Optional[str] = None
    last_updated_at: str = ""

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> GlobalSessionSummary:
        return cls(
            atespace=_str(data.get("atespace")),
            task_name=_str(data.get("task_name")),
            session_id=_str(data.get("session_id")),
            end_user_id=_opt_str(data.get("end_user_id")),
            message_count=_int(data.get("message_count")),
            run_count=_int(data.get("run_count")),
            last_duration_ms=_int(data.get("last_duration_ms")),
            total_duration_ms=_int(data.get("total_duration_ms")),
            avg_duration_ms=_int(data.get("avg_duration_ms")),
            avg_first_token_ms=_int(data.get("avg_first_token_ms")),
            running=_bool(data.get("running")),
            last_prompt=_opt_str(data.get("last_prompt")),
            last_message=_opt_str(data.get("last_message")),
            total_tokens=_int(data.get("total_tokens")),
            estimated_cost=_float(data.get("estimated_cost")),
            cost_currency=_opt_str(data.get("cost_currency")),
            last_updated_at=_str(data.get("last_updated_at")),
        )


@dataclass
class Webhook:
    """Outbound webhook configuration."""

    id: str = ""
    tenant_id: Optional[str] = None
    name: str = ""
    task_name: str = ""
    url: str = ""
    events: list[str] = field(default_factory=list)
    enabled: bool = False
    has_secret: bool = False

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> Webhook:
        return cls(
            id=_str(data.get("id")),
            tenant_id=_opt_str(data.get("tenant_id")),
            name=_str(data.get("name")),
            task_name=_str(data.get("task_name")),
            url=_str(data.get("url")),
            events=_str_list(data.get("events")),
            enabled=_bool(data.get("enabled")),
            has_secret=_bool(data.get("has_secret")),
        )


@dataclass
class UpsertWebhookRequest:
    """Request payload for POST /rpc/v1/webhook.upsert."""

    name: str
    url: str
    id: Optional[str] = None
    task_name: Optional[str] = None
    secret: Optional[str] = None
    events: Optional[list[str]] = None
    enabled: Optional[bool] = None

    def to_dict(self) -> dict[str, Any]:
        return _omit_none(
            {
                "id": self.id,
                "name": self.name,
                "task_name": self.task_name,
                "url": self.url,
                "secret": self.secret,
                "events": self.events,
                "enabled": self.enabled,
            }
        )


@dataclass
class RunTeamRequest:
    """Request payload for POST /rpc/v1/team.run."""

    goal: str
    timeout_seconds: Optional[int] = None
    async_mode: Optional[bool] = None
    callback_url: Optional[str] = None
    callback_secret: Optional[str] = None
    callback_headers: Optional[dict[str, str]] = None

    def to_dict(self) -> dict[str, Any]:
        return _omit_none(
            {
                "goal": self.goal,
                "timeout_seconds": self.timeout_seconds,
                "async": self.async_mode,
                "callback_url": self.callback_url,
                "callback_secret": self.callback_secret,
                "callback_headers": self.callback_headers,
            }
        )


@dataclass
class RunTeamResult:
    """Response from POST /rpc/v1/team.run."""

    result: InvokeResult = field(default_factory=InvokeResult)
    team: Optional[dict[str, Any]] = None
    board: list[dict[str, Any]] = field(default_factory=list)
    status: Optional[str] = None
    run_id: Optional[str] = None
    callback_url: Optional[str] = None

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> RunTeamResult:
        raw_result = data.get("result")
        raw_team = data.get("team")
        raw_board = data.get("board")
        board = [dict(item) for item in raw_board if isinstance(item, Mapping)] if isinstance(raw_board, list) else []
        return cls(
            result=InvokeResult.from_dict(raw_result) if isinstance(raw_result, Mapping) else InvokeResult(),
            team=dict(raw_team) if isinstance(raw_team, Mapping) else None,
            board=board,
            status=_opt_str(data.get("status")),
            run_id=_opt_str(data.get("run_id")),
            callback_url=_opt_str(data.get("callback_url")),
        )


@dataclass
class ToolApproval:
    """Human-in-the-loop tool approval record from POST /rpc/v1/approval.list or approval.decide."""

    id: str = ""
    run_id: str = ""
    atespace: str = ""
    task_name: str = ""
    tool_name: str = ""
    tool_input: Optional[str] = None
    status: str = ""
    decision_by: Optional[str] = None
    decision_reason: Optional[str] = None
    expires_at: str = ""
    decided_at: Optional[str] = None
    created_at: str = ""

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> ToolApproval:
        return cls(
            id=_str(data.get("id")),
            run_id=_str(data.get("run_id")),
            atespace=_str(data.get("atespace")),
            task_name=_str(data.get("task_name")),
            tool_name=_str(data.get("tool_name")),
            tool_input=_opt_str(data.get("tool_input")),
            status=_str(data.get("status")),
            decision_by=_opt_str(data.get("decision_by")),
            decision_reason=_opt_str(data.get("decision_reason")),
            expires_at=_str(data.get("expires_at")),
            decided_at=_opt_str(data.get("decided_at")),
            created_at=_str(data.get("created_at")),
        )
