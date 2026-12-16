# Apex

[![CI](https://github.com/NeverTeaser/apex/actions/workflows/ci.yml/badge.svg)](https://github.com/NeverTeaser/apex/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/NeverTeaser/apex)](https://github.com/NeverTeaser/apex/releases)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go)](go.mod)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

English | [简体中文](README.zh-CN.md)

**Apex** — **Open-source Agent Execution as a Service.**
*Bring your own agent. Run it in an isolated sandbox. Integrate with a single API.*

Built on Kubernetes, [AX](https://github.com/google/ax), and gVisor, Apex lets developers invoke a full executable coding or tool-using Agent as easily as calling an LLM API. Prepare CoW workspaces from Git repositories or uploaded files, run native Go `builtin-react`, **ACP v1**, OMP, Pi, or custom agent runtimes inside isolated sandboxes, inspect execution traces, and collect durable artifacts.

External applications integrate via Action JSON-RPC v1, SSE, Webhooks, OpenAI-compatible endpoints, and A2A v1.0.0.

## Console Preview

| Agent Instances & Multi-Runtime | Multi-Agent Collaboration Flow |
| :---: | :---: |
| ![Agent Instances](docs/images/console-hub.png) | ![Multi-Agent Collaboration](docs/images/console-collab.png) |
| **Inline Human-in-the-Loop Approval** | **Observability & Cost Analytics** |
| ![Inline Human Approval](docs/images/console-inline-approval.png) | ![Observability & Cost](docs/images/console-observability.png) |

## Core Features

- **Multi-Runtime Hosting & HITL Approvals**:
  - Native in-process Go `builtin-react` with OpenAI and Anthropic SSE, tool calling, MCP, and configurable tool-level HITL approvals with inline chat prompts and `approval.requested` webhooks.
  - Generic **ACP v1** stdio JSON-RPC 2.0 runner that hosts any ACP-compliant coding agent without modifying `agent-bridge`, supporting persistent warm sessions, `session/load` resume across gVisor suspend/resume, allowlist-filtered MCP forwarding, cross-agent `/workspace/.agents/skills/` sync, and HITL `session/request_permission`.
  - Built-in **OMP** with persistent ACP mode and JSONL fallback, **Pi**, and custom CLI or container image runners over a reverse `agent-bridge` tunnel with MinIO artifact sync. See [docs/AGENT_SPEC.md](docs/AGENT_SPEC.md).
- **Memories & Async Dreaming**: Upload or author Markdown memories with version rollback, consolidate historical sessions asynchronously via Dreaming jobs, and mount memories, env profiles, and step limits when creating sessions on reused instances.
- **Session Workbench, Prometheus & OpenTelemetry**: Concurrent isolated sessions per sandbox, startup and wake-up lifecycle tracking, P50/P95 latency, token and cost analytics, trace waterfalls, Prometheus `/metrics`, and async OTLP/HTTP trace export.
- **Multi-Tenant Governance & HA**: PostgreSQL 17 with embedded Goose migrations, scoped API keys, `X-End-User-Id` isolation, sliding-window RPM rate limits, concurrency and cost budget circuit breakers, audit logs, batched data retention pruning, durable HMAC-SHA256 webhook outbox with replay, and multi-replica HA over PostgreSQL `LISTEN/NOTIFY`.
- **Open Protocols & SDKs**: Action JSON-RPC v1 at `/rpc/v1/*`, OpenAI-compatible `/v1/chat/completions`, A2A v1.0.0, interactive docs at `/rpc/v1/docs`, plus Go, TypeScript, and Python SDKs.
- **Control-Plane MCP Proxy & Zero-Plaintext Egress**: Reusable Skills and HTTP/SSE/stdio MCP servers with tool discovery, allowlist enforcement, and server-side credential injection. Outbound traffic flows through `atenet-egress` using Kubernetes Secrets with automatic CoreDNS IP aliasing.
- **Workspaces & Multi-Agent Teams**: CoW workspaces from Git repos, uploaded bundles, and setup scripts; Leader-Worker teams with call-depth and budget guardrails plus per-session shared boards.
- **Web Console**: React 19, TypeScript, TanStack Table, and Tailwind CSS 4 with bilingual Chinese/English UI, light and dark themes, URL-persisted state, and a live streaming Playground.

## ACP v1 Multi-Runtime Architecture

Apex pairs an in-process Go engine with a generic **ACP v1** stdio JSON-RPC 2.0 client in [internal/bridge/runner/acp/runner.go](internal/bridge/runner/acp/runner.go):

| Runtime | Protocol / Mode | Warm Multi-Turn | Suspend / Resume | MCP | Skills & HITL |
| --- | --- | --- | --- | --- | --- |
| **`builtin-react`** | In-process Go SSE | In-process native | Persistent session store | HTTP / SSE / stdio + `ax-hub` | Native Skills + HITL |
| **`acp`** | Generic ACP v1 stdio JSON-RPC 2.0 | Persistent subprocess, ~0.4s warm turn | `session/load` + `/workspace/.ax/` | `mcpServers` + allowlist proxy + `ax-hub` | `.ax/acp-skills` + `.agents/skills` + permission hooks |
| **`omp`** | `omp --mode=acp` with `--mode=json` fallback | Persistent subprocess, ~0.4s warm turn | Persistent `session/load` | `mcpServers` + allowlist proxy + `ax-hub` | Native Skills + HITL |
| **`pi` / `cli-json`** | Headless JSONL | Per-turn subprocess | Persistent `.state/` | Custom / `cli-json` usage reporting | Skills / Custom CLI |

The ACP loop uses typed zero-reflection decoding at ~`2.3 µs/op`, `StreamCoalescer` micro-chunk batching, workspace-confined file access, and automatic `x-api-key` auth header normalization for AX egress gateways.

## Architecture

```mermaid
flowchart TB
    User["Web Console / External Apps"] --> API["Apex Control Plane · hub-server"]
    API --> PG["PostgreSQL · Users, Tenants, Runs, Sessions, Memories"]
    API --> MinIO["MinIO · Artifacts & Workspace Bundles"]
    API --> K8s["Kubernetes API · Secrets, CoreDNS & Cluster Resources"]
    API --> AX["AX Server · gRPC / Connect"]
    AX --> Sandbox["gVisor Sandbox · CoW Workspace + agent-bridge"]
    Sandbox -. "Reverse Tunnel" .-> API
    Sandbox --> Egress["AX Egress Proxy · atenet-egress"]
    Egress --> LLM["LLM Gateways / Private Git / Internal APIs"]
```

## Tech Stack

| Layer | Technology |
| --- | --- |
| Control Plane & Bridge | Go 1.26+, `net/http`, Viper |
| Storage | PostgreSQL 17 with embedded Goose migrations, MinIO / S3 |
| Sandbox & Egress | Kubernetes / K3s, AX Server, Substrate gVisor, Envoy `atenet-egress` |
| Console & SDKs | React 19, Vite, TanStack Table, Tailwind CSS 4, Go / TS / Python SDKs, A2A |
| Quality & CI | `golangci-lint` v2, GitHub Actions, property-based & formal invariant tests, live E2E |

For the full directory tree and module map, see [docs/PROJECT_STRUCTURE.md](docs/PROJECT_STRUCTURE.md).

## Quick Start

Requires a Kubernetes or K3s cluster with AX Server, Substrate WorkerPool, PostgreSQL, and MinIO.

```bash
# 1. Configure secrets and deploy dependencies
cp deploy/secrets.example.yaml deploy/secrets.yaml && vim deploy/secrets.yaml
kubectl apply -f deploy/secrets.yaml -f deploy/postgres.yaml -f deploy/minio.yaml

# 2. Deploy via OCI Helm Chart hosted on GitHub Container Registry
helm upgrade --install apex oci://ghcr.io/neverteaser/charts/apex -n ax-system --create-namespace \
  --set replicaCount=2 --set config.haMode=postgres

# 3. Verify readiness
curl -fsS http://127.0.0.1/platform/readyz
```

### Hosted Artifacts on GitHub

Every tagged release (`v*.*.*`) automatically publishes multi-arch artifacts to GitHub:

| Artifact | Location |
| --- | --- |
| Control Plane Image | `ghcr.io/neverteaser/apex:latest` |
| OMP Workspace Runner | `ghcr.io/neverteaser/apex-omp-runner:latest` |
| Pi Workspace Runner | `ghcr.io/neverteaser/apex-pi-runner:latest` |
| All-in-One Workspace Runner | `ghcr.io/neverteaser/apex-allinone-runner:latest` |
| OCI Helm Chart | `oci://ghcr.io/neverteaser/charts/apex` |
| Go SDK | `go get github.com/NeverTeaser/apex/pkg/sdk` |
| Binaries, TS `.tgz` & Python `.whl` | [GitHub Releases](https://github.com/NeverTeaser/apex/releases) |

See [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) and [.env.example](.env.example) for local builds, manifests, and configuration; see [docs/GRACEFUL_UPDATES.md](docs/GRACEFUL_UPDATES.md) for zero-downtime rollouts and blue-green `WorkerPool` updates.

## API & SDK Quick Reference

Authenticate with `Authorization: Bearer $APEX_API_KEY`. Backend proxies serving multiple end users can pass `end_user_id` in the RPC body or `X-End-User-Id` in headers for automatic session isolation and usage attribution.

### Action JSON-RPC v1

Every operation uses `POST /rpc/v1/{domain}.{action}` with all parameters in one JSON body and responses wrapped in `{"ok": true, "data": ...}` or `{"ok": false, "error": {"code", "message"}}`. Binary file uploads and artifact downloads remain standard HTTP Multipart/GET.

```bash
curl -s http://127.0.0.1/platform/rpc/v1/catalog
curl -X POST http://127.0.0.1/platform/rpc/v1/agent.invoke \
  -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" \
  -d '{"task":"my-agent","session_id":"default","end_user_id":"user-42","message":"Analyze repository structure"}'
curl -N -X POST http://127.0.0.1/platform/rpc/v1/agent.invokeStream \
  -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" \
  -d '{"task":"my-agent","session_id":"default","message":"Generate an integration test plan"}'
curl -X POST http://127.0.0.1/platform/v1/chat/completions \
  -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" \
  -d '{"model":"task:my-agent","user":"user-42","messages":[{"role":"user","content":"Summarize this repo"}]}'
```

```go
import "github.com/NeverTeaser/apex/pkg/sdk"

client := sdk.New("http://127.0.0.1/platform", sdk.WithAPIKey(os.Getenv("APEX_API_KEY")))
res, err := client.InvokeTask(ctx, "my-agent", sdk.InvokeRequest{Message: "Analyze repo", SessionID: "default"}, sdk.ForEndUser("user-42"))
```

```ts
import { ApexClient } from '@apex-agent/sdk';
const client = new ApexClient({ baseUrl: 'http://127.0.0.1/platform', apiKey: process.env.APEX_API_KEY! });
const res = await client.invokeTask('my-agent', { message: 'Analyze repo', session_id: 'default' }, { endUserId: 'user-42' });
```

```python
import os
from apex_sdk import ApexClient, InvokeRequest
client = ApexClient(base_url="http://127.0.0.1/platform", api_key=os.environ["APEX_API_KEY"])
res = client.invoke_task("my-agent", InvokeRequest(message="Analyze repo", session_id="default"), end_user_id="user-42")
```

## Documentation & Examples

- [Deployment Guide](docs/DEPLOYMENT.md) · [Graceful Updates Guide](docs/GRACEFUL_UPDATES.md) · [Project Structure](docs/PROJECT_STRUCTURE.md) · [Benchmark Report](docs/BENCHMARK_REPORT.md) · [Custom Agent Spec](docs/AGENT_SPEC.md)
- Interactive docs at `/rpc/v1/docs` and OpenAPI 3.1 spec at `/rpc/v1/openapi.json`
- [Go SDK](pkg/sdk) · [TypeScript SDK](sdk/ts/README.md) · [Python SDK](sdk/python/README.md)
- [Go Custom Agent](examples/custom-agent-go) · [Python Custom Agent](examples/custom-agent-py)

## Contributing, Security & License

- [Contributing Guide](CONTRIBUTING.md) · [Security Policy](SECURITY.md) · [Third-Party Notices](NOTICE)
- Licensed under the Apache License 2.0 — see [LICENSE](LICENSE).
