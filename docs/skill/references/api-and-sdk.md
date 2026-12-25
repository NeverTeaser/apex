# Action JSON-RPC、SDK、OpenAI 与 A2A 接入手册

本文档说明外部业务系统接入 Apex Cloud Agent 的稳定协议契约与调用骨架。各 RPC 方法的完整输入输出字段与最新可选参数，一律通过实时 OpenAPI 端点或 `cloud_agent_probe.py describe` 获取。

## 1. 鉴权、租户与通用请求头

| 请求头 | 必填 | 说明 |
| :--- | :--- | :--- |
| `Authorization` | 是 | 格式为 `Bearer <APEX_API_KEY>` |
| `X-Tenant-ID` | 否 | 目标租户空间；API Key 若已绑定租户则只能访问该租户 |
| `X-End-User-Id` | 否 | 终端用户标识，仅 API Key 后端代理调用允许传入，自动隔离会话与账单 |
| `X-Trace-Id` | 否 | 业务侧链路追踪 ID，透传至 `run.trace` 与观测系统 |

在 Action JSON-RPC v1 请求体中，也可以直接传 `tenant`、`atespace` 与 `end_user_id`；与请求头冲突时返回 `403 forbidden`。

API Key 权限范围 `scopes`：

- `invoke`：仅允许调用 Agent、团队、会话、运行记录、记忆读取、产物下载、OpenAI 与 A2A 接口。生产业务后端优先使用该权限。
- `manage` 或 `*`：允许管理模型、网关、工作区、Agent、模板、Webhook、Trigger 与 API Key。

## 2. Action JSON-RPC v1 协议契约

### 2.1 统一入口与实时发现

- 业务调用入口：`POST {BASE_URL}/rpc/v1/{domain}.{action}`，JSON 请求体上限 8 MiB。
- 非流式成功信封：`{"ok": true, "request_id": "...", "data": ...}`
- 非流式失败信封：`{"ok": false, "request_id": "...", "error": {"code": "...", "message": "..."}}`
- 实时方法目录：`GET {BASE_URL}/rpc/v1/catalog`
- 实时 OpenAPI 3.1：`GET {BASE_URL}/rpc/v1/openapi.json?lang=zh` 或 `lang=en`
- 交互式文档页面：`GET {BASE_URL}/rpc/v1/docs`

实时查询命令：

```bash
PROBE="python3 .agents/skills/apex-cloud-agent/scripts/cloud_agent_probe.py"
$PROBE catalog
$PROBE describe agent.invoke agent.invokeStream run.stream --include-output
$PROBE search <keyword>
```

常见错误码：`invalid_argument`、`unauthorized`、`forbidden`、`not_found`、`conflict`、`rate_limited`、`quota_exceeded`、`timeout`、`unavailable`、`upstream_error`、`internal_error`。遇到 `rate_limited` 时遵循 `Retry-After` 响应头退避重试。

### 2.2 能力域速览

- `agent`：实例生命周期管理与同步、异步、流式调用。
- `session`：会话创建、动态配置、上下文压缩、消息历史、快照与工作区文件浏览。
- `run`：运行列表、详情、链路树、SSE 断线续订、取消与统计账单。
- `approval`：HITL 工具审批列表与放行或拒绝决策。
- `artifact`：产物清单与删除。
- `memory`：记忆文档增删改查、版本回滚与异步 Dreaming 提炼。
- `team`：多 Agent 协作团队编排、运行与共享消息板。
- `trigger` / `webhook`：入站自动化触发器与出站回调投递管理。
- `model` / `gateway` / `workspace` / `mcp` / `skill` / `envProfile` / `template` / `apiKey` / `system`：平台资产与运行时配置。

### 2.3 同步、异步与流式调用骨架

同步调用：

```bash
curl -sS -X POST "$APEX_BASE_URL/rpc/v1/agent.invoke" \
  -H "Authorization: Bearer $APEX_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "task": "order-analyst",
    "session_id": "default",
    "end_user_id": "user-42",
    "message": "分析最近 7 天订单异常并写入 /workspace/outputs/report.md"
  }'
```

异步提交：在 `agent.invoke` 请求体中传 `async: true` 与 `callback_url`、`callback_secret`，完整字段先运行 `$PROBE describe agent.invoke` 确认。

SSE 流式调用与断线续订：

```bash
curl -N -sS -X POST "$APEX_BASE_URL/rpc/v1/agent.invokeStream" \
  -H "Authorization: Bearer $APEX_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"task":"order-analyst","session_id":"default","end_user_id":"user-42","message":"总结仓库结构"}'

# 网络中断后，携带已收到的最大 seq 从 run.stream 续订
curl -N -sS -X POST "$APEX_BASE_URL/rpc/v1/run.stream" \
  -H "Authorization: Bearer $APEX_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"id":"req-...","after_seq":12}'
```

核心 SSE 事件类型：`status`、`run_started`、`thinking`、`tool_call`、`tool_output`、`tool_result`、`delta`、`artifact`、`approval_req`、`done`、`error`。

## 3. 二进制文件上传与产物下载

文件传输使用标准 HTTP Multipart 与 GET 端点，复用同一套 `Authorization` 与 `X-Tenant-ID` 认证：

