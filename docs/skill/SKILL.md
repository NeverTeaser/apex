---
name: apex-cloud-agent
description: >-
  Guide developers through developing, configuring, and integrating Agents on
  the Apex Cloud Agent platform. Use when creating or configuring Apex Cloud
  Agents, binding models, egress gateways, workspaces, MCP servers,
  skills, env profiles, or memories, onboarding custom ACP or cli-json runtimes,
  integrating business backends via Action JSON-RPC v1, Go/TypeScript/Python
  SDKs, OpenAI-compatible API, A2A v1.0.0, SSE streaming, end-user isolation,
  async Webhooks, HITL approvals, inbound Cron/Git/IM triggers, or multi-agent
  teams.
---

# Apex Cloud Agent 开发与业务接入指南

本技能覆盖两条完整链路：在 Apex Cloud 平台开发与托管 Agent，以及将外部业务系统接入 Apex Cloud Agent 执行能力。

## 核心原则：实时契约优先

平台迭代频繁，新增字段与参数枚举随时可能变化。本技能只保留稳定的架构模型、集成步骤与安全边界，**所有接口字段、可选参数、枚举档位与运行时规范一律从目标环境实时获取，禁止依赖静态参数表或臆测字段名**。

实时发现入口：

- `GET {BASE_URL}/rpc/v1/catalog`：实时获取全部 RPC 方法名、权限范围与流式标识，公开可读。
- `GET {BASE_URL}/rpc/v1/openapi.json?lang=zh`：实时获取每个接口的完整字段类型、必填项、参数中文说明、可选枚举值与请求示例，公开可读。
- `POST {BASE_URL}/rpc/v1/system.spec`：实时获取当前版本的自定义运行时规范文档，公开可读。
- `POST {BASE_URL}/rpc/v1/template.list` 与 `POST /rpc/v1/system.info`：实时获取当前环境已注册的运行时模板与平台默认配置。

## 1. 先确定接入路径

| 需求类型 | 推荐方案 | 参考文档 |
| :--- | :--- | :--- |
| 配置托管 Agent、模型、网关、工作区、MCP、Skills、记忆 | 默认 `builtin-react` 按需沙箱 Harness | [references/agent-setup-and-runtimes.md](./references/agent-setup-and-runtimes.md) |
| 托管第三方 Coding Agent 或自研脚本镜像 | `acp` 协议或 `cli-json` 契约 | [references/agent-setup-and-runtimes.md](./references/agent-setup-and-runtimes.md) |
| 业务后端深度集成调用、流式对话、产物、会话工作台 | Action JSON-RPC v1 或 Go / TS / Python SDK | [references/api-and-sdk.md](./references/api-and-sdk.md) |
| 复用现有 OpenAI 客户端或低代码编排平台 | `/v1/models` 与 `/v1/chat/completions` | [references/api-and-sdk.md](./references/api-and-sdk.md) |
| 跨平台智能体互联 | A2A v1.0.0 JSON-RPC 与 Agent Card | [references/api-and-sdk.md](./references/api-and-sdk.md) |
| 终端用户隔离、异步回调、人工审批、定时或 Git/IM 触发、多 Agent 协作 | `end_user_id`、Webhook 验签、HITL、Triggers、Teams | [references/events-hitl-and-production.md](./references/events-hitl-and-production.md) |

## 2. 连通性预检与动态拉取契约

动手编写任何调用代码或配置请求体前，先执行探针脚本确认服务状态并拉取最新参数定义：

```bash
export APEX_BASE_URL="https://apex.example.com/platform"
export APEX_API_KEY="kak_..."
export APEX_TENANT="default"
PROBE="python3 .agents/skills/apex-cloud-agent/scripts/cloud_agent_probe.py"

# 1. 检查服务就绪状态
$PROBE health

# 2. 按域查看最新 RPC 方法目录
$PROBE catalog agent

# 3. 实时查看任意方法的最新字段、类型、可选枚举与示例
$PROBE describe model.upsert agent.create

# 4. 按关键词检索全量接口的新增字段，例如思考强度、快照或挂载
$PROBE search reasoning

# 5. 校验 API Key 身份与当前环境可用运行时模板
$PROBE whoami
$PROBE runtimes
```

默认生产地址为 `https://apex.example.com/platform`。对接测试或本地环境时，通过 `APEX_BASE_URL` 或 `--base-url` 覆盖为对应环境根路径，包含 `/platform` 子路径且不带末尾斜杠。

## 3. 在 Apex Cloud 开发与配置 Agent

遵循四实体解耦模型：先独立准备模型、运行环境与能力资产，再组装为 Agent 与会话。构造每一步请求前，先用 `$PROBE describe <method>` 核对最新字段。

### 步骤一：配置模型并探测连通性

1. 运行 `$PROBE describe model.upsert model.test gateway.upsert` 获取最新配置参数与支持枚举。
2. 调用 `POST /rpc/v1/model.upsert` 注册模型，平台自动将真实密钥写入 K8s Secret，沙箱内不保存明文密钥。
3. 调用 `POST /rpc/v1/model.test` 验证模型连通性、凭据与响应延迟。
4. 如需访问私有 Git、企业内网 API 或额外域名，调用 `POST /rpc/v1/gateway.upsert` 配置出网白名单与鉴权头注入。

### 步骤二：准备可选的运行环境与能力资产

按需配置以下资产，具体参数一律以实时 OpenAPI 为准：

