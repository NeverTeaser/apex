"""Zero-dependency synchronous and asynchronous clients for the Apex Cloud Agent Platform."""

from __future__ import annotations

import asyncio
import hashlib
import hmac
import http
import json
import mimetypes
import socket
import ssl
import threading
import urllib.error
import urllib.parse
import urllib.request
import uuid
from typing import Any, AsyncGenerator, Callable, Generator, Mapping, Optional, Union

from .types import (
    AgentRun,
    ArtifactDownload,
    ArtifactInfo,
    CallOptions,
    ChatRequest,
    CreateTaskRequest,
    GlobalSessionsQuery,
    GlobalSessionSummary,
    HealthStatus,
    InvokeRequest,
    InvokeResult,
    LifecycleQuery,
    LifecycleReport,
    ListRunsQuery,
    MessagesResponse,
    RunListResult,
    RunStats,
    RunStatsQuery,
    RunTeamRequest,
    RunTeamResult,
    StreamEvent,
    TaskSessionSummary,
    ToolApproval,
    UpsertWebhookRequest,
    Webhook,
)

_MAX_JSON_BODY_BYTES = 16 * 1024 * 1024
_MAX_ERROR_BODY_BYTES = 1 * 1024 * 1024
_MAX_SPEC_BODY_BYTES = 4 * 1024 * 1024


class ApexError(Exception):
    """Raised when the Apex Control Plane responds with HTTP status >= 400."""

    def __init__(
        self,
        status: int,
        message: str,
        request_id: Optional[str] = None,
        trace_id: Optional[str] = None,
    ) -> None:
        self.status = status
        self.message = message
        self.request_id = request_id or None
        self.trace_id = trace_id or None
        if self.request_id:
            formatted = f"apex HTTP {status} ({self.request_id}): {message}"
        else:
            formatted = f"apex HTTP {status}: {message}"
        super().__init__(formatted)

    @property
    def status_code(self) -> int:
        """Alias for ``status``."""
        return self.status


def _clean_opt(value: Optional[str]) -> Optional[str]:
    if value is None:
        return None
    trimmed = value.strip()
    return trimmed if trimmed else None


def _encode_path_segment(value: str) -> str:
    return urllib.parse.quote(value, safe="")


def _to_query_string(query: Any) -> str:
    if query is None:
        return ""
    raw = query.to_params() if hasattr(query, "to_params") else query
    if not isinstance(raw, Mapping):
        return ""
    pairs: list[tuple[str, str]] = []
    for k, v in raw.items():
        if v is None:
            continue
        if isinstance(v, bool):
            pairs.append((str(k), "true" if v else "false"))
        else:
            s = str(v)
            if s != "":
                pairs.append((str(k), s))
    if not pairs:
        return ""
    return "?" + urllib.parse.urlencode(pairs)


def _serialize_body(body: Any) -> dict[str, Any]:
    if hasattr(body, "to_dict"):
        return body.to_dict()
    if isinstance(body, Mapping):
        return dict(body)
    raise TypeError(f"Unsupported request payload type: {type(body).__name__}")


def _parse_http_error(err: urllib.error.HTTPError) -> ApexError:
    try:
        raw = err.read(_MAX_ERROR_BODY_BYTES)
    except Exception:
        raw = b""
    finally:
        try:
            err.close()
        except Exception:
            pass

    text = raw.decode("utf-8", errors="replace").strip()
    msg = text
    if text:
        try:
            parsed = json.loads(text)
            if isinstance(parsed, Mapping):
                raw_err = parsed.get("error")
                if isinstance(raw_err, str) and raw_err.strip():
                    msg = raw_err.strip()
                elif isinstance(raw_err, Mapping) and isinstance(raw_err.get("message"), str) and raw_err["message"].strip():
                    msg = raw_err["message"].strip()
        except json.JSONDecodeError:
            pass

    if not msg:
        if err.reason:
            msg = str(err.reason)
        else:
            try:
                msg = http.HTTPStatus(err.code).phrase
            except ValueError:
                msg = f"HTTP {err.code}"

    headers = err.headers
    request_id = headers.get("X-Request-ID") if headers is not None else None
    trace_id = headers.get("X-Trace-Id") if headers is not None else None
    return ApexError(err.code, msg, request_id=request_id, trace_id=trace_id)


