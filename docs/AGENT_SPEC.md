# Apex 自定义运行时开发与接入规范

通过 **ACP 标准协议** 或 **Go / Python / Node.js / Shell** 将任意 Coding Agent 或自定义 Agent 注册到 **Apex** 后，可自动获得以下平台能力：gVisor 强隔离沙箱、零明文密钥出网网关、多协议模型路由、统一 Action JSON-RPC v1 / A2A v1.0 / OpenAI 兼容接口、`Suspend/Resume` 休眠唤醒、工具级权限矩阵与 HITL 人工审批、会话记忆挂载以及 MinIO 产物持久化。

## 一、ACP 协议零适配接入

Apex 内置通用 **ACP v1** 运行时 `base_runner: "acp"`，基于 stdio JSON-RPC 2.0 驱动任意实现 ACP 标准的 Coding Agent，如 OpenCode、Gemini CLI、Claude Code ACP、Codex ACP、Goose 等，无需修改 `agent-bridge` 代码：

- **长驻会话与休眠恢复**：长驻子进程完成 `initialize` 能力协商，`session/new` 与 `session/load` 会话 ID 持久化至 `/workspace/.ax/acp-sessions/`，沙箱休眠唤醒后自动恢复上下文。
- **实时流式事件映射**：`session/update` 自动映射为平台统一事件流，涵盖 `agent_thought_chunk`、`tool_call` / `tool_call_update`、`agent_message_chunk` 与 `usage_update` / `session/prompt.usage` 账单统计。
- **工具权限矩阵与 HITL 审批**：自动接管 `session/request_permission` 反向请求并按工具级 `allow / ask / deny` 策略执行：`allow` 在无头沙箱自动放行，`ask` 触发会话内人工审批并推送 `approval.requested` Webhook，`deny` 直接拒绝执行。
- **文件系统隔离与策略拦截**：`fs/read_text_file` 与 `fs/write_text_file` 严格限制在 `/workspace` 目录内防路径越界，同时受工具级 `deny` 策略约束。
- **MCP、Skills 与环境变量注入**：平台 MCP 服务通过零明文控制面代理与本地 `allowed_tools` 过滤代理注入 `mcpServers`，开启多 Agent 协作时自动注入 `ax-hub` MCP；Skills 物化至 `/workspace/.ax/acp-skills/` 并安全软链到 `/workspace/.agents/skills/`，不覆盖仓库自有 Skill；支持环境变量配置集自动注入。
- **运行状态与取消**：自动持久化 `XDG_*` 状态至 `/workspace/.ax/xdg-*`，为 OpenCode 自动生成零明文 `OPENCODE_CONFIG_CONTENT` 配置，在 `x-api-key` 网关模式下由本地代理归一化认证头，客户端中断时自动发送 `session/cancel`。

### 示例：快速接入 OpenCode

1. 构建包含目标 ACP CLI 的沙箱镜像并推送至镜像仓库，无需打入 `agent-bridge`，启动时由控制面自动注入：

```dockerfile
FROM ghcr.io/google/ax/ax-runner@sha256:0937ebe5ad2d8db6bb25e88ded44d2d65de1b1bd8f0a9a97c6bb3787407d9947
RUN curl -fsSL https://opencode.ai/install | bash && mv /root/.opencode/bin/opencode /usr/local/bin/opencode
```

2. 在控制台进入 **「运行环境 → 运行时 → 注册运行时」** 选择 **「ACP 协议」**，或调用 `POST /rpc/v1/template.register`：

```json
{
  "id": "opencode",
  "name": "OpenCode ACP",
  "base_runner": "acp",
  "command": "opencode acp",
  "image": "ghcr.io/example/opencode:v1"
}
```

同样方式可直接接入 `gemini --experimental-acp`、`claude-code-acp`、`codex-acp`、`goose acp` 等标准 ACP Agent。

---

## 二、自定义 CLI / 脚本最小接入契约：`cli-json`

### 1. 输入：工作目录 `/workspace` 与环境变量

| 环境变量 | 说明 |
| :--- | :--- |
| `AGENT_PROMPT` | 本轮用户输入文本，挂载会话记忆时自动前置记忆提示 |
| `AX_SESSION_ID` | 平台会话 ID |
| `AGENT_SESSION_ID` | 上轮脚本输出的 `session_id`，首次调用为空 |
| `AGENT_MODEL_OVERRIDE` | 本次调用覆盖的模型 ID，未指定时为空 |
| `AI_BASE_URL` / `AI_MODEL` / `AI_API_PROTOCOL` | 模型网关地址、模型 ID 与协议，支持 `openai-completions`、`anthropic-messages`、`openai-responses` |
| `OPENAI_API_KEY` / `ANTHROPIC_API_KEY` | 固定为 `"placeholder"`，由出网网关透明替换真实密钥，禁止硬编码密钥 |
| `AX_TASK_NAME` / `AX_ATESPACE` | 当前 Agent 实例名称与租户空间 |

### 2. 输出：Stdout 逐行 JSONL

```json
{"type":"thinking","content":"正在分析需求..."}
{"type":"tool_call","tool":"sql_query","input":{"sql":"SELECT count(*) FROM orders"}}
{"type":"tool_result","tool":"sql_query","content":"{\"count\": 1280}","exit_code":0}
{"type":"delta","content":"查询完成，共有 **1280** 条记录。\n"}
{"type":"usage","model":"gpt-4o-mini","input_tokens":520,"output_tokens":128,"cache_read_tokens":200}
{"type":"session","session_id":"sess-001"}
```

- 每行 JSON 需及时 flush 以便流式下发。
- 支持的事件类型：`thinking`、`tool_call` / `tool_use`、`tool_result`、`delta` / `text` / `assistant` / `result`、`usage`、`session`。
- 非 JSON 普通行自动按 `delta` 文本转发，最简脚本直接打印到 stdout 即可。
- 进程退出码为 `0` 表示成功；非 `0` 时将 `stderr` 作为错误信息返回。

### 3. 目录约定

- `/workspace/outputs/`：用户交付产物目录，每轮结束后按 SHA256 增量上传至 MinIO 并在 `artifacts` 中返回下载路径。
- `/workspace/.state/`：多轮私有状态目录，休眠保留且不会混入产物列表。
- `/workspace/.ax/`：平台内部保留目录，禁止修改。

---

## 三、四种注册方式

进入控制台 **「运行环境 → 运行时 → 注册运行时」**，或直接调用 `POST /rpc/v1/template.register`：

1. **ACP 协议**：适合接入第三方 Coding Agent。填写包含目标 CLI 的镜像地址与启动命令，可选绑定 MCP、Skills 与 System Prompt。镜像地址支持 `:tag` 或 `@sha256:<digest>`。
2. **基于内置引擎**：免代码定制。基于 `builtin-react`、`OMP` 或 `Pi` 引擎配置 System Prompt、MCP 与 Skills。
3. **脚本**：免构建镜像。填写启动命令并将脚本内容直接固化进运行时模板，如 `python3 /workspace/agent.py`。
4. **镜像**：`cli-json` 自定义镜像。基于 Linux amd64 基础镜像打入可执行文件且勿覆盖镜像入口，填写镜像地址与启动命令：

```dockerfile
FROM ghcr.io/google/ax/ax-runner@sha256:0937ebe5ad2d8db6bb25e88ded44d2d65de1b1bd8f0a9a97c6bb3787407d9947
COPY my-agent /usr/local/bin/my-agent
RUN chmod +x /usr/local/bin/my-agent
```

---

## 四、参考示例

- Go：`examples/custom-agent-go/main.go`
- Python：`examples/custom-agent-py/agent.py`
