#!/usr/bin/env python3
"""Zero-dependency Apex Cloud Agent live discovery and integration helper.

Uses only the Python 3 standard library.
Environment variables:
  APEX_BASE_URL  Base URL of the Apex Cloud control plane, default https://apex.example.com/platform
  APEX_API_KEY   API Key for Bearer authentication
  APEX_TENANT    Optional target tenant ID sent via X-Tenant-ID
"""

from __future__ import annotations

import argparse
import hashlib
import hmac
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any


def _env_first(*names: str) -> str:
    for name in names:
        val = (os.environ.get(name) or "").strip()
        if val:
            return val
    return ""


DEFAULT_BASE_URL = "https://apex.example.com/platform"


def _base_url(cli_val: str | None) -> str:
    url = (cli_val or _env_first("APEX_BASE_URL") or DEFAULT_BASE_URL).strip().rstrip("/")
    return url


def _headers(api_key: str | None, tenant: str | None, end_user: str | None = None, trace_id: str | None = None) -> dict[str, str]:
    hdrs: dict[str, str] = {"Accept": "application/json"}
    key = (api_key or _env_first("APEX_API_KEY")).strip()
    if key:
        hdrs["Authorization"] = f"Bearer {key}"
    t = (tenant or _env_first("APEX_TENANT")).strip()
    if t:
        hdrs["X-Tenant-ID"] = t
    if end_user:
        hdrs["X-End-User-Id"] = end_user.strip()
    if trace_id:
        hdrs["X-Trace-Id"] = trace_id.strip()
    return hdrs


def _request_json(
    method: str,
    url: str,
    *,
    headers: dict[str, str],
    body: Any | None = None,
    timeout: float = 30.0,
) -> tuple[int, Any]:
    data = None
    req_headers = dict(headers)
    if body is not None:
        data = json.dumps(body, ensure_ascii=False).encode("utf-8")
        req_headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=req_headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            return resp.status, json.loads(raw) if raw.strip() else {}
    except urllib.error.HTTPError as exc:
        raw = exc.read().decode("utf-8", errors="replace")
        try:
            parsed = json.loads(raw) if raw.strip() else {"raw": raw}
        except json.JSONDecodeError:
            parsed = {"raw": raw}
        return exc.code, parsed
    except urllib.error.URLError as exc:
        raise SystemExit(f"ERROR: request failed for {url}: {exc.reason}") from exc


def _fetch_openapi(args: argparse.Namespace) -> dict[str, Any]:
    base = _base_url(args.base_url)
    hdrs = _headers(args.api_key, args.tenant)
    lang = urllib.parse.quote((getattr(args, "lang", "zh") or "zh").strip())
    status, body = _request_json("GET", f"{base}/rpc/v1/openapi.json?lang={lang}", headers=hdrs, timeout=args.timeout)
    if status != 200 or not isinstance(body, dict) or "paths" not in body:
        print(json.dumps({"status": status, "body": body}, ensure_ascii=False, indent=2))
        raise SystemExit(1)
    return body


def _schema_type(schema: dict[str, Any]) -> str:
    if not isinstance(schema, dict):
        return "any"
    if schema.get("enum"):
        return "enum[" + "|".join(str(v) for v in schema["enum"]) + "]"
    typ = str(schema.get("type") or "object")
    if typ == "array":
        return _schema_type(schema.get("items") or {}) + "[]"
    if schema.get("format"):
        return f"{typ}:{schema['format']}"
    return typ


def _print_schema_fields(schema: dict[str, Any], indent: str = "  ") -> None:
    if not isinstance(schema, dict):
        return
    props = schema.get("properties")
    if not isinstance(props, dict) or not props:
        return
    required = set(schema.get("required") or [])
    for key in sorted(props.keys()):
        prop = props[key]
        if not isinstance(prop, dict):
            continue
        req_tag = "*" if key in required else " "
        typ = _schema_type(prop)
        desc = str(prop.get("description") or "").strip()
        line = f"{indent}{req_tag} {key:<24} {typ:<18}"
        if desc:
            line += f" {desc}"
        print(line)
        if prop.get("type") == "object" and isinstance(prop.get("properties"), dict):
            _print_schema_fields(prop, indent + "    ")
        elif prop.get("type") == "array" and isinstance(prop.get("items"), dict) and isinstance(prop["items"].get("properties"), dict):
            _print_schema_fields(prop["items"], indent + "    ")