def _iter_sse(resp: Any) -> Generator[StreamEvent, None, None]:
    """Incrementally parse a Server-Sent Events HTTP response into StreamEvents."""
    ev_name = ""
    ev_id = ""
    data_lines: list[str] = []

    def dispatch() -> Optional[StreamEvent]:
        nonlocal ev_name, ev_id
        if not data_lines:
            ev_name = ""
            ev_id = ""
            return None
        joined = "\n".join(data_lines)
        data_lines.clear()
        name, eid = ev_name, ev_id
        ev_name = ""
        ev_id = ""
        try:
            parsed = json.loads(joined)
            if isinstance(parsed, Mapping):
                return StreamEvent.from_dict(
                    parsed,
                    event_name=name,
                    event_id=eid,
                    raw_data=joined,
                )
        except json.JSONDecodeError:
            pass
        return StreamEvent(
            event=name or "message",
            id=eid or None,
            content=joined,
            raw_data=joined,
        )

    try:
        while True:
            raw_line = resp.readline()
            if not raw_line:
                break
            line = raw_line.decode("utf-8", errors="replace").rstrip("\r\n")
            if line == "":
                ev = dispatch()
                if ev is not None:
                    yield ev
                continue
            if line.startswith(":"):
                continue
            if line.startswith("event:"):
                ev_name = line[6:].strip()
            elif line.startswith("id:"):
                ev_id = line[3:].strip()
            elif line.startswith("data:"):
                val = line[5:]
                if val.startswith(" "):
                    val = val[1:]
                data_lines.append(val)
        ev = dispatch()
        if ev is not None:
            yield ev
    finally:
        try:
            resp.close()
        except Exception:
            pass


def _force_close_response(resp: Any) -> None:
    """Shutdown underlying socket (if accessible) and close response to unblock readers."""
    if resp is None:
        return
    try:
        fp = getattr(resp, "fp", None)
        raw = getattr(fp, "raw", None)
        sock = getattr(raw, "_sock", None)
        if sock is not None:
            try:
                sock.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass
    except Exception:
        pass
    try:
        resp.close()
    except Exception:
        pass


def _safe_queue_put(
    loop: asyncio.AbstractEventLoop,
    queue: asyncio.Queue[tuple[str, Any]],
    item: tuple[str, Any],
) -> None:
    try:
        loop.call_soon_threadsafe(queue.put_nowait, item)
    except RuntimeError:
        pass


async def _async_iter_sse(open_fn: Callable[[], Any]) -> AsyncGenerator[StreamEvent, None]:
    """Bridge a blocking SSE HTTP response into an AsyncIterator safely."""
    loop = asyncio.get_running_loop()
    queue: asyncio.Queue[tuple[str, Any]] = asyncio.Queue()
    stop = threading.Event()
    lock = threading.Lock()
    state: dict[str, Any] = {"resp": None}

    def worker() -> None:
        try:
            resp = open_fn()
            with lock:
                if stop.is_set():
                    _force_close_response(resp)
                    return
                state["resp"] = resp
            for ev in _iter_sse(resp):
                if stop.is_set():
                    break
                _safe_queue_put(loop, queue, ("event", ev))
        except Exception as exc:
            if not stop.is_set():
                _safe_queue_put(loop, queue, ("error", exc))
        finally:
            with lock:
                resp_to_close = state.get("resp")
                state["resp"] = None
            if resp_to_close is not None:
                try:
                    resp_to_close.close()
                except Exception:
                    pass
            _safe_queue_put(loop, queue, ("eof", None))

    thread = threading.Thread(target=worker, daemon=True)
    thread.start()
    try:
        while True:
            kind, payload = await queue.get()
            if kind == "event":
                yield payload
            elif kind == "error":
                raise payload
            else:
                break
    finally:
        stop.set()
        with lock:
            resp_to_close = state.get("resp")
            state["resp"] = None
        if resp_to_close is not None:
            _force_close_response(resp_to_close)


