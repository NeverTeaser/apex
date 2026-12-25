"""Unit tests for the zero-dependency Apex Python SDK (sync & async)."""

from __future__ import annotations

import asyncio
import hashlib
import hmac
import http.server
import inspect
import json
import threading
import time
import unittest
import urllib.parse
from typing import Any

from apex_sdk import (
    ApexClient,
    ApexError,
    AsyncApexClient,
    CallOptions,
    ChatRequest,
    CreateTaskRequest,
    GlobalSessionsQuery,
    InvokeRequest,
    LifecycleQuery,
    ListRunsQuery,
    MCPBinding,
    RunStatsQuery,
    RunTeamRequest,
    UpsertWebhookRequest,
    verify_webhook_signature,
)


class _MockApexState:
    def __init__(self) -> None:
        self.last_headers: dict[str, str] = {}
        self.last_method: str = ""
        self.last_path: str = ""
        self.last_query: dict[str, list[str]] = {}
        self.last_body: Any = None
        self.slow_stream_stopped = threading.Event()


def _make_handler(state: _MockApexState) -> type[http.server.BaseHTTPRequestHandler]:
    class Handler(http.server.BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, format: str, *args: Any) -> None:  # noqa: A002
            return None

        def _capture(self) -> tuple[str, dict[str, list[str]], Any]:
            parsed = urllib.parse.urlsplit(self.path)
            query = urllib.parse.parse_qs(parsed.query)
            length = int(self.headers.get("Content-Length") or 0)
            raw_body = self.rfile.read(length) if length > 0 else b""
            body: Any = None
            if raw_body:
                try:
                    body = json.loads(raw_body.decode("utf-8"))
                except json.JSONDecodeError:
                    body = raw_body.decode("utf-8", errors="replace")

            state.last_method = self.command
            state.last_path = parsed.path
            state.last_query = query
            state.last_body = body
            state.last_headers = {k.lower(): v for k, v in self.headers.items()}
            return parsed.path, query, body

        def _send_json(
            self,
            status: int,
            payload: Any,
            extra_headers: dict[str, str] | None = None,
        ) -> None:
            raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            if extra_headers:
                for k, v in extra_headers.items():
                    self.send_header(k, v)
            self.end_headers()
            self.wfile.write(raw)

        def _send_chunk(self, data: bytes) -> None:
            self.wfile.write(f"{len(data):x}\r\n".encode("ascii") + data + b"\r\n")
            self.wfile.flush()

        def _send_rpc(self, data: Any, status: int = 200) -> None:
            self._send_json(status, {"ok": True, "data": data})

        def do_GET(self) -> None:
            path, query, _ = self._capture()

            if path == "/healthz":
                self._send_json(200, {"status": "ok", "time": "2026-12-12T12:00:00Z"})
                return

            if path == "/rpc/v1/openapi.json":
                lang = query.get("lang", [""])[0]
                title = "Apex Action JSON-RPC v1 接口文档" if lang == "zh" else "Apex Action JSON-RPC v1"
                self._send_json(200, {"openapi": "3.1.0", "info": {"title": title}})
                return

            if path == "/rpc/v1/files/artifacts/download":
                key = query.get("key", [""])[0]
                if key == "missing":
                    self._send_json(404, {"error": "artifact not found"}, {"X-Request-ID": "req-art-404"})
                    return
                if key == "utf8":
                    raw = "中文内容".encode("utf-8")
                    self.send_response(200)
                    self.send_header("Content-Type", "text/plain; charset=utf-8")
                    self.send_header(
                        "Content-Disposition",
                        "attachment; filename*=UTF-8''%E6%8A%A5%E5%91%8A.txt",
                    )
                    self.send_header("Content-Length", str(len(raw)))
                    self.end_headers()
                    self.wfile.write(raw)
                    return
                raw = b"# Report"
                self.send_response(200)
                self.send_header("Content-Type", "text/markdown")
                self.send_header("Content-Disposition", 'attachment; filename="report.md"')
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)
                return

            self._send_json(404, {"error": f"not found: {path}"})

        def do_POST(self) -> None:
            path, _, body = self._capture()
            body = body if isinstance(body, dict) else {}

            if path == "/rpc/v1/agent.list":
                self._send_rpc({"tasks": [{"metadata": {"name": "coder"}}]})
                return

            if path == "/rpc/v1/agent.get":
                task = body.get("task", "")
                if task == "coder":
                    self._send_rpc({"metadata": {"name": "coder"}, "status": {"phase": "Running"}})
                    return
                if task == "missing":
                    self._send_json(
                        404,
                        {"ok": False, "error": {"code": "not_found", "message": "task not found"}},
                        {"X-Request-ID": "req-err-404", "X-Trace-Id": "trc-err-404"},
                    )
                    return
                if task == "plain-error":
                    raw = b"upstream unavailable"
                    self.send_response(503)
                    self.send_header("Content-Type", "text/plain")
                    self.send_header("Content-Length", str(len(raw)))
                    self.end_headers()
                    self.wfile.write(raw)
                    return
                self._send_json(404, {"ok": False, "error": {"code": "not_found", "message": f"unknown task: {task}"}})
                return

            if path == "/rpc/v1/agent.create":
                self._send_rpc({"metadata": {"name": body["name"]}, "spec": body})
                return

            if path == "/rpc/v1/agent.suspend":
                self._send_rpc({"status": {"phase": "Suspended"}})
                return

            if path == "/rpc/v1/agent.resume":
                self._send_rpc({"status": {"phase": "Running"}})
                return

            if path in ("/rpc/v1/agent.delete", "/rpc/v1/session.delete", "/rpc/v1/session.clearMessages", "/rpc/v1/webhook.delete"):
                self._send_rpc({"deleted": True})
                return

            if path == "/rpc/v1/agent.invoke":
                if body.get("async") is True:
                    self._send_rpc(
                        {
                            "task": "coder",
                            "atespace": "team-a",
                            "req_id": "req-async-1",
                            "run_id": "req-async-1",
                            "status": "running",
                            "runner": "builtin-react",
                            "session_id": body.get("session_id", "default"),
                            "content": "",
                            "steps": [],
                            "artifacts": [],
                            "duration_ms": 0,
                            "callback_url": body.get("callback_url"),
                        },
                        status=200,
                    )
                    return
                self._send_rpc(
                    {
                        "task": "coder",
                        "atespace": "team-a",
                        "req_id": "req-py-1",
                        "run_id": "req-py-1",
                        "trace_id": state.last_headers.get("x-trace-id"),
                        "status": "completed",
                        "runner": "builtin-react",
                        "session_id": body.get("session_id", "default"),
                        "end_user_id": state.last_headers.get("x-end-user-id"),
                        "content": "ok",
                        "steps": [{"kind": "tool_call", "tool": "read", "input": "README.md"}],
                        "artifacts": [
                            {"key": "team-a/coder/out.md", "filename": "out.md", "size": 42}
                        ],
                        "duration_ms": 115,
                        "input_tokens": 50,
                        "output_tokens": 25,
                        "estimated_cost": 0.001,
                        "cost_currency": "USD",
                    }
                )
                return

            if path == "/rpc/v1/agent.invokeStream":
                if body.get("task") == "missing":
                    self._send_json(404, {"ok": False, "error": {"code": "not_found", "message": "agent missing"}}, {"X-Request-ID": "req-sse-404"})
                    return
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream; charset=utf-8")
                self.send_header("Transfer-Encoding", "chunked")
                self.end_headers()
                self._send_chunk(b": ping\n\n")
                self._send_chunk(
                    b'event: run_started\ndata: {"run_id":"req-py-2","session_id":"s1","end_user_id":"alice"}\n\n'
                )
                self._send_chunk(b'event: delta\ndata: {"type":"delta","content":"hi "}\n\n')
                self._send_chunk(
                    b'event: artifact\ndata: {"type":"artifact","artifact":{"key":"k1","filename":"a.txt"}}\n\n'
                )
                self._send_chunk(b"event: note\ndata: plain text\ndata: line 2\n\n")
                self._send_chunk(b'event: done\ndata: {"type":"done","run_id":"req-py-2"}')
                self.wfile.write(b"0\r\n\r\n")
                self.wfile.flush()
                return

            if path == "/rpc/v1/run.stream":
                run_id = body.get("id", "")
                if run_id == "slow-run":
                    self.send_response(200)
                    self.send_header("Content-Type", "text/event-stream; charset=utf-8")
                    self.send_header("Transfer-Encoding", "chunked")
                    self.end_headers()
                    try:
                        for i in range(50):
                            self._send_chunk(
                                f'id: {i}\nevent: delta\ndata: {{"type":"delta","content":"chunk-{i}"}}\n\n'.encode("utf-8")
                            )
                            time.sleep(0.05)
                        self.wfile.write(b"0\r\n\r\n")
                        self.wfile.flush()
                    except (BrokenPipeError, ConnectionResetError, OSError):
                        state.slow_stream_stopped.set()
                    return
                after_seq = int(body.get("after_seq", 0))
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream; charset=utf-8")
                self.send_header("Transfer-Encoding", "chunked")
                self.end_headers()
                if after_seq < 2:
                    self._send_chunk(
                        b'id: 2\nevent: delta\ndata: {"type":"delta","content":"resumed ","meta":{"seq":2}}\n\n'
                    )
                self._send_chunk(
                    b'id: 3\nevent: done\ndata: {"type":"done","run_id":"run-2","meta":{"seq":3}}\n\n'
                )
                self.wfile.write(b"0\r\n\r\n")
                self.wfile.flush()
                return

            if path == "/rpc/v1/session.listByAgent":
                self._send_rpc(
                    {
                        "sessions": [
                            {
                                "session_id": "s1",
                                "end_user_id": "alice",
                                "message_count": 4,
                                "last_message": "done",
                                "last_updated_at": "2026-12-12T12:00:00Z",
                            }
                        ]
                    }
                )
                return

            if path == "/rpc/v1/session.create":
                self._send_rpc({"session_id": body.get("session_id") or "auto-sid", "message_count": 0})
                return

            if path == "/rpc/v1/approval.list":
                self._send_rpc(
                    {
                        "approvals": [
                            {
                                "id": "apr-py-1",
                                "run_id": "req-py-1",
                                "atespace": "team-a",
                                "task_name": "coder",
                                "tool_name": "run_shell",
                                "status": "pending",
                                "created_at": "2026-12-16T00:00:00Z",
                                "expires_at": "2026-12-16T00:10:00Z",
                            }
                        ]
                    }
                )
                return

            if path == "/rpc/v1/approval.decide":
                self._send_rpc(
                    {
                        "id": body.get("id", "apr-py-1"),
                        "run_id": "req-py-1",
                        "atespace": "team-a",
                        "task_name": "coder",
                        "tool_name": "run_shell",
                        "status": "approved" if body.get("approved") else "rejected",
                        "decision_reason": body.get("reason", ""),
                        "created_at": "2026-12-16T00:00:00Z",
                        "expires_at": "2026-12-16T00:10:00Z",
                    }
                )
                return

            if path == "/rpc/v1/session.messages":
                self._send_rpc(
                    {
                        "session_id": body.get("session_id", "default"),
                        "end_user_id": "alice",
                        "messages": [
                            {
                                "role": "assistant",
                                "run_id": "run-1",
                                "content": "hello",
                                "steps": [{"kind": "tool_result", "tool": "bash", "exit_code": 0}],
                                "artifacts": None,
                            }
                        ],
                        "active_run": None,
                    }
                )
                return

            if path == "/rpc/v1/session.list":
                self._send_rpc(
                    {
                        "sessions": [
                            {
                                "atespace": "team-a",
                                "task_name": "coder",
                                "session_id": "s1",
                                "end_user_id": "alice",
                                "message_count": 2,
                                "run_count": 1,
                                "last_duration_ms": 100,
                                "total_duration_ms": 100,
                                "avg_duration_ms": 100,
                                "avg_first_token_ms": 40,
                                "running": False,
                                "total_tokens": 300,
                                "estimated_cost": 0.005,
                                "cost_currency": "CNY",
                                "last_updated_at": "2026-12-12T12:00:00Z",
                            }
                        ]
                    }
                )
                return

            if path == "/rpc/v1/run.list":
                self._send_rpc(
                    {
                        "runs": [
                            {
                                "id": "run-1",
                                "atespace": "team-a",
                                "task_name": "coder",
                                "prompt": "hi",
                                "status": "completed",
                                "created_at": "2026-12-12T12:00:00Z",
                                "duration_ms": 120,
                                "steps": [{"kind": "thinking", "content": "ok"}],
                                "artifacts": [],
                                "unknown_future_field": "ignored",
                            }
                        ],
                        "total": 1,
                        "limit": 20,
                        "offset": 0,
                    }
                )
                return

            if path == "/rpc/v1/run.get":
                self._send_rpc(
                    {
                        "id": "run-1",
                        "atespace": "team-a",
                        "task_name": "coder",
                        "prompt": "hi",
                        "status": "completed",
                        "created_at": "2026-12-12T12:00:00Z",
                    }
                )
                return

            if path == "/rpc/v1/run.trace":
                self._send_rpc({"root": {"id": "run-1"}, "spans": []})
                return

            if path == "/rpc/v1/run.stats":
                self._send_rpc(
                    {
                        "atespace": "team-a",
                        "task_name": "coder",
                        "end_user_id": body.get("end_user_id", ""),
                        "range": body.get("range", "7d"),
                        "total_runs": 5,
                        "completed_runs": 4,
                        "failed_runs": 1,
                        "canceled_runs": 0,
                        "running_runs": 0,
                        "success_rate": 0.8,
                        "avg_duration_ms": 200,
                        "p50_duration_ms": 180,
                        "p95_duration_ms": 350,
                        "avg_first_token_ms": 45,
                        "input_tokens": 1000,
                        "output_tokens": 200,
                        "total_tokens": 1200,
                        "estimated_cost": 0.025,
                        "cost_currency": "CNY",
                        "by_end_user": [
                            {
                                "end_user_id": "alice",
                                "total_runs": 5,
                                "completed_runs": 4,
                                "failed_runs": 1,
                                "avg_duration_ms": 200,
                                "input_tokens": 1000,
                                "output_tokens": 200,
                                "estimated_cost": 0.025,
                                "cost_currency": "CNY",
                            }
                        ],
                    }
                )
                return

            if path == "/rpc/v1/run.lifecycle":
                self._send_rpc(
                    {
                        "starts": 2,
                        "ready": 2,
                        "failed": 0,
                        "avg_ready_ms": 1400,
                        "sessions": 4,
                        "historical": 1,
                        "total": 2,
                        "events": [
                            {
                                "id": 10,
                                "task_name": "coder",
                                "kind": "agent_start",
                                "source": "api",
                                "started_at": "2026-12-12T12:00:00Z",
                                "status": "ready",
                                "duration_ms": 1350,
                            }
                        ],
                    }
                )
                return

            if path == "/rpc/v1/run.cancel":
                self._send_rpc(
                    {
                        "id": "run-1",
                        "atespace": "team-a",
                        "task_name": "coder",
                        "prompt": "hi",
                        "status": "canceled",
                        "created_at": "2026-12-12T12:00:00Z",
                    }
                )
                return

            if path == "/rpc/v1/artifact.list":
                self._send_rpc(
                    {
                        "artifacts": [
                            {
                                "key": "team-a/coder/report.md",
                                "task": "coder",
                                "atespace": "team-a",
                                "filename": "report.md",
                                "size": 8,
                                "content_type": "text/markdown",
                            }
                        ]
                    }
                )
                return

            if path == "/rpc/v1/team.list":
                self._send_rpc({"teams": [{"id": "squad-1", "name": "Core Squad"}]})
                return

            if path == "/rpc/v1/team.run":
                self._send_rpc(
                    {
                        "team": {"id": "squad-1", "name": "Core Squad"},
                        "result": {
                            "task": "leader",
                            "atespace": "team-a",
                            "req_id": "req-team-1",
                            "run_id": "req-team-1",
                            "status": "completed",
                            "runner": "builtin-react",
                            "session_id": "team_squad-1",
                            "content": "team summary",
                            "steps": [],
                            "artifacts": [],
                            "duration_ms": 500,
                        },
                        "board": [{"kind": "summary", "content": "team summary"}],
                    }
                )
                return

            if path == "/rpc/v1/webhook.list":
                self._send_rpc(
                    {
                        "webhooks": [
                            {
                                "id": "wh-1",
                                "tenant_id": "team-a",
                                "name": "CI Hook",
                                "task_name": "*",
                                "url": "https://example.com/hook",
                                "events": ["run.completed"],
                                "enabled": True,
                                "has_secret": True,
                            }
                        ]
                    }
                )
                return

            if path == "/rpc/v1/webhook.upsert":
                self._send_rpc(
                    {
                        "id": body.get("id") or "wh-new",
                        "tenant_id": "team-a",
                        "name": body["name"],
                        "task_name": body.get("task_name") or "*",
                        "url": body["url"],
                        "events": body.get("events") or ["run.completed"],
                        "enabled": body.get("enabled", True),
                        "has_secret": bool(body.get("secret")),
                    }
                )
                return

            self._send_json(404, {"ok": False, "error": {"code": "not_found", "message": f"not found: {path}"}})

    return Handler