def cmd_health(args: argparse.Namespace) -> int:
    base = _base_url(args.base_url)
    hdrs = _headers(args.api_key, args.tenant)
    h_status, h_body = _request_json("GET", f"{base}/healthz", headers=hdrs, timeout=args.timeout)
    r_status, r_body = _request_json("GET", f"{base}/readyz", headers=hdrs, timeout=args.timeout)
    out = {
        "base_url": base,
        "healthz": {"status": h_status, "body": h_body},
        "readyz": {"status": r_status, "body": r_body},
    }
    print(json.dumps(out, ensure_ascii=False, indent=2))
    return 0 if h_status == 200 and r_status == 200 else 1


def cmd_whoami(args: argparse.Namespace) -> int:
    base = _base_url(args.base_url)
    hdrs = _headers(args.api_key, args.tenant)
    me_status, me_body = _request_json("POST", f"{base}/rpc/v1/auth.me", headers=hdrs, body={}, timeout=args.timeout)
    info_status, info_body = _request_json("POST", f"{base}/rpc/v1/system.info", headers=hdrs, body={}, timeout=args.timeout)
    out = {
        "auth.me": {"status": me_status, "body": me_body},
        "system.info": {"status": info_status, "body": info_body},
    }
    print(json.dumps(out, ensure_ascii=False, indent=2))
    return 0 if me_status == 200 and info_status == 200 else 1


def cmd_catalog(args: argparse.Namespace) -> int:
    base = _base_url(args.base_url)
    hdrs = _headers(args.api_key, args.tenant)
    status, body = _request_json("GET", f"{base}/rpc/v1/catalog", headers=hdrs, timeout=args.timeout)
    if status != 200:
        print(json.dumps({"status": status, "body": body}, ensure_ascii=False, indent=2))
        return 1
    methods = body.get("methods", [])
    group_filter = (args.group or "").strip().lower()
    if group_filter:
        methods = [
            m for m in methods
            if str(m.get("group", "")).lower() == group_filter
            or str(m.get("method", "")).lower().startswith(group_filter)
        ]
    if args.json:
        print(json.dumps(methods, ensure_ascii=False, indent=2))
        return 0
    for m in methods:
        stream_tag = " [SSE]" if m.get("streaming") else ""
        print(f"{m.get('method', ''):<28} scope={m.get('scope', ''):<7} group={m.get('group', ''):<12}{stream_tag}  {m.get('summary_zh', '')}")
    print(f"\nTotal: {len(methods)} methods")
    return 0


def cmd_describe(args: argparse.Namespace) -> int:
    spec = _fetch_openapi(args)
    paths = spec.get("paths") or {}
    matched: list[tuple[str, dict[str, Any]]] = []
    for raw_target in args.methods:
        norm = raw_target.strip()
        if not norm:
            continue
        if norm.startswith("/rpc/v1/"):
            key = norm
        else:
            key = f"/rpc/v1/{norm}"
        if key in paths and isinstance(paths[key].get("post"), dict):
            matched.append((key, paths[key]["post"]))
            continue
        prefix_hits = [
            (p, item["post"])
            for p, item in sorted(paths.items())
            if isinstance(item, dict) and isinstance(item.get("post"), dict) and p.startswith(key)
        ]
        if prefix_hits:
            matched.extend(prefix_hits)
        else:
            print(f"ERROR: method not found in live OpenAPI: {raw_target}", file=sys.stderr)
            return 1

    if args.json:
        out = {path: op for path, op in matched}
        print(json.dumps(out, ensure_ascii=False, indent=2))
        return 0

    for idx, (path, op) in enumerate(matched):
        if idx > 0:
            print("")
        method_id = op.get("operationId") or path.removeprefix("/rpc/v1/")
        summary = op.get("summary") or ""
        desc = op.get("description") or ""
        print(f"=== POST {path} | {method_id} ===")
        if summary:
            print(f"Summary: {summary}")
        if desc:
            print(f"Description: {desc}")
        req_content = ((op.get("requestBody") or {}).get("content") or {}).get("application/json") or {}
        req_schema = req_content.get("schema") or {}
        print("Input Fields (* required):")
        if req_schema.get("properties"):
            _print_schema_fields(req_schema)
        else:
            print("  none")
        if "example" in req_content and req_content["example"] is not None:
            print("Example:")
            print(json.dumps(req_content["example"], ensure_ascii=False, indent=2))
        if args.include_output:
            ok_resp = (((op.get("responses") or {}).get("200") or {}).get("content") or {}).get("application/json") or {}
            out_schema = ok_resp.get("schema") or {}
            data_schema = (out_schema.get("properties") or {}).get("data") or out_schema
            print("Output Data Fields:")
            if isinstance(data_schema, dict) and data_schema.get("properties"):
                _print_schema_fields(data_schema)
            else:
                print(f"  {_schema_type(data_schema)}")
    return 0


