#!/usr/bin/env python3
"""Minimal AX Agent Hub Custom Agent (Python, zero third-party deps)."""
import json
import os
import sys
from pathlib import Path
from urllib.request import Request, urlopen


def emit(event: dict) -> None:
    print(json.dumps(event, ensure_ascii=False), flush=True)


def main() -> int:
    prompt = os.environ.get("AGENT_PROMPT", "").strip()
    base_url = os.environ.get("AI_BASE_URL", "https://api.openai.com/v1").rstrip("/")
    model = os.environ.get("AI_MODEL", "gpt-4o-mini")
    api_key = os.environ.get("OPENAI_API_KEY", "placeholder")

    emit({"type": "thinking", "content": f"收到任务 ({len(prompt)} 字)，开始通过 AX 网关调用 {model}..."})

    payload = json.dumps({
        "model": model,
        "messages": [{"role": "user", "content": prompt}],
    }).encode("utf-8")
    req = Request(
        f"{base_url}/chat/completions",
        data=payload,
        headers={"Content-Type": "application/json", "Authorization": f"Bearer {api_key}"},
    )
    with urlopen(req, timeout=120) as resp:
        data = json.load(resp)

    answer = data["choices"][0]["message"]["content"]

    # Write deliverable into /workspace/outputs/ -> auto-persisted to MinIO!
    out_dir = Path("/workspace/outputs")
    out_dir.mkdir(parents=True, exist_ok=True)
    (out_dir / "custom-agent-report.md").write_text(
        f"# Custom Agent Output\n\n## Prompt\n{prompt}\n\n## Answer\n{answer}\n",
        encoding="utf-8",
    )

    emit({"type": "delta", "content": answer})
    return 0


if __name__ == "__main__":
    sys.exit(main())