1. **运行环境与工作区**：如需代码库或本地文件包，可先调用 `POST /rpc/v1/files/workspaces/upload` 上传文件，再结合 `$PROBE describe workspace.create` 创建预热工作区。
2. **MCP 工具**：结合 `$PROBE describe mcp.upsert mcp.discover` 注册服务并探测工具列表，收敛允许调用的工具白名单。
3. **Skills 技能**：调用 `POST /rpc/v1/skill.upsert` 保存 Markdown 技能，或调用 `POST /rpc/v1/files/skills/upload-zip` 上传技能 Zip 包。
4. **环境变量组与记忆文档**：结合 `$PROBE describe envProfile.upsert memory.save` 配置可复用环境变量组和 Markdown 记忆。

### 步骤三：创建 Agent 实例

1. **默认托管方式**：运行 `$PROBE describe agent.create` 核对最新字段，调用 `POST /rpc/v1/agent.create` 并使用 `runner: "builtin-react"`。该模式在控制面运行主循环，仅在调用沙箱工具时按需拉起或复用 gVisor 沙箱。
2. **自定义运行时接入**：先运行 `$PROBE spec` 拉取平台最新自定义运行时规范，并运行 `$PROBE describe template.register` 确认模板字段，通过 `POST /rpc/v1/template.register` 注册 `acp` 或 `cli-json` 模板后再创建 Agent。外部运行时要求租户 `developer` 或平台 `admin` 角色。
3. **工具安全边界**：结合实时 schema 中的工具预设与权限字段，对高危工具配置审批或拒绝策略，避免生产环境默认无审批放行。

### 步骤四：配置会话与冒烟验证

1. 运行 `$PROBE describe session.create session.configure` 查看会话级动态绑定字段，按需为会话配置工作区、记忆、环境变量组、沙箱隔离模式、提示词追加或覆盖模式以及子 Agent 范围。会话级子 Agent 仅支持在 Agent 已开启协作的前提下收窄白名单或关闭，不支持越权开启。
2. 运行探针脚本完成端到端冒烟验证：

```bash
$PROBE smoke \
  --task my-agent \
  --session smoke-check \
  --end-user user-42 \
  --message "检查工作区并将摘要写入 /workspace/outputs/summary.md"
```

确认返回状态正常、回答完整，涉及文件产出时在 `artifacts` 中包含有效 `download_path`。

## 4. 外部业务系统接入步骤

### 步骤一：按最小权限签发服务端 API Key

1. 运行 `$PROBE describe apiKey.create`，通过 `POST /rpc/v1/apiKey.create` 签发专用 Key。生产业务后端仅授予 `scopes: ["invoke"]`，并绑定目标 `tenant_id` 与 `allowed_agents`。
2. 严禁将 `APEX_API_KEY` 暴露给浏览器或移动端；所有请求经业务后端 BFF 代理。

### 步骤二：选择调用协议并实现主链路

1. **Action JSON-RPC v1 或官方 SDK**：统一请求 `POST /rpc/v1/{domain}.{action}`，响应信封为 `{"ok": true, "request_id": "...", "data": ...}` 或 `{"ok": false, "error": {"code", "message"}}`。新增字段可直接通过 SDK 的通用 `CallRPC` / `callRpc` / `call_rpc` 透传，无需等待 SDK 封装升级。
2. **多模态输入与结构化输出**：通过 `POST /rpc/v1/files/upload` 上传 PNG、JPEG、WebP、GIF 图片或 PDF 文档，将返回的 `key` 传入 `agent.invoke`、`agent.invokeStream` 的 `attachments` 字段，并可结合 `response_format` 指定 `json_object` 或 `json_schema` 输出。
3. **SSE 流式调用**：调用 `POST /rpc/v1/agent.invokeStream` 渲染实时过程事件；断线后调用 `POST /rpc/v1/run.stream` 携带 `after_seq` 续订。
3. **异步回调**：调用 `POST /rpc/v1/agent.invoke` 并开启异步回调，或配置租户级 Webhook 订阅，接收端必须校验 HMAC-SHA256 签名。
4. **OpenAI 兼容或 A2A v1.0.0**：分别对接 `/v1/chat/completions` 与 `/a2a/{tenant}/{slug}`，详见 [references/api-and-sdk.md](./references/api-and-sdk.md)。

### 步骤三：终端用户隔离、审批与事件自动化

1. 后端代理多名终端用户时，每次请求携带 `X-End-User-Id` 请求头或 RPC 体 `end_user_id`，OpenAI 接口使用 `user` 字段，并透传 `X-Trace-Id`。
2. 需要 HITL 人工审批、出站 Webhook、入站 Cron/Git/IM 触发器、会话快照工作台或团队协作时，结合 `$PROBE describe approval.decide webhook.upsert trigger.upsert session.snapshot team.run` 与 [references/events-hitl-and-production.md](./references/events-hitl-and-production.md) 实现。

## 5. 上线前验收标准

1. `$PROBE health` 返回就绪，且生产 API Key 已限定 `invoke` 权限、目标租户与 `allowed_agents`。
2. `$PROBE describe` 核对过全部已调用接口的实时参数，未硬编码废弃字段或未校验的枚举值。
3. `model.test` 探针通过，业务代码与沙箱镜像中未硬编码任何真实模型密钥或第三方凭据。
4. 使用两个不同 `end_user_id` 调用同一 `task` 与同一 `session_id`，确认双方会话历史与用量统计完全隔离。
5. 如启用 Webhook 或异步回调，使用 `$PROBE verify-webhook` 验证 HMAC-SHA256 签名逻辑无误。
6. 如启用高危工具审批，已验证从暂停审批到 `approval.decide` 放行与拒绝的完整闭环。
