import asyncio
import inspect
import json
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer

from apex_sdk import ApexClient, AsyncApexClient, AsyncSandboxClient, SandboxClient, SandboxExecRequest


class _SandboxHandler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        return None

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        _ = self.rfile.read(length) if length > 0 else b""
        if self.path == "/rpc/v1/sandbox.exec":
            self._json({"ok": True, "data": {"exec_id": "exec-py-1", "status": "succeeded", "exit_code": 0, "output": "ok\n", "duration_ms": 42}})
            return
        if self.path == "/rpc/v1/sandbox.stream":
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            self.wfile.write(b'event: output\ndata: {"type":"output","exec_id":"exec-py-1","stream":"stdout","content":"hello-py","timestamp":"2026-12-30T00:00:00Z"}\n\n')
            self.wfile.write(b'event: done\ndata: {"type":"done","exec_id":"exec-py-1","status":"succeeded","commit_status":"committed","committed_version":2,"artifacts":[{"key":"default/_sandbox/a.txt","filename":"a.txt"}],"timestamp":"2026-12-30T00:00:01Z"}\n\n')
            return
        if self.path == "/rpc/v1/sandbox.instances":
            self._json({"ok": True, "data": {"instances": [{"task_name": "sbx-py-1", "kind": "standalone_warm", "online": True, "storage_key": "u1"}]}})
            return
        if self.path == "/rpc/v1/sandbox.debugExec":
            self._json({"ok": True, "data": {"task_name": "sbx-py-1", "exit_code": 0, "output": "ls-ok", "duration_ms": 9}})
            return
        if self.path == "/rpc/v1/sandbox/files/upload":
            self._json({"ok": True, "data": {"file_ref": "inp-py-1", "filename": "a.txt", "size": 2, "sha256": "abc", "content_type": "text/plain"}})
            return
        if self.path == "/rpc/v1/files.write":
            self._json({"ok": True, "data": {"storage_key": "u1", "version": 1, "path": "a.txt", "size": 2, "sha256": "abc"}})
            return
        if self.path == "/rpc/v1/files.spaces":
            self._json({"ok": True, "data": {"spaces": [{"storage_id": "stg-py-1", "storage_key": "u1", "head_version": 2, "writer_expires_at": "2026-12-30T00:05:00Z", "max_bytes": 1024, "max_files": 50, "warm_template_hash": "abcd1234", "warm_last_used_at": "2026-12-30T00:01:00Z"}]}})
            return
        if self.path == "/rpc/v1/files.list":
            self._json({"ok": True, "data": {"storage_key": "u1", "version": 1, "total_bytes": 2, "file_count": 1, "entries": [{"path": "a.txt", "size": 2, "mode": 420, "sha256": "abc"}]}})
            return
        if self.path == "/rpc/v1/files.read":
            self._json({"ok": True, "data": {"storage_key": "u1", "version": 1, "path": "a.txt", "size": 2, "sha256": "abc", "encoding": "utf8", "content": "hi"}})
            return
        self._json({"ok": True, "data": {"deleted": True}})

    def _json(self, obj):
        raw = json.dumps(obj).encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)


class SandboxSDKTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.srv = HTTPServer(("127.0.0.1", 0), _SandboxHandler)
        cls.base_url = f"http://127.0.0.1:{cls.srv.server_port}"
        cls.thread = threading.Thread(target=cls.srv.serve_forever, daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls) -> None:
        cls.srv.shutdown()
        cls.srv.server_close()

    def test_sync_sandbox_client(self) -> None:
        sb = SandboxClient(self.base_url, api_key="kak_py", end_user_id="eu-1")
        ex = sb.exec(SandboxExecRequest(template="base", command=["echo", "ok"], wait_seconds=10))
        self.assertEqual(ex.exec_id, "exec-py-1")
        self.assertEqual(ex.duration_ms, 42)
        events = list(sb.stream("exec-py-1"))
        chunks = [ev.content for ev in events if ev.event == "output" and ev.content]
        self.assertEqual("".join(chunks), "hello-py")
        self.assertEqual(events[0].exec_id, "exec-py-1")
        self.assertEqual(events[0].stream, "stdout")
        self.assertEqual(events[1].status, "succeeded")
        self.assertEqual(events[1].commit_status, "committed")
        self.assertEqual(events[1].committed_version, 2)
        self.assertEqual(len(events[1].artifacts), 1)
        spaces = sb.list_spaces()
        self.assertEqual(spaces[0].warm_template_hash, "abcd1234")
        self.assertEqual(spaces[0].max_bytes, 1024)
        listed = sb.list_files(storage_id="stg-py-1")
        self.assertEqual(len(listed.entries), 1)
        insts = sb.list_instances()
        self.assertEqual(len(insts), 1)
        self.assertEqual(insts[0].task_name, "sbx-py-1")
        dbg = sb.debug_exec("sbx-py-1", ["ls"])
        self.assertEqual(dbg.exit_code, 0)
        up = sb.upload_input("a.txt", b"hi")
        self.assertEqual(up.file_ref, "inp-py-1")
        wr = sb.write_file("u1", "a.txt", content="hi")
        self.assertEqual(wr.version, 1)
        rd = sb.read_file(storage_id="stg-py-1", path="a.txt")
        self.assertEqual(rd.content, "hi")
        # Also accessible via ApexClient.sandbox
        main = ApexClient(self.base_url, api_key="kak_py")
        self.assertEqual(main.sandbox.list_instances()[0].task_name, "sbx-py-1")

    def test_async_sandbox_client(self) -> None:
        async def run() -> None:
            async with AsyncSandboxClient(self.base_url, api_key="kak_py") as sb:
                ex = await sb.exec(SandboxExecRequest(template="base", command=["echo", "ok"]))
                self.assertEqual(ex.exec_id, "exec-py-1")
                chunks = []
                async for ev in sb.stream("exec-py-1"):
                    if ev.event == "output" and ev.content:
                        chunks.append(ev.content)
                self.assertEqual("".join(chunks), "hello-py")
            async with AsyncApexClient(self.base_url, api_key="kak_py") as main:
                insts = await main.sandbox.list_instances()
                self.assertEqual(insts[0].task_name, "sbx-py-1")

        asyncio.run(run())

    def test_sandbox_sync_and_async_signature_parity(self) -> None:
        sync_methods = {
            name: inspect.signature(getattr(SandboxClient, name))
            for name in dir(SandboxClient)
            if not name.startswith("_") and name != "close" and callable(getattr(SandboxClient, name))
        }
        async_methods = {
            name: inspect.signature(getattr(AsyncSandboxClient, name))
            for name in dir(AsyncSandboxClient)
            if not name.startswith("_") and name != "aclose" and callable(getattr(AsyncSandboxClient, name))
        }
        self.assertEqual(set(sync_methods.keys()), set(async_methods.keys()))
        for name, sync_sig in sync_methods.items():
            self.assertEqual(list(sync_sig.parameters.keys()), list(async_methods[name].parameters.keys()), name)


if __name__ == "__main__":
    unittest.main()