- **上传多模态输入文件**：`POST {BASE_URL}/rpc/v1/files/upload`，字段 `file` 与可选 `task`，支持 PNG、JPEG、WebP、GIF 图片与 PDF 文档，图片上限 10 MiB、PDF 上限 20 MiB，`invoke` 权限 API Key 可直接调用。返回的 `key` 可传入 `agent.invoke`、`agent.invokeStream` 的 `attachments` 字段，或在多模态模型与沙箱 `/workspace/inputs/` 中直接读取。
- **下载产物**：`GET {BASE_URL}/rpc/v1/files/artifacts/download?key=<artifact_key>`。浏览器安全预览追加 `&inline=1`，服务端自动返回 `Content-Security-Policy: sandbox` 与 `X-Content-Type-Options: nosniff`。
- **上传工作区文件包**：`POST {BASE_URL}/rpc/v1/files/workspaces/upload`，字段 `files`、`paths`、`extract_archives`，上限 100 MiB。
- **上传技能 Zip 包**：`POST {BASE_URL}/rpc/v1/files/skills/upload-zip`，文件字段 `file`，上限 50 MiB。
- **上传 Markdown 记忆**：`POST {BASE_URL}/rpc/v1/files/memories/upload`，文件字段 `file`，上限 512 KB。

## 4. 官方零依赖 SDK 接入

三语言 SDK 均无第三方运行时依赖。当平台新增接口或请求字段时，除强类型封装方法外，可直接使用通用 `CallRPC` / `callRpc` / `call_rpc` 透传实时 OpenAPI 定义的 JSON 参数，无需等待 SDK 发版。

### 4.1 Go SDK

源码位于仓库 `pkg/sdk`，导入路径 `github.com/NeverTeaser/apex/pkg/sdk`。

```go
client := sdk.New(
    os.Getenv("APEX_BASE_URL"),
    sdk.WithAPIKey(os.Getenv("APEX_API_KEY")),
    sdk.WithTenant("default"),
)

res, err := client.InvokeTask(ctx, "order-analyst", sdk.InvokeRequest{
    Message:   "生成周报并写入 /workspace/outputs/weekly.md",
    SessionID: "chat-1",
}, sdk.ForEndUser("user-42"), sdk.WithTraceID("trc-1001"))

// 透传任意实时 RPC 方法与新增字段
var out map[string]any
err = client.CallRPC(ctx, "model.upsert", payload, &out)
```

### 4.2 TypeScript SDK

源码位于仓库 `sdk/ts`，包名 `@apex-agent/sdk`，兼容 Node 20+、Deno、Bun 与 Edge 运行时。

```ts
import { ApexClient } from '@apex-agent/sdk';

const client = new ApexClient({
  baseUrl: process.env.APEX_BASE_URL!,
  apiKey: process.env.APEX_API_KEY!,
  tenantId: 'default',
});

for await (const ev of client.streamChat(
  'order-analyst',
  { message: '分析当前代码结构', session_id: 'chat-1' },
  { endUserId: 'user-42' },
)) {
  if (ev.event === 'delta') process.stdout.write(ev.content ?? '');
}

// 透传任意实时 RPC 方法与新增字段
const saved = await client.callRpc('model.upsert', payload);
```

### 4.3 Python SDK

源码位于仓库 `sdk/python`，模块名 `apex_sdk`，仅依赖 Python 3.9+ 标准库，同时提供同步 `ApexClient` 与异步 `AsyncApexClient`。在 `InvokeRequest` 和 `RunTeamRequest` 中用 `async_mode=True` 对应 JSON 字段 `"async": true`。

```python
import os
from apex_sdk import ApexClient, InvokeRequest

with ApexClient(
    base_url=os.environ["APEX_BASE_URL"],
    api_key=os.environ["APEX_API_KEY"],
    tenant_id="default",
) as client:
    res = client.invoke_task(
        "order-analyst",
        InvokeRequest(message="分析订单趋势", session_id="chat-1"),
        end_user_id="user-42",
    )
    # 透传任意实时 RPC 方法与新增字段
    saved = client.call_rpc("model.upsert", payload)
```

## 5. OpenAI 兼容接口

适用于已有 OpenAI SDK、LangChain、Dify 或对话前端的零改造接入：

- 模型列表：`GET {BASE_URL}/v1/models`
- 对话补全：`POST {BASE_URL}/v1/chat/completions`

关键映射规则：

- `model` 填 `task:<agent-name>` 或 `<agent-name>`。
- `user` 字段在 API Key 后端调用下自动映射为 `end_user_id`。
- 传入顶层 `session_id`、请求头 `X-Session-Id` 或 `metadata.session_id` 进入有状态会话模式，仅取最新一条 `user` 消息追加；未传时按无状态客户端保留完整 `messages[]`。
- 支持多模态消息块 `image_url`、`input_image`、`file`、`input_file` 与 `artifact`，以及顶层 `response_format` 结构化输出约束，可选 `text`、`json_object` 或 `json_schema`。
- 设置 `stream: true` 开启流式输出，设置 `stream_options.include_usage: true` 返回用量。

## 6. A2A v1.0.0 协议接入

适用于跨平台 Agent 发现与互调：

- Agent Card 发现：`GET {BASE_URL}/a2a/{tenant}/{slug}/.well-known/agent-card.json`
- JSON-RPC 2.0 端点：`POST {BASE_URL}/a2a/{tenant}/{slug}`
- 请求头需携带 `A2A-Version: 1.0` 与 `Authorization: Bearer <API_KEY>`。
- 支持方法：`SendMessage`、`SendStreamingMessage`、`GetTask`、`SubscribeToTask`、`CancelTask`。
- 跨实例级联调用内置 3 跳上限保护。
