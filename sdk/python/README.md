# Apex Python SDK

Zero-dependency Python client (synchronous & asynchronous) for the Apex Cloud Agent Platform REST and SSE APIs. Uses only the Python 3.9+ standard library.

## Installation

Install directly from this repository:

```bash
pip install -e ./sdk/python
# or with uv
uv pip install -e ./sdk/python
```

## Quick Start (Sync)

```python
import os
from apex_sdk import (
    ApexClient,
    ChatRequest,
    InvokeRequest,
    RunStatsQuery,
    verify_webhook_signature,
)

client = ApexClient(
    base_url="http://127.0.0.1:30080",
    api_key=os.environ["APEX_API_KEY"],
    tenant_id="default",
)

# Synchronous invocation scoped to an end user on a shared sandbox
result = client.invoke_task(
    "my-agent",
    InvokeRequest(message="Summarize the repository layout", session_id="chat-1"),
    end_user_id="user_42",
    trace_id="trc-checkout-1",
)
print(result.content, result.estimated_cost)

# Streaming SSE chat
for ev in client.stream_chat(
    "my-agent",
    ChatRequest(message="Draft tests", session_id="chat-1"),
    end_user_id="user_42",
):
    if ev.event == "delta" and ev.content:
        print(ev.content, end="", flush=True)

# Per-end-user billing and trace statistics
stats = client.get_run_stats(RunStatsQuery(end_user_id="user_42", range="7d"))
print(stats.total_tokens, stats.estimated_cost)

# Verify incoming Apex webhook signatures
ok = verify_webhook_signature(
    os.environ["WEBHOOK_SECRET"],
    headers["X-Apex-Timestamp"],
    raw_body,
    headers["X-Apex-Signature-256"],
)
```

## Async Usage (`asyncio`)

```python
import asyncio
import os
from apex_sdk import AsyncApexClient, ChatRequest, InvokeRequest

async def main() -> None:
    async with AsyncApexClient(
        base_url="http://127.0.0.1:30080",
        api_key=os.environ["APEX_API_KEY"],
        tenant_id="default",
    ) as client:
        res = await client.invoke_task(
            "my-agent",
            InvokeRequest(message="Analyze the repository", session_id="chat-1"),
            end_user_id="user_42",
        )
        print(res.run_id, res.content)

        async for ev in client.stream_chat(
            "my-agent",
            ChatRequest(message="Suggest improvements", session_id="chat-1"),
            end_user_id="user_42",
        ):
            if ev.event == "delta" and ev.content:
                print(ev.content, end="", flush=True)

asyncio.run(main())
```

## Notes

- Because `async` is a reserved keyword in Python, `InvokeRequest.async_mode` and `RunTeamRequest.async_mode` serialize to the JSON `"async"` field automatically.
- All request methods accept either typed dataclasses (`InvokeRequest`, `CreateTaskRequest`, etc.) or plain `dict` payloads.
- Per-call header overrides can be passed either directly via keyword arguments (`tenant_id=`, `end_user_id=`, `trace_id=`, `timeout=`) or via `options=CallOptions(...)`.

## Running Tests

```bash
cd sdk/python
PYTHONPATH=src python3 -m unittest discover -s tests -v
```