def cmd_search(args: argparse.Namespace) -> int:
    spec = _fetch_openapi(args)
    kw = args.keyword.strip().lower()
    paths = spec.get("paths") or {}
    hits = 0
    for path, item in sorted(paths.items()):
        if not isinstance(item, dict) or not isinstance(item.get("post"), dict):
            continue
        op = item["post"]
        method_id = str(op.get("operationId") or path.removeprefix("/rpc/v1/"))
        summary = str(op.get("summary") or "")
        desc = str(op.get("description") or "")
        req_schema = (((op.get("requestBody") or {}).get("content") or {}).get("application/json") or {}).get("schema") or {}
        props = req_schema.get("properties") if isinstance(req_schema, dict) else {}
        field_hits: list[str] = []
        if isinstance(props, dict):
            for fname, fmeta in sorted(props.items()):
                fdesc = str(fmeta.get("description") or "") if isinstance(fmeta, dict) else ""
                if kw in fname.lower() or kw in fdesc.lower():
                    field_hits.append(f"{fname} ({_schema_type(fmeta)}): {fdesc}".rstrip(": "))
        meta_hit = kw in method_id.lower() or kw in summary.lower() or kw in desc.lower()
        if meta_hit or field_hits:
            hits += 1
            print(f"{method_id:<28} {summary}")
            for fh in field_hits:
                print(f"  - {fh}")
    if hits == 0:
        print(f"No live OpenAPI methods or fields matched: {args.keyword}")
        return 1
    return 0


def cmd_spec(args: argparse.Namespace) -> int:
    base = _base_url(args.base_url)
    hdrs = _headers(args.api_key, args.tenant)
    status, body = _request_json("POST", f"{base}/rpc/v1/system.spec", headers=hdrs, body={}, timeout=args.timeout)
    if status != 200 or not body.get("ok"):
        print(json.dumps({"status": status, "body": body}, ensure_ascii=False, indent=2))
        return 1
    md = (body.get("data") or {}).get("markdown", "")
    print(md)
    return 0


def cmd_runtimes(args: argparse.Namespace) -> int:
    base = _base_url(args.base_url)
    hdrs = _headers(args.api_key, args.tenant)
    tpl_status, tpl_body = _request_json("POST", f"{base}/rpc/v1/template.list", headers=hdrs, body={}, timeout=args.timeout)
    info_status, info_body = _request_json("POST", f"{base}/rpc/v1/system.info", headers=hdrs, body={}, timeout=args.timeout)
    if args.json:
        print(json.dumps({"template.list": {"status": tpl_status, "body": tpl_body}, "system.info": {"status": info_status, "body": info_body}}, ensure_ascii=False, indent=2))
        return 0 if tpl_status == 200 else 1
    if tpl_status != 200 or not tpl_body.get("ok"):
        print(json.dumps({"status": tpl_status, "body": tpl_body}, ensure_ascii=False, indent=2))
        return 1
    templates = (tpl_body.get("data") or {}).get("templates") or []
    for tpl in templates:
        dev_tag = " [developer]" if tpl.get("developer_only") else ""
        print(f"{tpl.get('id', ''):<20} runner={tpl.get('base_runner', '') or tpl.get('id', ''):<14}{dev_tag}  {tpl.get('name', '')}")
    if info_status == 200 and info_body.get("ok"):
        data = info_body.get("data") or {}
        print("\nPlatform Defaults:")
        for key in ("brand_name", "default_gateway_name", "default_model", "default_atespace", "ha_mode"):
            if key in data:
                print(f"  {key}: {data[key]}")
    return 0


def cmd_smoke(args: argparse.Namespace) -> int:
    base = _base_url(args.base_url)
    hdrs = _headers(args.api_key, args.tenant, end_user=args.end_user, trace_id=args.trace_id)
    payload: dict[str, Any] = {
        "task": args.task,
        "session_id": args.session,
        "message": args.message,
        "timeout_seconds": int(args.timeout),
    }
    if args.workspace:
        payload["workspace_name"] = args.workspace
    if args.model:
        payload["model"] = args.model
    status, body = _request_json(
        "POST",
        f"{base}/rpc/v1/agent.invoke",
        headers=hdrs,
        body=payload,
        timeout=max(float(args.timeout) + 15.0, 30.0),
    )
    if status != 200 or not body.get("ok"):
        print(json.dumps({"status": status, "body": body}, ensure_ascii=False, indent=2))
        return 1
    data = body.get("data", {})
    summary = {
        "run_id": data.get("run_id") or data.get("req_id"),
        "trace_id": data.get("trace_id"),
        "status": data.get("status"),
        "runner": data.get("runner"),
        "model": data.get("model"),
        "session_id": data.get("session_id"),
        "end_user_id": data.get("end_user_id"),
        "duration_ms": data.get("duration_ms"),
        "first_token_ms": data.get("first_token_ms"),
        "input_tokens": data.get("input_tokens"),
        "output_tokens": data.get("output_tokens"),
        "estimated_cost": data.get("estimated_cost"),
        "artifact_count": len(data.get("artifacts") or []),
        "artifacts": [a.get("download_path") for a in (data.get("artifacts") or [])],
        "content_preview": str(data.get("content", ""))[:400],
    }
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    return 0