class ApexClient:
    """Zero-dependency synchronous client for Apex Control Plane REST & SSE APIs."""

    def __init__(
        self,
        base_url: str,
        *,
        api_key: Optional[str] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = 300.0,
        stream_timeout: Optional[float] = None,
        ssl_context: Optional[ssl.SSLContext] = None,
        opener: Optional[urllib.request.OpenerDirector] = None,
    ) -> None:
        self._base_url = base_url.strip().rstrip("/")
        self._api_key = _clean_opt(api_key)
        self._tenant_id = _clean_opt(tenant_id)
        self._end_user_id = _clean_opt(end_user_id)
        self._trace_id = _clean_opt(trace_id)
        self._timeout = timeout
        self._stream_timeout = stream_timeout
        if opener is not None:
            self._opener = opener
        elif ssl_context is not None:
            self._opener = urllib.request.build_opener(
                urllib.request.HTTPSHandler(context=ssl_context)
            )
        else:
            self._opener = urllib.request.build_opener()

    def __enter__(self) -> ApexClient:
        return self

    def __exit__(self, exc_type: Any, exc: Any, tb: Any) -> None:
        self.close()

    def close(self) -> None:
        """Close the client (no-op for stdlib urllib, provided for context manager ergonomics)."""
        return None

    @property
    def sandbox(self) -> Any:
        """Return a dedicated SandboxClient backed by this client's transport and credentials."""
        from .sandbox import SandboxClient

        return SandboxClient(client=self)

    def _resolve_timeout(
        self,
        *,
        timeout: Optional[float],
        options: Optional[CallOptions],
        streaming: bool = False,
    ) -> Optional[float]:
        if timeout is not None:
            return timeout
        if options is not None and options.timeout is not None:
            return options.timeout
        return self._stream_timeout if streaming else self._timeout

    def _build_headers(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        options: Optional[CallOptions] = None,
        extra: Optional[dict[str, str]] = None,
    ) -> dict[str, str]:
        headers: dict[str, str] = dict(extra) if extra else {}
        if self._api_key:
            headers["Authorization"] = f"Bearer {self._api_key}"

        resolved_tenant = (
            _clean_opt(tenant_id)
            or (_clean_opt(options.tenant_id) if options else None)
            or self._tenant_id
        )
        if resolved_tenant:
            headers["X-Tenant-Id"] = resolved_tenant

        resolved_end_user = (
            _clean_opt(end_user_id)
            or (_clean_opt(options.end_user_id) if options else None)
            or self._end_user_id
        )
        if resolved_end_user:
            headers["X-End-User-Id"] = resolved_end_user

        resolved_trace = (
            _clean_opt(trace_id)
            or (_clean_opt(options.trace_id) if options else None)
            or self._trace_id
        )
        if resolved_trace:
            headers["X-Trace-Id"] = resolved_trace

        return headers

    def _open_request(
        self,
        method: str,
        path: str,
        *,
        body: Any = None,
        extra_headers: Optional[dict[str, str]] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
        streaming: bool = False,
    ) -> Any:
        data: Optional[bytes] = None
        req_extra = dict(extra_headers) if extra_headers else {}
        if body is not None:
            if isinstance(body, (bytes, bytearray)):
                data = bytes(body)
            else:
                payload = _serialize_body(body)
                data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
                req_extra.setdefault("Content-Type", "application/json")

        headers = self._build_headers(
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            options=options,
            extra=req_extra,
        )
        req = urllib.request.Request(
            f"{self._base_url}{path}",
            data=data,
            headers=headers,
            method=method,
        )
        resolved_timeout = self._resolve_timeout(
            timeout=timeout, options=options, streaming=streaming
        )
        try:
            return self._opener.open(req, timeout=resolved_timeout)
        except urllib.error.HTTPError as err:
            raise _parse_http_error(err) from None

    def _request_json(
        self,
        method: str,
        path: str,
        *,
        body: Any = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> Any:
        with self._open_request(
            method,
            path,
            body=body,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        ) as resp:
            raw = resp.read(_MAX_JSON_BODY_BYTES)
        if not raw or not raw.strip():
            return {}
        return json.loads(raw.decode("utf-8"))

    # --- System ---

    def health(self, *, timeout: Optional[float] = None) -> HealthStatus:
        """Check control plane health via GET /healthz."""
        data = self._request_json("GET", "/healthz", timeout=timeout)
        return HealthStatus.from_dict(data if isinstance(data, Mapping) else {})

    def openapi_yaml(
        self,
        lang: Optional[str] = None,
        *,
        timeout: Optional[float] = None,
    ) -> str:
        """Download the public OpenAPI 3.1 JSON specification for Action JSON-RPC v1."""
        qs = _to_query_string({"lang": lang}) if lang else ""
        req = urllib.request.Request(
            f"{self._base_url}/rpc/v1/openapi.json{qs}",
            method="GET",
        )
        resolved_timeout = timeout if timeout is not None else self._timeout
        try:
            with self._opener.open(req, timeout=resolved_timeout) as resp:
                raw = resp.read(_MAX_SPEC_BODY_BYTES)
        except urllib.error.HTTPError as err:
            raise _parse_http_error(err) from None
        return raw.decode("utf-8")

    # --- Tasks ---

    def list_tasks(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[dict[str, Any]]:
        data = self.call_rpc(
            "agent.list",
            {},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        tasks = data.get("tasks") if isinstance(data, Mapping) else None
        return list(tasks) if isinstance(tasks, list) else []

    def get_task(
        self,
        name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        data = self.call_rpc(
            "agent.get",
            {"task": name},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return dict(data) if isinstance(data, Mapping) else {}

    def create_task(
        self,
        req: Union[CreateTaskRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        data = self.call_rpc(
            "agent.create",
            _serialize_body(req),
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return dict(data) if isinstance(data, Mapping) else {}

    def suspend_task(
        self,
        name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        data = self.call_rpc(
            "agent.suspend",
            {"task": name},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return dict(data) if isinstance(data, Mapping) else {}

    def resume_task(
        self,
        name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        data = self.call_rpc(
            "agent.resume",
            {"task": name},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return dict(data) if isinstance(data, Mapping) else {}

    def delete_task(
        self,
        name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> None:
        self.call_rpc(
            "agent.delete",
            {"task": name},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    # --- Execution & SSE Streaming ---

    def invoke_task(
        self,
        name: str,
        req: Union[InvokeRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> InvokeResult:
        payload = _serialize_body(req)
        payload["task"] = name
        data = self.call_rpc(
            "agent.invoke",
            payload,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return InvokeResult.from_dict(data if isinstance(data, Mapping) else {})

    def _open_stream_chat(
        self,
        name: str,
        req: Union[ChatRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> Any:
        payload = _serialize_body(req)
        payload["task"] = name
        return self._open_request(
            "POST",
            "/rpc/v1/agent.invokeStream",
            body=payload,
            extra_headers={"Accept": "text/event-stream"},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
            streaming=True,
        )

    def stream_chat(
        self,
        name: str,
        req: Union[ChatRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> Generator[StreamEvent, None, None]:
        resp = self._open_stream_chat(
            name,
            req,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return _iter_sse(resp)

    def _open_stream_run(
        self,
        run_id: str,
        after_seq: int = 0,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> Any:
        return self._open_request(
            "POST",
            "/rpc/v1/run.stream",
            body={"id": run_id, "after_seq": max(0, after_seq)},
            extra_headers={"Accept": "text/event-stream"},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
            streaming=True,
        )

    def stream_run(
        self,
        run_id: str,
        after_seq: int = 0,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> Generator[StreamEvent, None, None]:
        resp = self._open_stream_run(
            run_id,
            after_seq=after_seq,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return _iter_sse(resp)

    def cancel_run(
        self,
        run_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> AgentRun:
        data = self.call_rpc(
            "run.cancel",
            {"id": run_id},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return AgentRun.from_dict(data if isinstance(data, Mapping) else {})

    # --- Sessions & Transcripts ---

    def list_task_sessions(
        self,
        task_name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[TaskSessionSummary]:
        data = self.call_rpc(
            "session.listByAgent",
            {"task": task_name},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        raw = data.get("sessions") if isinstance(data, Mapping) else None
        if not isinstance(raw, list):
            return []
        return [TaskSessionSummary.from_dict(item) for item in raw if isinstance(item, Mapping)]

    def create_task_session(
        self,
        task_name: str,
        session_id: Optional[str] = None,
        title: Optional[str] = None,
        *,
        memory_ids: Optional[Sequence[str]] = None,
        env_profile_ids: Optional[Sequence[str]] = None,
        extra_env: Optional[Mapping[str, str]] = None,
        system_prompt: Optional[str] = None,
        system_prompt_mode: Optional[str] = None,
        collab_enabled: Optional[bool] = None,
        collab_allowed_agents: Optional[Sequence[str]] = None,
        max_steps: Optional[int] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> TaskSessionSummary:
        payload: dict[str, Any] = {"task": task_name}
        if session_id is not None:
            payload["session_id"] = session_id
        if title is not None:
            payload["title"] = title
        if memory_ids is not None:
            payload["memory_ids"] = list(memory_ids)
        if env_profile_ids is not None:
            payload["env_profile_ids"] = list(env_profile_ids)
        if extra_env is not None:
            payload["extra_env"] = dict(extra_env)
        if system_prompt is not None:
            payload["system_prompt"] = system_prompt
        if system_prompt_mode is not None:
            payload["system_prompt_mode"] = system_prompt_mode
        if collab_enabled is not None:
            payload["collab_enabled"] = collab_enabled
        if collab_allowed_agents is not None:
            payload["collab_allowed_agents"] = list(collab_allowed_agents)
        if max_steps is not None:
            payload["max_steps"] = max_steps
        data = self.call_rpc(
            "session.create",
            payload,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return TaskSessionSummary.from_dict(data if isinstance(data, Mapping) else {})

    def list_memories(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[dict[str, Any]]:
        data = self.call_rpc("memory.list", {}, tenant_id=tenant_id, end_user_id=end_user_id, timeout=timeout, options=options)
        raw = data.get("memories") if isinstance(data, Mapping) else None
        return [dict(item) for item in raw if isinstance(item, Mapping)] if isinstance(raw, list) else []

    def upsert_memory(
        self,
        payload: Mapping[str, Any],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        data = self.call_rpc("memory.save", dict(payload), tenant_id=tenant_id, end_user_id=end_user_id, timeout=timeout, options=options)
        return dict(data) if isinstance(data, Mapping) else {}

    def start_dream_job(
        self,
        payload: Mapping[str, Any],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        data = self.call_rpc("memory.dream", dict(payload), tenant_id=tenant_id, end_user_id=end_user_id, timeout=timeout, options=options)
        return dict(data) if isinstance(data, Mapping) else {}

    def get_dream_job(
        self,
        job_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        data = self.call_rpc("memory.getDreamJob", {"id": job_id}, tenant_id=tenant_id, end_user_id=end_user_id, timeout=timeout, options=options)
        return dict(data) if isinstance(data, Mapping) else {}

    def call_rpc(
        self,
        method: str,
        params: Optional[Mapping[str, Any]] = None,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> Any:
        clean = method.strip().lstrip("/")
        env = self._request_json(
            "POST",
            f"/rpc/v1/{clean}",
            body=dict(params) if params is not None else {},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        if isinstance(env, Mapping):
            if env.get("ok") is False and isinstance(env.get("error"), Mapping):
                err = env["error"]
                raise ApexError(400, f"{err.get('code', 'rpc_error')}: {err.get('message', 'RPC failed')}")
            return env.get("data")
        return env

    def delete_task_session(
        self,
        task_name: str,
        session_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> None:
        self.call_rpc(
            "session.delete",
            {"task": task_name, "session_id": session_id},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    def get_task_messages(
        self,
        task_name: str,
        session_id: str = "default",
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> MessagesResponse:
        data = self.call_rpc(
            "session.messages",
            {"task": task_name, "session_id": session_id.strip() if session_id else "default"},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return MessagesResponse.from_dict(data if isinstance(data, Mapping) else {})

    def clear_task_messages(
        self,
        task_name: str,
        session_id: str = "default",
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> None:
        self.call_rpc(
            "session.clearMessages",
            {"task": task_name, "session_id": session_id.strip() if session_id else "default"},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    # --- Runs, Observability & Lifecycle ---

    def list_runs(
        self,
        query: Optional[Union[ListRunsQuery, Mapping[str, Any]]] = None,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> RunListResult:
        raw_q = query.to_params() if hasattr(query, "to_params") else (dict(query) if isinstance(query, Mapping) else {})
        data = self.call_rpc(
            "run.list",
            raw_q,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return RunListResult.from_dict(data if isinstance(data, Mapping) else {})

    def get_run(
        self,
        run_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> AgentRun:
        data = self.call_rpc(
            "run.get",
            {"id": run_id},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return AgentRun.from_dict(data if isinstance(data, Mapping) else {})

    def get_run_stats(
        self,
        query: Optional[Union[RunStatsQuery, Mapping[str, Any]]] = None,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> RunStats:
        raw_q = query.to_params() if hasattr(query, "to_params") else (dict(query) if isinstance(query, Mapping) else {})
        data = self.call_rpc(
            "run.stats",
            raw_q,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return RunStats.from_dict(data if isinstance(data, Mapping) else {})

    def get_run_trace(
        self,
        run_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        data = self.call_rpc(
            "run.trace",
            {"id": run_id},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return dict(data) if isinstance(data, Mapping) else {}

    def get_lifecycle(
        self,
        query: Optional[Union[LifecycleQuery, Mapping[str, Any]]] = None,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> LifecycleReport:
        raw_q = query.to_params() if hasattr(query, "to_params") else (dict(query) if isinstance(query, Mapping) else {})
        data = self.call_rpc(
            "run.lifecycle",
            raw_q,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return LifecycleReport.from_dict(data if isinstance(data, Mapping) else {})

    def list_sessions(
        self,
        query: Optional[Union[GlobalSessionsQuery, Mapping[str, Any]]] = None,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[GlobalSessionSummary]:
        raw_q = query.to_params() if hasattr(query, "to_params") else (dict(query) if isinstance(query, Mapping) else {})
        data = self.call_rpc(
            "session.list",
            raw_q,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        raw = data.get("sessions") if isinstance(data, Mapping) else None
        if not isinstance(raw, list):
            return []
        return [GlobalSessionSummary.from_dict(item) for item in raw if isinstance(item, Mapping)]

    # --- Artifacts ---

    def list_artifacts(
        self,
        task: Optional[str] = None,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[ArtifactInfo]:
        data = self.call_rpc(
            "artifact.list",
            {"task": task} if task else {},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        raw = data.get("artifacts") if isinstance(data, Mapping) else None
        if not isinstance(raw, list):
            return []
        return [ArtifactInfo.from_dict(item) for item in raw if isinstance(item, Mapping)]

    def upload_file(
        self,
        filename: str,
        data: bytes,
        *,
        task: Optional[str] = None,
        content_type: Optional[str] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> ArtifactInfo:
        boundary = f"----ApexSDK{uuid.uuid4().hex}"
        safe_name = (filename or "file").replace('"', "_")
        guessed_ct = content_type or mimetypes.guess_type(safe_name)[0] or "application/octet-stream"
        parts: list[bytes] = []
        if task:
            parts.append(
                f'--{boundary}\r\nContent-Disposition: form-data; name="task"\r\n\r\n{task}\r\n'.encode("utf-8")
            )
        parts.append(
            f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="{safe_name}"\r\nContent-Type: {guessed_ct}\r\n\r\n'.encode("utf-8")
            + data
            + b"\r\n"
        )
        parts.append(f"--{boundary}--\r\n".encode("utf-8"))
        body = b"".join(parts)
        with self._open_request(
            "POST",
            "/rpc/v1/files/upload",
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
        return ArtifactInfo.from_dict(parsed if isinstance(parsed, Mapping) else {})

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
        qs = _to_query_string({"key": key})
        with self._open_request(
            "GET",
            f"/rpc/v1/files/artifacts/download{qs}",
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        ) as resp:
            content = resp.read()
            headers = resp.headers
            content_type = (
                headers.get("Content-Type", "application/octet-stream")
                if headers is not None
                else "application/octet-stream"
            )
            filename = headers.get_filename() if headers is not None else None
        return ArtifactDownload(
            data=content,
            content_type=content_type,
            filename=filename or "",
        )

    # --- Teams ---

    def list_teams(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[dict[str, Any]]:
        data = self.call_rpc(
            "team.list",
            {},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        teams = data.get("teams") if isinstance(data, Mapping) else None
        return list(teams) if isinstance(teams, list) else []

    def run_team(
        self,
        team_id: str,
        req: Union[RunTeamRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> RunTeamResult:
        payload = _serialize_body(req)
        payload["team_id"] = team_id
        data = self.call_rpc(
            "team.run",
            payload,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return RunTeamResult.from_dict(data if isinstance(data, Mapping) else {})

    # --- Webhooks ---

    def list_webhooks(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[Webhook]:
        data = self.call_rpc(
            "webhook.list",
            {},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        raw = data.get("webhooks") if isinstance(data, Mapping) else None
        if not isinstance(raw, list):
            return []
        return [Webhook.from_dict(item) for item in raw if isinstance(item, Mapping)]

    def upsert_webhook(
        self,
        req: Union[UpsertWebhookRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> Webhook:
        data = self.call_rpc(
            "webhook.upsert",
            _serialize_body(req),
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return Webhook.from_dict(data if isinstance(data, Mapping) else {})

    def delete_webhook(
        self,
        webhook_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> None:
        self.call_rpc(
            "webhook.delete",
            {"id": webhook_id},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    # --- Tool Approvals (HITL) ---

    def list_approvals(
        self,
        *,
        status: Optional[str] = None,
        run_id: Optional[str] = None,
        limit: Optional[int] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[ToolApproval]:
        params: dict[str, Any] = {}
        if status:
            params["status"] = status
        if run_id:
            params["run_id"] = run_id
        if limit is not None:
            params["limit"] = limit
        data = self.call_rpc(
            "approval.list",
            params,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        raw = data.get("approvals") if isinstance(data, Mapping) else None
        if not isinstance(raw, list):
            return []
        return [ToolApproval.from_dict(item) for item in raw if isinstance(item, Mapping)]

    def decide_approval(
        self,
        approval_id: str,
        approved: bool,
        reason: str = "",
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> ToolApproval:
        data = self.call_rpc(
            "approval.decide",
            {"id": approval_id, "approved": approved, "reason": reason},
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )
        return ToolApproval.from_dict(data if isinstance(data, Mapping) else {})


class AsyncApexClient:
    """Zero-dependency asyncio client for Apex Control Plane REST & SSE APIs."""

    def __init__(
        self,
        base_url: str,
        *,
        api_key: Optional[str] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = 300.0,
        stream_timeout: Optional[float] = None,
        ssl_context: Optional[ssl.SSLContext] = None,
        opener: Optional[urllib.request.OpenerDirector] = None,
    ) -> None:
        self._sync = ApexClient(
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

    async def __aenter__(self) -> AsyncApexClient:
        return self

    async def __aexit__(self, exc_type: Any, exc: Any, tb: Any) -> None:
        await self.aclose()

    async def aclose(self) -> None:
        self._sync.close()

    @property
    def sandbox(self) -> Any:
        """Return a dedicated AsyncSandboxClient backed by this client's transport and credentials."""
        from .sandbox import AsyncSandboxClient

        return AsyncSandboxClient(client=self)

    # --- System ---

    async def health(self, *, timeout: Optional[float] = None) -> HealthStatus:
        return await asyncio.to_thread(self._sync.health, timeout=timeout)

    async def openapi_yaml(
        self,
        lang: Optional[str] = None,
        *,
        timeout: Optional[float] = None,
    ) -> str:
        return await asyncio.to_thread(self._sync.openapi_yaml, lang, timeout=timeout)

    # --- Tasks ---

    async def list_tasks(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[dict[str, Any]]:
        return await asyncio.to_thread(
            self._sync.list_tasks,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def get_task(
        self,
        name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        return await asyncio.to_thread(
            self._sync.get_task,
            name,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def create_task(
        self,
        req: Union[CreateTaskRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        return await asyncio.to_thread(
            self._sync.create_task,
            req,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def suspend_task(
        self,
        name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        return await asyncio.to_thread(
            self._sync.suspend_task,
            name,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def resume_task(
        self,
        name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        return await asyncio.to_thread(
            self._sync.resume_task,
            name,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def delete_task(
        self,
        name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> None:
        await asyncio.to_thread(
            self._sync.delete_task,
            name,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    # --- Execution & SSE Streaming ---

    async def invoke_task(
        self,
        name: str,
        req: Union[InvokeRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> InvokeResult:
        return await asyncio.to_thread(
            self._sync.invoke_task,
            name,
            req,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    def stream_chat(
        self,
        name: str,
        req: Union[ChatRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> AsyncGenerator[StreamEvent, None]:
        return _async_iter_sse(
            lambda: self._sync._open_stream_chat(
                name,
                req,
                tenant_id=tenant_id,
                end_user_id=end_user_id,
                trace_id=trace_id,
                timeout=timeout,
                options=options,
            )
        )

    def stream_run(
        self,
        run_id: str,
        after_seq: int = 0,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> AsyncGenerator[StreamEvent, None]:
        return _async_iter_sse(
            lambda: self._sync._open_stream_run(
                run_id,
                after_seq=after_seq,
                tenant_id=tenant_id,
                end_user_id=end_user_id,
                trace_id=trace_id,
                timeout=timeout,
                options=options,
            )
        )

    async def cancel_run(
        self,
        run_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> AgentRun:
        return await asyncio.to_thread(
            self._sync.cancel_run,
            run_id,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    # --- Sessions & Transcripts ---

    async def list_task_sessions(
        self,
        task_name: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[TaskSessionSummary]:
        return await asyncio.to_thread(
            self._sync.list_task_sessions,
            task_name,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def create_task_session(
        self,
        task_name: str,
        session_id: Optional[str] = None,
        title: Optional[str] = None,
        *,
        memory_ids: Optional[Sequence[str]] = None,
        env_profile_ids: Optional[Sequence[str]] = None,
        extra_env: Optional[Mapping[str, str]] = None,
        system_prompt: Optional[str] = None,
        system_prompt_mode: Optional[str] = None,
        collab_enabled: Optional[bool] = None,
        collab_allowed_agents: Optional[Sequence[str]] = None,
        max_steps: Optional[int] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> TaskSessionSummary:
        return await asyncio.to_thread(
            self._sync.create_task_session,
            task_name,
            session_id,
            title,
            memory_ids=memory_ids,
            env_profile_ids=env_profile_ids,
            extra_env=extra_env,
            system_prompt=system_prompt,
            system_prompt_mode=system_prompt_mode,
            collab_enabled=collab_enabled,
            collab_allowed_agents=collab_allowed_agents,
            max_steps=max_steps,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def list_memories(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[dict[str, Any]]:
        return await asyncio.to_thread(
            self._sync.list_memories,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            timeout=timeout,
            options=options,
        )

    async def upsert_memory(
        self,
        payload: Mapping[str, Any],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        return await asyncio.to_thread(
            self._sync.upsert_memory,
            payload,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            timeout=timeout,
            options=options,
        )

    async def start_dream_job(
        self,
        payload: Mapping[str, Any],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        return await asyncio.to_thread(
            self._sync.start_dream_job,
            payload,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            timeout=timeout,
            options=options,
        )

    async def get_dream_job(
        self,
        job_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        return await asyncio.to_thread(
            self._sync.get_dream_job,
            job_id,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            timeout=timeout,
            options=options,
        )

    async def call_rpc(
        self,
        method: str,
        params: Optional[Mapping[str, Any]] = None,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> Any:
        return await asyncio.to_thread(
            self._sync.call_rpc,
            method,
            params,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def delete_task_session(
        self,
        task_name: str,
        session_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> None:
        await asyncio.to_thread(
            self._sync.delete_task_session,
            task_name,
            session_id,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def get_task_messages(
        self,
        task_name: str,
        session_id: str = "default",
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> MessagesResponse:
        return await asyncio.to_thread(
            self._sync.get_task_messages,
            task_name,
            session_id,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def clear_task_messages(
        self,
        task_name: str,
        session_id: str = "default",
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> None:
        await asyncio.to_thread(
            self._sync.clear_task_messages,
            task_name,
            session_id,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    # --- Runs, Observability & Lifecycle ---

    async def list_runs(
        self,
        query: Optional[Union[ListRunsQuery, Mapping[str, Any]]] = None,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> RunListResult:
        return await asyncio.to_thread(
            self._sync.list_runs,
            query,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def get_run(
        self,
        run_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> AgentRun:
        return await asyncio.to_thread(
            self._sync.get_run,
            run_id,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def get_run_stats(
        self,
        query: Optional[Union[RunStatsQuery, Mapping[str, Any]]] = None,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> RunStats:
        return await asyncio.to_thread(
            self._sync.get_run_stats,
            query,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def get_run_trace(
        self,
        run_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> dict[str, Any]:
        return await asyncio.to_thread(
            self._sync.get_run_trace,
            run_id,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def get_lifecycle(
        self,
        query: Optional[Union[LifecycleQuery, Mapping[str, Any]]] = None,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> LifecycleReport:
        return await asyncio.to_thread(
            self._sync.get_lifecycle,
            query,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def list_sessions(
        self,
        query: Optional[Union[GlobalSessionsQuery, Mapping[str, Any]]] = None,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[GlobalSessionSummary]:
        return await asyncio.to_thread(
            self._sync.list_sessions,
            query,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    # --- Artifacts ---

    async def list_artifacts(
        self,
        task: Optional[str] = None,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[ArtifactInfo]:
        return await asyncio.to_thread(
            self._sync.list_artifacts,
            task,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def upload_file(
        self,
        filename: str,
        data: bytes,
        *,
        task: Optional[str] = None,
        content_type: Optional[str] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> ArtifactInfo:
        return await asyncio.to_thread(
            self._sync.upload_file,
            filename,
            data,
            task=task,
            content_type=content_type,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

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
        return await asyncio.to_thread(
            self._sync.download_artifact,
            key,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    # --- Teams ---

    async def list_teams(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[dict[str, Any]]:
        return await asyncio.to_thread(
            self._sync.list_teams,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def run_team(
        self,
        team_id: str,
        req: Union[RunTeamRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> RunTeamResult:
        return await asyncio.to_thread(
            self._sync.run_team,
            team_id,
            req,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    # --- Webhooks ---

    async def list_webhooks(
        self,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[Webhook]:
        return await asyncio.to_thread(
            self._sync.list_webhooks,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def upsert_webhook(
        self,
        req: Union[UpsertWebhookRequest, Mapping[str, Any]],
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> Webhook:
        return await asyncio.to_thread(
            self._sync.upsert_webhook,
            req,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def delete_webhook(
        self,
        webhook_id: str,
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> None:
        await asyncio.to_thread(
            self._sync.delete_webhook,
            webhook_id,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    # --- Tool Approvals (HITL) ---

    async def list_approvals(
        self,
        *,
        status: Optional[str] = None,
        run_id: Optional[str] = None,
        limit: Optional[int] = None,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> list[ToolApproval]:
        return await asyncio.to_thread(
            self._sync.list_approvals,
            status=status,
            run_id=run_id,
            limit=limit,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )

    async def decide_approval(
        self,
        approval_id: str,
        approved: bool,
        reason: str = "",
        *,
        tenant_id: Optional[str] = None,
        end_user_id: Optional[str] = None,
        trace_id: Optional[str] = None,
        timeout: Optional[float] = None,
        options: Optional[CallOptions] = None,
    ) -> ToolApproval:
        return await asyncio.to_thread(
            self._sync.decide_approval,
            approval_id,
            approved,
            reason,
            tenant_id=tenant_id,
            end_user_id=end_user_id,
            trace_id=trace_id,
            timeout=timeout,
            options=options,
        )


def verify_webhook_signature(
    secret: str,
    timestamp: str,
    raw_body: Union[str, bytes, bytearray, memoryview],
    signature_header: str,
) -> bool:
    """Validate the X-Apex-Signature-256 header using constant-time HMAC-SHA256."""
    if not secret or not signature_header:
        return False
    body_bytes = raw_body.encode("utf-8") if isinstance(raw_body, str) else bytes(raw_body)
    mac = hmac.new(secret.encode("utf-8"), digestmod=hashlib.sha256)
    mac.update(f"{timestamp}.".encode("utf-8"))
    mac.update(body_bytes)
    expected = f"sha256={mac.hexdigest()}"
    return hmac.compare_digest(expected, signature_header.strip())
