# Apex 自定义 Agent 开发与接入规范（v1）

使用 **ACP 标准协议** 或 **Go / Python / Node.js / Shell** 将任意 Coding Agent / 自定义 Agent 注册到 **Apex** 后，自动获得：gVisor 强隔离沙箱、零明文密钥出网网关（沙箱内仅见 `"placeholder"`）、多协议模型路由（`openai-completions` / `anthropic-messages` / `openai-responses`）、双模式 API（同步 `/invoke` + 流式 SSE `/chat`）、`Suspend/Resume` 休眠唤醒、HITL 工具审批及 MinIO 产物持久化。

## 一、ACP 协议零适配接入（推荐 · OpenCode / Gemini CLI / Claude Code ACP 等）

Apex 内置通用 **ACP v1 (Agent Client Protocol, stdio JSON-RPC 2.0)** Runner（`base_runner: "acp"`）。任何实现 ACP 标准的 Coding Agent **无需修改 `agent-bridge` 一行代码**，只需将 CLI 打包进镜像并在平台注册模板即可接入：

- **免改 Bridge 支持能力**：
  - 长驻子进程 + `initialize` 能力协商；
  - `session/new` 与 `session/load` 会话 ID 持久化至 `/workspace/.ax/acp-sessions/`，沙箱休眠/唤醒后自动恢复上下文；
  - `session/update` 实时流式映射到 Apex 事件（`agent_thought_chunk` → 思考过程、`tool_call` / `tool_call_update` → 工具调用与结果、`agent_message_chunk` → 文本流、`usage_update` / `session/prompt.usage` → Token 账单统计）；
  - `session/request_permission` 反向请求自动接管（无审批策略时在无头沙箱内自动放行，配置 `approval_tools` 时无缝触发 Apex HITL 人工审批）；
  - 平台 MCP 服务自动通过 `mcpServers` 注入（HTTP/SSE 零明文控制面代理 + 本地 `allowed_tools` 权限过滤代理，开启多智能体协作时自动注入 `ax-hub` MCP），Skills 自动物化至 `/workspace/.ax/acp-skills/`（`AX_SKILLS_DIR`）并安全软链同步至业界通用目录 `/workspace/.agents/skills/`（保留仓库自有 Skill 不覆盖）；
  - 自动持久化 `XDG_*` 状态至 `/workspace/.ax/xdg-*`，为 OpenCode 自动生成零明文网关配置 `OPENCODE_CONFIG_CONTENT`，并在 `x-api-key` 网关模式下由本地代理自动归一化认证头；
  - `fs/read_text_file` 与 `fs/write_text_file` 严格限制在 `/workspace` 目录内防越界；
  - 客户端中断时自动发送 `session/cancel`。

### 示例：30 秒接入 OpenCode (`opencode acp`)

1. 构建包含 `opencode` 的沙箱镜像并推送至内置仓库（无需打入 `agent-bridge`，启动时自动从控制面注入）：

```dockerfile
FROM ghcr.io/google/ax/ax-runner@sha256:0937ebe5ad2d8db6bb25e88ded44d2d65de1b1bd8f0a9a97c6bb3787407d9947
# 安装 opencode（或任意支持 ACP 的 CLI，如 gemini / claude-code-acp / goose）
RUN curl -fsSL https://opencode.ai/install | bash && mv /root/.opencode/bin/opencode /usr/local/bin/opencode
```

2. 在控制台「自定义 Agent → + 注册」选择 **「ACP 协议」**（或调用 `POST /rpc/v1/template.create`）：

```json
{
  "id": "opencode",
  "name": "OpenCode ACP",
  "base_runner": "acp",
  "command": "opencode acp",
  "image": "ghcr.io/example/opencode@sha256:<digest>"
}
```

> 同样方式可直接接入 `gemini --experimental-acp`、`claude-code-acp`、`codex-acp`、`goose acp` 等所有标准 ACP Agent。

---

## 二、自定义 CLI / 脚本最小接入契约（`cli-json`）

### 1. 输入（工作目录 `/workspace` + 环境变量）

| 环境变量 | 说明 |
| :--- | :--- |
| `AGENT_PROMPT` / `AGENT_SESSION_ID` | 本轮用户输入文本 / 上轮返回的 `session_id`（首次为空） |
| `AI_BASE_URL` / `AI_MODEL` / `AI_API_PROTOCOL` | 模型网关地址 / 模型 ID / 协议（`openai-completions` 等） |
| `OPENAI_API_KEY` / `ANTHROPIC_API_KEY` | 固定 `"placeholder"`，直接放请求头，禁止硬编码真实密钥 |
| `AX_TASK_NAME` / `AX_ATESPACE` | 当前 Agent 实例名 / 租户空间（默认 `default`） |

### 2. 输出（Stdout 逐行 JSONL，flush 立即生效）

```json
{"type":"thinking","content":"正在分析需求..."}
{"type":"tool_call","tool":"sql_query","input":{"sql":"SELECT count(*) FROM orders"}}
{"type":"tool_result","tool":"sql_query","content":"{\"count\": 1280}","exit_code":0}
{"type":"delta","content":"查询完成，共有 **1280** 条记录。\n"}
{"type":"usage","model":"gpt-4o-mini","input_tokens":520,"output_tokens":128,"cache_read_tokens":200}
{"type":"session","session_id":"sess-001"}
```

- 非 JSON 普通行自动按 `delta` 转发（最简脚本直接 `print(...)` 即可）。
- 退出码 `0` 表示成功；非 `0` 时 `stderr` 作为错误信息返回。

### 3. 目录约定

- `/workspace/outputs/`：用户交付产物，本轮结束后按 SHA256 增量同步至 MinIO 并在 `artifacts` 返回下载链接。
- `/workspace/.state/`：多轮私有状态（休眠保留，不混入产物）。**禁止修改 `/workspace/.ax/`**。

## 三、四种注册方式

1. **ACP 协议（推荐接入第三方 Coding Agent）**：在「自定义 Agent → + 注册」选 `ACP 协议`，填写包含目标 CLI 的不可变 `@sha256:...` 镜像、启动命令（如 `opencode acp`）并可选绑定 MCP 与 Skills。
2. **定制内置引擎模板（免代码）**：选 `基于内置引擎`（`builtin-react` / `OMP` / `Pi`），配置 System Prompt、MCP 与 `SKILL.md`。
3. **轻量脚本托管（免镜像）**：选 `脚本`，填写启动命令（如 `python3 /workspace/my_agent.py`）并粘贴脚本固化进模板快照。
4. **自定义容器镜像（`cli-json`）**：基于 Linux amd64 基础镜像打入二进制（勿覆盖入口），推送后填不可变 `@sha256:...` digest 与启动命令：

```dockerfile
FROM ghcr.io/google/ax/ax-runner@sha256:0937ebe5ad2d8db6bb25e88ded44d2d65de1b1bd8f0a9a97c6bb3787407d9947
COPY my-agent /usr/local/bin/my-agent
RUN chmod +x /usr/local/bin/my-agent
```

## 四、参考示例

- Go：`examples/custom-agent-go/main.go` ｜ Python：`examples/custom-agent-py/agent.py`