class ApexClientTest(unittest.TestCase):
    server: http.server.ThreadingHTTPServer
    thread: threading.Thread
    state: _MockApexState
    base_url: str

    @classmethod
    def setUpClass(cls) -> None:
        cls.state = _MockApexState()
        cls.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), _make_handler(cls.state))
        port = cls.server.server_address[1]
        cls.base_url = f"http://127.0.0.1:{port}"
        cls.thread = threading.Thread(target=cls.server.serve_forever, daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls) -> None:
        cls.server.shutdown()
        cls.server.server_close()

    def _client(self) -> ApexClient:
        return ApexClient(
            self.base_url,
            api_key="axk_py_secret",
            tenant_id="team-a",
            end_user_id="default-user",
        )

    def test_system_health_and_openapi(self) -> None:
        with self._client() as client:
            health = client.health()
            self.assertEqual(health.status, "ok")
            self.assertEqual(health.time, "2026-12-12T12:00:00Z")

            spec_en = client.openapi_yaml()
            self.assertIn('"3.1.0"', spec_en)
            self.assertIn("Apex Action JSON-RPC v1", spec_en)

            spec_zh = client.openapi_yaml(lang="zh")
            self.assertIn("Apex Action JSON-RPC v1 接口文档", spec_zh)

    def test_tasks_lifecycle_and_create_fields(self) -> None:
        client = self._client()
        tasks = client.list_tasks()
        self.assertEqual(len(tasks), 1)
        self.assertEqual(tasks[0]["metadata"]["name"], "coder")

        task = client.get_task("coder")
        self.assertEqual(task["status"]["phase"], "Running")

        created = client.create_task(
            CreateTaskRequest(
                name="analyst",
                runner="builtin-react",
                tool_preset="custom",
                enabled_tools=["read", "grep"],
                skill_ids=["sk-1"],
                mcp_bindings=[MCPBinding(mcp_id="mcp-1", allowed_tools=["search"])],
                enable_collab=True,
                collab_allowed_agents=["reviewer"],
                env_profile_ids=["ep-1"],
                extra_env={"FOO": "bar"},
            )
        )
        self.assertEqual(created["metadata"]["name"], "analyst")
        self.assertEqual(self.state.last_body["tool_preset"], "custom")
        self.assertEqual(self.state.last_body["enabled_tools"], ["read", "grep"])
        self.assertEqual(self.state.last_body["skill_ids"], ["sk-1"])
        self.assertEqual(
            self.state.last_body["mcp_bindings"],
            [{"mcp_id": "mcp-1", "allowed_tools": ["search"]}],
        )
        self.assertTrue(self.state.last_body["enable_collab"])
        self.assertEqual(self.state.last_body["collab_allowed_agents"], ["reviewer"])
        self.assertEqual(self.state.last_body["env_profile_ids"], ["ep-1"])
        self.assertEqual(self.state.last_body["extra_env"], {"FOO": "bar"})

        self.assertEqual(client.suspend_task("coder")["status"]["phase"], "Suspended")
        self.assertEqual(client.resume_task("coder")["status"]["phase"], "Running")
        client.delete_task("coder")
        self.assertEqual(self.state.last_method, "POST")
        self.assertEqual(self.state.last_path, "/rpc/v1/agent.delete")
        self.assertEqual(self.state.last_body, {"task": "coder"})

    def test_invoke_headers_override_and_async_mode(self) -> None:
        client = self._client()

        # Keyword overrides beat CallOptions and client defaults
        res = client.invoke_task(
            "coder",
            InvokeRequest(message="hello", session_id="s1", timeout_seconds=120),
            end_user_id="alice",
            trace_id="trc-py-1",
            options=CallOptions(end_user_id="bob", tenant_id="team-override"),
        )
        self.assertEqual(res.content, "ok")
        self.assertEqual(res.run_id, "req-py-1")
        self.assertEqual(res.end_user_id, "alice")
        self.assertEqual(res.trace_id, "trc-py-1")
        self.assertEqual(len(res.steps), 1)
        self.assertEqual(res.steps[0].tool, "read")
        self.assertEqual(len(res.artifacts), 1)
        self.assertEqual(res.artifacts[0].filename, "out.md")
        self.assertEqual(self.state.last_headers["authorization"], "Bearer axk_py_secret")
        self.assertEqual(self.state.last_headers["x-tenant-id"], "team-override")
        self.assertEqual(self.state.last_headers["x-end-user-id"], "alice")
        self.assertEqual(self.state.last_headers["x-trace-id"], "trc-py-1")

        # Async invocation maps async_mode -> "async"
        async_res = client.invoke_task(
            "coder",
            InvokeRequest(
                message="long job",
                async_mode=True,
                callback_url="https://example.com/cb",
                callback_secret="sec",
                callback_headers={"X-Custom": "1"},
            ),
        )
        self.assertEqual(async_res.status, "running")
        self.assertEqual(async_res.callback_url, "https://example.com/cb")
        self.assertIs(self.state.last_body["async"], True)
        self.assertNotIn("async_mode", self.state.last_body)
        self.assertEqual(self.state.last_headers["x-end-user-id"], "default-user")

    def test_sse_stream_chat_and_stream_run(self) -> None:
        client = self._client()
        events = list(
            client.stream_chat("coder", ChatRequest(message="stream", session_id="s1"), end_user_id="alice")
        )
        self.assertEqual([e.event for e in events], ["run_started", "delta", "artifact", "note", "done"])
        self.assertEqual(events[0].run_id, "req-py-2")
        self.assertEqual(events[0].end_user_id, "alice")
        self.assertEqual(events[1].content, "hi ")
        self.assertIsNotNone(events[2].artifact)
        assert events[2].artifact is not None
        self.assertEqual(events[2].artifact.filename, "a.txt")
        self.assertEqual(events[3].content, "plain text\nline 2")
        self.assertEqual(events[4].run_id, "req-py-2")

        run_events = list(client.stream_run("run-2", after_seq=1))
        self.assertEqual(len(run_events), 2)
        self.assertEqual(run_events[0].id, "2")
        self.assertEqual(run_events[0].content, "resumed ")
        self.assertEqual(run_events[0].meta, {"seq": 2})
        self.assertEqual(self.state.last_body, {"id": "run-2", "after_seq": 1})

        canceled = client.cancel_run("run-1")
        self.assertEqual(canceled.status, "canceled")

    def test_sessions_messages_observability_artifacts_teams_webhooks(self) -> None:
        client = self._client()

        sessions = client.list_task_sessions("coder")
        self.assertEqual(len(sessions), 1)
        self.assertEqual(sessions[0].session_id, "s1")

        created_sess = client.create_task_session("coder", session_id="s2", title="Demo")
        self.assertEqual(created_sess.session_id, "s2")
        self.assertEqual(self.state.last_body, {"task": "coder", "session_id": "s2", "title": "Demo"})

        msgs = client.get_task_messages("coder", session_id="s1")
        self.assertEqual(msgs.session_id, "s1")
        self.assertEqual(msgs.messages[0].steps[0].exit_code, 0)

        client.clear_task_messages("coder", session_id="s1")
        self.assertEqual(self.state.last_method, "POST")
        self.assertEqual(self.state.last_path, "/rpc/v1/session.clearMessages")
        self.assertEqual(self.state.last_body, {"task": "coder", "session_id": "s1"})

        client.delete_task_session("coder", "s1")
        self.assertEqual(self.state.last_path, "/rpc/v1/session.delete")
        self.assertEqual(self.state.last_body, {"task": "coder", "session_id": "s1"})

        runs = client.list_runs(ListRunsQuery(task="coder", status="completed", limit=20))
        self.assertEqual(runs.total, 1)
        self.assertEqual(runs.runs[0].id, "run-1")
        self.assertEqual(self.state.last_body["task"], "coder")
        self.assertEqual(self.state.last_body["limit"], 20)

        run = client.get_run("run-1")
        self.assertEqual(run.status, "completed")

        trace = client.get_run_trace("run-1")
        self.assertEqual(trace["root"]["id"], "run-1")

        stats = client.get_run_stats(RunStatsQuery(task="coder", end_user_id="alice", range="7d"))
        self.assertEqual(stats.total_runs, 5)
        self.assertEqual(stats.total_tokens, 1200)
        self.assertAlmostEqual(stats.estimated_cost, 0.025)
        self.assertEqual(len(stats.by_end_user), 1)
        self.assertEqual(stats.by_end_user[0].end_user_id, "alice")

        lc = client.get_lifecycle(LifecycleQuery(task="coder", range="7d", kind="agent_start"))
        self.assertEqual(lc.starts, 2)
        self.assertEqual(lc.events[0].duration_ms, 1350)

        gs = client.list_sessions(GlobalSessionsQuery(end_user_id="alice", limit=10))
        self.assertEqual(len(gs), 1)
        self.assertEqual(gs[0].total_tokens, 300)

        arts = client.list_artifacts(task="coder")
        self.assertEqual(len(arts), 1)
        self.assertEqual(arts[0].key, "team-a/coder/report.md")
        self.assertEqual(self.state.last_body, {"task": "coder"})

        dl = client.download_artifact("team-a/coder/report.md")
        self.assertEqual(dl.filename, "report.md")
        self.assertEqual(dl.content_type, "text/markdown")
        self.assertEqual(dl.text(), "# Report")

        dl_utf8 = client.download_artifact("utf8")
        self.assertEqual(dl_utf8.filename, "报告.txt")
        self.assertEqual(dl_utf8.text(), "中文内容")

        teams = client.list_teams()
        self.assertEqual(teams[0]["id"], "squad-1")

        team_res = client.run_team("squad-1", RunTeamRequest(goal="audit repo", timeout_seconds=300))
        self.assertEqual(team_res.result.content, "team summary")
        self.assertEqual(len(team_res.board), 1)

        hooks = client.list_webhooks()
        self.assertEqual(hooks[0].id, "wh-1")

        upserted = client.upsert_webhook(
            UpsertWebhookRequest(
                name="Alerts",
                url="https://example.com/alerts",
                secret="whsec_1",
                events=["run.failed"],
            )
        )
        self.assertEqual(upserted.name, "Alerts")
        self.assertTrue(upserted.has_secret)
        self.assertNotIn("enabled", self.state.last_body)

        client.delete_webhook("wh-1")
        self.assertEqual(self.state.last_method, "POST")
        self.assertEqual(self.state.last_path, "/rpc/v1/webhook.delete")

    def test_errors_and_path_escaping(self) -> None:
        client = self._client()
        with self.assertRaises(ApexError) as ctx:
            client.get_task("missing")
        self.assertEqual(ctx.exception.status, 404)
        self.assertEqual(ctx.exception.status_code, 404)
        self.assertEqual(ctx.exception.request_id, "req-err-404")
        self.assertEqual(ctx.exception.trace_id, "trc-err-404")
        self.assertIn("req-err-404", str(ctx.exception))
        self.assertIn("task not found", str(ctx.exception))

        with self.assertRaises(ApexError) as ctx_plain:
            client.get_task("plain-error")
        self.assertEqual(ctx_plain.exception.status, 503)
        self.assertEqual(ctx_plain.exception.message, "upstream unavailable")

        with self.assertRaises(ApexError) as ctx_sse:
            list(client.stream_chat("missing", {"message": "hi"}))
        self.assertEqual(ctx_sse.exception.status, 404)
        self.assertEqual(ctx_sse.exception.request_id, "req-sse-404")

        # Verify slashes inside task name are safely passed in JSON body
        with self.assertRaises(ApexError):
            client.get_task("a/b")
        self.assertEqual(self.state.last_path, "/rpc/v1/agent.get")
        self.assertEqual(self.state.last_body, {"task": "a/b"})

        # Verify download_artifact errors raise ApexError with metadata
        with self.assertRaises(ApexError) as ctx_art:
            client.download_artifact("missing")
        self.assertEqual(ctx_art.exception.status, 404)
        self.assertEqual(ctx_art.exception.request_id, "req-art-404")

    def test_sync_and_async_client_signature_parity(self) -> None:
        sync_methods = {
            name: inspect.signature(getattr(ApexClient, name))
            for name in dir(ApexClient)
            if not name.startswith("_") and name != "close" and callable(getattr(ApexClient, name))
        }
        async_methods = {
            name: inspect.signature(getattr(AsyncApexClient, name))
            for name in dir(AsyncApexClient)
            if not name.startswith("_") and name != "aclose" and callable(getattr(AsyncApexClient, name))
        }
        self.assertEqual(set(sync_methods.keys()), set(async_methods.keys()))
        for name, sync_sig in sync_methods.items():
            async_sig = async_methods[name]
            self.assertEqual(
                list(sync_sig.parameters.keys()),
                list(async_sig.parameters.keys()),
                f"parameter mismatch on {name}",
            )

    def test_verify_webhook_signature(self) -> None:
        secret = "whsec_demo"
        ts = "1734000000"
        raw_str = '{"event":"run.completed","run_id":"req-1"}'
        raw_bytes = raw_str.encode("utf-8")
        digest = hmac.new(secret.encode(), f"{ts}.{raw_str}".encode(), hashlib.sha256).hexdigest()
        sig = f"sha256={digest}"

        self.assertTrue(verify_webhook_signature(secret, ts, raw_str, sig))
        self.assertTrue(verify_webhook_signature(secret, ts, raw_bytes, f"  {sig}\n"))
        self.assertFalse(verify_webhook_signature(secret, ts, raw_str, "sha256=deadbeef"))
        self.assertFalse(verify_webhook_signature("", ts, raw_str, sig))
        self.assertFalse(verify_webhook_signature(secret, ts, raw_str, ""))

    def test_async_client_calls_streaming_and_early_cancel(self) -> None:
        async def scenario() -> None:
            async with AsyncApexClient(
                self.base_url,
                api_key="axk_async_key",
                tenant_id="team-a",
            ) as client:
                health = await client.health()
                self.assertEqual(health.status, "ok")

                res = await client.invoke_task(
                    "coder",
                    InvokeRequest(message="async call", session_id="s1"),
                    end_user_id="alice",
                    trace_id="trc-async-1",
                )
                self.assertEqual(res.content, "ok")
                self.assertEqual(res.end_user_id, "alice")

                chunks: list[str] = []
                async for ev in client.stream_chat("coder", ChatRequest(message="go"), end_user_id="alice"):
                    if ev.event == "delta" and ev.content:
                        chunks.append(ev.content)
                self.assertEqual("".join(chunks), "hi ")

                stats = await client.get_run_stats({"end_user_id": "alice", "range": "7d"})
                self.assertEqual(stats.total_runs, 5)

                dl = await client.download_artifact("team-a/coder/report.md")
                self.assertEqual(dl.text(), "# Report")

                approvals = await client.list_approvals(status="pending")
                self.assertEqual(len(approvals), 1)
                self.assertEqual(approvals[0].id, "apr-py-1")
                decided = await client.decide_approval("apr-py-1", True, "lgtm")
                self.assertEqual(decided.status, "approved")
                self.assertEqual(decided.decision_reason, "lgtm")

                # Error propagation in async SSE stream
                with self.assertRaises(ApexError) as err_ctx:
                    async for _ in client.stream_chat("missing", {"message": "hi"}):
                        pass
                self.assertEqual(err_ctx.exception.status, 404)

                # Early break out of slow SSE stream closes connection cleanly
                self.state.slow_stream_stopped.clear()
                seen = 0
                stream = client.stream_run("slow-run")
                try:
                    async for ev in stream:
                        seen += 1
                        if seen >= 2:
                            break
                finally:
                    await stream.aclose()
                self.assertEqual(seen, 2)
                self.assertTrue(
                    self.state.slow_stream_stopped.wait(timeout=2.0),
                    "expected server slow stream to observe closed connection after early break",
                )

        asyncio.run(scenario())


if __name__ == "__main__":
    unittest.main()
