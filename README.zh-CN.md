# Apex

[![CI](https://github.com/NeverTeaser/apex/actions/workflows/ci.yml/badge.svg)](https://github.com/NeverTeaser/apex/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/NeverTeaser/apex)](https://github.com/NeverTeaser/apex/releases)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go)](go.mod)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

[English](README.md) | 简体中文

**Apex** 是开源的智能体执行平台，定位为 Agent Execution as a Service。
*Bring your own agent. Run it in an isolated sandbox. Integrate with a single API.*

**让开发者像调用大模型 API 一样调用一个完整可执行的 Agent。** 基于 Kubernetes、[AX](https://github.com/google/ax) 与 gVisor 构建，支持从 Git 仓库或本地文件预热工作区，在隔离沙箱中运行原生 Go `builtin-react`、**ACP v1**、OMP、Pi 或自定义 Agent 运行时，实时观测执行链路，并自动持久化产物文件。

外部系统可通过动作式 JSON-RPC v1、SSE、Webhook、OpenAI 兼容接口与 A2A 协议集成 Apex。

---

## 控制台预览

| Agent 实例与多运行时管理 | 多 Agent 协作编排拓扑 |
| :---: | :---: |
| ![Agent 实例列表](docs/images/console-hub.png) | ![多 Agent 协作流](docs/images/console-collab.png) |
| **对话流实时人工审批** | **调用链路、延迟与费用观测** |
| ![对话流实时审批](docs/images/console-inline-approval.png) | ![可观测性与成本面板](docs/images/console-observability.png) |

---

## 核心特性

- **多运行时托管与人工审批**：内置进程内 Go `builtin-react`、通用 **ACP v1** stdio JSON-RPC 2.0、**OMP**、**Pi** 及自定义 CLI/镜像运行时。兼容 ACP 的 Coding Agent 无需修改 `agent-bridge` 即可直接托管，支持常驻热会话、休眠唤醒 `session/load`、工具级 HITL 人工审批（支持调试对话流实时审批与 `approval.requested` Webhook 通知）与 MinIO 产物持久化，接入规范见 [docs/AGENT_SPEC.md](docs/AGENT_SPEC.md)。
- **会话记忆与 Dreaming**：支持上传或编辑 Markdown 记忆文档、版本回滚，以及从历史会话异步提炼合并记忆；在复用实例新建会话时可按需挂载记忆、环境变量模板与执行步数上限。
- **会话工作台与可观测性**：单沙箱多 `session_id` 并发隔离，提供启动与唤醒生命周期追踪、TTFT、P50/P95 延迟、Token 与费用统计、父子 Span 瀑布图，内置 Prometheus `/metrics` 与 OTLP/HTTP 链路导出。
- **MCP 代理、技能库与零明文出网**：统一管理 Skills 与 HTTP/SSE/stdio MCP 服务，提供工具发现、白名单过滤与服务端凭证注入；沙箱出网经由 `atenet-egress` 读取 K8s Secret 注入鉴权头，并为裸 IP 自动同步 CoreDNS 别名。
- **工作区与多 Agent 协作**：支持公开或私有 Git 仓库、本地文件包与初始化脚本预热 CoW 工作区；支持 Leader-Worker 协作团队编排、嵌套深度与预算护栏，以及按会话隔离的共享消息板。
- **多租户治理与高可用**：基于 PostgreSQL 17 与 Goose 自动迁移，内置多租户 RBAC、滑动窗口 RPM 限流、日/月费用配额熔断、审计日志、数据保留清理、Webhook Outbox 重试重放，以及基于 PostgreSQL `LISTEN/NOTIFY` 的多副本高可用。
- **开放协议与 Web 控制台**：提供动作式 JSON-RPC v1 `/rpc/v1/*`、OpenAI 兼容接口 `/v1/chat/completions`、A2A v1.0.0、交互式文档 `/rpc/v1/docs`，以及 Go、TypeScript、Python SDK。控制台基于 React 19、TypeScript、TanStack Table 与 Tailwind CSS 4，支持中英双语、亮暗主题与流式 Playground。

---

## ACP v1 多运行时架构

Apex 采用进程内原生引擎与进程外统一 ACP v1 双轨架构，核心实现见 [internal/bridge/runner/acp/runner.go](internal/bridge/runner/acp/runner.go)：

| 运行时 | 协议与模式 | 多轮热会话 | 休眠恢复 | MCP | Skills 与 HITL |
| --- | --- | --- | --- | --- | --- |
| **`builtin-react`** | 进程内 Go SSE | 进程内原生执行 | 持久化会话存储 | HTTP / SSE / stdio + `ax-hub` | 原生 Skills + HITL |
| **`acp`** | 通用 ACP v1 stdio JSON-RPC 2.0 | 常驻长进程，热轮约 `0.4s` | `session/load` + `/workspace/.ax/` | `mcpServers` + 白名单代理 + `ax-hub` | `.ax/acp-skills` + `.agents/skills` + 权限审批 |
| **`omp`** | `omp --mode=acp`，旧版回退 `--mode=json` | 常驻长进程，热轮约 `0.4s` | 持久化 `session/load` | `mcpServers` + 白名单代理 + `ax-hub` | 原生 Skills + HITL |
| **`pi` / `cli-json`** | Headless JSONL | 单轮子进程 | 持久化 `.state/` | 自定义 / `cli-json` usage 上报 | Skills / 自定义脚本 |

ACP 读循环采用强类型零反射解码与 `StreamCoalescer` 流式合帧，单核分发约 `2.3 µs/op`，内置 `/workspace` 路径越界防护与本地代理层 `x-api-key` 认证头归一化。

---

## 系统架构

```mermaid
flowchart TB
    User["Web 控制台 / 外部应用"] --> API["Apex 控制面 · hub-server"]
    API --> PG["PostgreSQL · 用户、租户、运行记录、会话、记忆"]
    API --> MinIO["MinIO · 产物与工作区文件包"]
    API --> K8s["Kubernetes API · Secrets、CoreDNS 与集群资源"]
    API --> AX["AX Server · gRPC / Connect"]

    AX --> Sandbox["gVisor 沙箱 · CoW 工作区 + agent-bridge"]
    Sandbox -. "反向隧道" .-> API
    Sandbox --> Egress["AX 出网代理 · atenet-egress"]
    Egress --> LLM["LLM 网关 / 私有 Git / 内网 API"]
```

---

## 技术栈

| 层级 | 技术选型 |
| --- | --- |
| 控制面与沙箱桥接 | Go 1.26+、标准库 `net/http`、Viper |
| 元数据存储与迁移 | PostgreSQL 17、嵌入式 [Goose](https://github.com/pressly/goose) SQL 迁移 |
| 对象存储 | MinIO / S3 兼容存储 |
| 沙箱与安全出网 | Kubernetes / K3s、AX Server、Substrate gVisor、Envoy `atenet-egress` |
| Web 控制台 | React 19、TypeScript、Vite、TanStack Table、Tailwind CSS 4 |
| 质量保障与 CI | `golangci-lint` v2、GitHub Actions、属性测试与形式化不变量验证、真机 E2E |

完整目录树与模块职责见 [docs/PROJECT_STRUCTURE.md](docs/PROJECT_STRUCTURE.md)。

---

## 快速开始

需要已部署 [AX Server](https://github.com/google/ax)、Substrate WorkerPool、PostgreSQL 与 MinIO 的 Kubernetes 或 K3s 集群。

```bash
# 1. 配置密钥并部署基础依赖
cp deploy/secrets.example.yaml deploy/secrets.yaml && vim deploy/secrets.yaml
kubectl apply -f deploy/secrets.yaml -f deploy/postgres.yaml -f deploy/minio.yaml

# 2. 直接拉取 GitHub 托管的 OCI Helm Chart 部署控制面
helm upgrade --install apex oci://ghcr.io/neverteaser/charts/apex -n ax-system --create-namespace \
  --set replicaCount=2 --set config.haMode=postgres

# 3. 验证就绪状态
curl -fsS http://127.0.0.1/platform/readyz
```

### GitHub 托管产物一览

每次发布 `v*.*.*` Tag 时，`.github/workflows/release.yml` 自动构建并托管以下多架构产物：

| 产物类型 | 获取地址 |
| --- | --- |
| 控制面镜像 | `ghcr.io/neverteaser/apex:latest` |
| OMP 运行时镜像 | `ghcr.io/neverteaser/apex-omp-runner:latest` |
| Pi 运行时镜像 | `ghcr.io/neverteaser/apex-pi-runner:latest` |
| All-in-One 全功能镜像 | `ghcr.io/neverteaser/apex-allinone-runner:latest` |
| OCI Helm Chart | `oci://ghcr.io/neverteaser/charts/apex` |
| Go SDK | `go get github.com/NeverTeaser/apex/pkg/sdk` |
| 静态二进制、TS `.tgz` 与 Python `.whl` | [GitHub Releases](https://github.com/NeverTeaser/apex/releases) |

源码构建、本地 K3s 部署与环境变量参考见 [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) 与 [.env.example](.env.example)；无损滚动发布与蓝绿 WorkerPool 切换见 [docs/GRACEFUL_UPDATES.md](docs/GRACEFUL_UPDATES.md)。

---

## 开放 API 与 SDK 速查

鉴权统一通过 `Authorization: Bearer $APEX_API_KEY`。后端使用单个 API Key 代理多名终端用户时，可传入 `end_user_id` 字段或 `X-End-User-Id` 请求头自动实现会话隔离与按用户归因。

### Action JSON-RPC v1

所有业务动作统一使用 `POST /rpc/v1/{domain}.{action}`，参数集中在 JSON 请求体中，响应统一为 `{"ok": true, "data": ...}` 或 `{"ok": false, "error": {"code", "message"}}`；二进制文件上传与产物下载保留标准 HTTP Multipart/GET。

```bash
# 1. 拉取 RPC 方法目录与 OpenAPI 3.1 Schema
curl -s http://127.0.0.1/platform/rpc/v1/catalog
curl -s http://127.0.0.1/platform/rpc/v1/openapi.json?lang=zh

# 2. 同步调用 Agent
curl -X POST http://127.0.0.1/platform/rpc/v1/agent.invoke \
  -H "Authorization: Bearer $APEX_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"task":"my-agent","session_id":"default","end_user_id":"user-42","message":"分析当前仓库的目录结构"}'

# 3. SSE 流式调用 Agent
curl -N -X POST http://127.0.0.1/platform/rpc/v1/agent.invokeStream \
  -H "Authorization: Bearer $APEX_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"task":"my-agent","session_id":"default","message":"生成一份 API 集成测试计划"}'

# 4. 运行多 Agent 协作团队
curl -X POST http://127.0.0.1/platform/rpc/v1/team.run \
  -H "Authorization: Bearer $APEX_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"team_id":"my-team","goal":"执行安全代码审查并输出修复建议"}'

# 5. OpenAI 兼容接口调用
curl -X POST http://127.0.0.1/platform/v1/chat/completions \
  -H "Authorization: Bearer $APEX_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"task:my-agent","user":"user-42","messages":[{"role":"user","content":"总结仓库架构"}]}'
```

### Go SDK

```go
import "github.com/NeverTeaser/apex/pkg/sdk"

client := sdk.New("http://127.0.0.1/platform", sdk.WithAPIKey(os.Getenv("APEX_API_KEY")))
res, err := client.InvokeTask(ctx, "my-agent", sdk.InvokeRequest{
    Message:   "分析当前仓库的目录结构",
    SessionID: "default",
}, sdk.ForEndUser("user-42"))
```

### TypeScript SDK

```ts
import { ApexClient } from '@apex-agent/sdk';

const client = new ApexClient({
  baseUrl: 'http://127.0.0.1/platform',
  apiKey: process.env.APEX_API_KEY!,
});

const res = await client.invokeTask(
  'my-agent',
  { message: '分析当前仓库的目录结构', session_id: 'default' },
  { endUserId: 'user-42' },
);
```

### Python SDK

```python
import os
from apex_sdk import ApexClient, InvokeRequest

client = ApexClient(
    base_url="http://127.0.0.1/platform",
    api_key=os.environ["APEX_API_KEY"],
)

res = client.invoke_task(
    "my-agent",
    InvokeRequest(message="分析当前仓库的目录结构", session_id="default"),
    end_user_id="user-42",
)
```

---

## 文档与示例

- [部署与配置指南](docs/DEPLOYMENT.md) · [平滑更新与零中断运维指南](docs/GRACEFUL_UPDATES.md) · [项目目录与模块说明](docs/PROJECT_STRUCTURE.md) · [沙箱密度与内存压测报告](docs/BENCHMARK_REPORT.md) · [自定义 Agent 运行时接入规范](docs/AGENT_SPEC.md)
- 交互式文档：`/rpc/v1/docs`，OpenAPI 3.1 规范：`/rpc/v1/openapi.json`
- [Go SDK](pkg/sdk) · [TypeScript SDK](sdk/ts/README.md) · [Python SDK](sdk/python/README.md)
- [Go 自定义 Agent 示例](examples/custom-agent-go) · [Python 自定义 Agent 示例](examples/custom-agent-py)

---

## 贡献指南、安全与协议

- [贡献指南](CONTRIBUTING.md) · [安全策略](SECURITY.md) · [第三方组件声明](NOTICE)
- 本项目基于 Apache License 2.0 协议开源，详见 [LICENSE](LICENSE)。