def cmd_verify_webhook(args: argparse.Namespace) -> int:
    raw = Path(args.body_file).read_bytes() if args.body_file else sys.stdin.buffer.read()
    expected = "sha256=" + hmac.new(
        args.secret.encode("utf-8"),
        f"{args.timestamp}.".encode("utf-8") + raw,
        hashlib.sha256,
    ).hexdigest()
    matched = hmac.compare_digest(expected, args.signature.strip())
    out = {
        "valid": matched,
        "expected": expected,
        "provided": args.signature.strip(),
    }
    print(json.dumps(out, ensure_ascii=False, indent=2))
    return 0 if matched else 1


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description="Apex Cloud Agent live schema discovery and probe helper")
    p.add_argument("--base-url", help=f"Apex Cloud control plane base URL, default {DEFAULT_BASE_URL}")
    p.add_argument("--api-key", help="API Key")
    p.add_argument("--tenant", help="Target tenant ID")
    p.add_argument("--timeout", type=float, default=30.0, help="HTTP timeout in seconds")

    sub = p.add_subparsers(dest="command", required=True)

    sub.add_parser("health", help="Check /healthz and /readyz").set_defaults(func=cmd_health)
    sub.add_parser("whoami", help="Verify API key via auth.me and system.info").set_defaults(func=cmd_whoami)

    cat = sub.add_parser("catalog", help="List live RPC methods from /rpc/v1/catalog")
    cat.add_argument("group", nargs="?", default="", help="Optional RPC group or method prefix filter")
    cat.add_argument("--json", action="store_true", help="Output raw JSON array")
    cat.set_defaults(func=cmd_catalog)

    desc = sub.add_parser("describe", help="Fetch live OpenAPI schema, field docs, and examples for RPC methods")
    desc.add_argument("methods", nargs="+", help="One or more RPC method names or prefixes, e.g. model.upsert agent.create")
    desc.add_argument("--lang", default="zh", choices=["zh", "en"], help="OpenAPI doc language")
    desc.add_argument("--include-output", action="store_true", help="Also print output data fields")
    desc.add_argument("--json", action="store_true", help="Output raw OpenAPI operation JSON")
    desc.set_defaults(func=cmd_describe)

    srch = sub.add_parser("search", help="Search live OpenAPI methods and parameter descriptions by keyword")
    srch.add_argument("keyword", help="Keyword to search across method names, summaries, and field docs")
    srch.add_argument("--lang", default="zh", choices=["zh", "en"], help="OpenAPI doc language")
    srch.set_defaults(func=cmd_search)

    sub.add_parser("spec", help="Fetch live custom runtime specification from POST /rpc/v1/system.spec").set_defaults(func=cmd_spec)

    rt = sub.add_parser("runtimes", help="List live runtime templates and platform defaults")
    rt.add_argument("--json", action="store_true", help="Output raw JSON")
    rt.set_defaults(func=cmd_runtimes)

    smoke = sub.add_parser("smoke", help="Run a synchronous smoke test via agent.invoke")
    smoke.add_argument("--task", required=True, help="Target Agent instance name")
    smoke.add_argument("--session", default="smoke-test", help="Session ID")
    smoke.add_argument("--end-user", help="Optional X-End-User-Id")
    smoke.add_argument("--trace-id", help="Optional X-Trace-Id")
    smoke.add_argument("--workspace", help="Optional dynamic workspace_name override")
    smoke.add_argument("--model", help="Optional model override")
    smoke.add_argument("--message", default="请简短回复 ok 以确认连通性", help="Prompt message")
    smoke.set_defaults(func=cmd_smoke)

    wh = sub.add_parser("verify-webhook", help="Verify X-Apex-Signature-256 HMAC-SHA256 signature")
    wh.add_argument("--secret", required=True, help="Webhook secret")
    wh.add_argument("--timestamp", required=True, help="X-Apex-Timestamp header value")
    wh.add_argument("--signature", required=True, help="X-Apex-Signature-256 header value")
    wh.add_argument("--body-file", help="Path to raw webhook body file; reads stdin when omitted")
    wh.set_defaults(func=cmd_verify_webhook)

    return p


def main() -> int:
    parser = build_parser()
    args = parser.parse_args()
    return int(args.func(args))


if __name__ == "__main__":
    raise SystemExit(main())
