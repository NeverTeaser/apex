# Agent 配置与自定义运行时手册

本文档说明 Apex Cloud 的核心架构模型、配置顺序与自定义运行时接入契约。所有接口的具体请求字段、新增参数与枚举档位均以实时 OpenAPI 文档为准，不在此处硬编码完整字段表。

## 1. 四实体解耦模型

Apex Cloud 将 Agent 身份与运行环境分离，支持跨项目和跨用户动态组合：

- **Agent**：定义身份、系统提示词、模型绑定、工具策略、Skills、MCP 与协作白名单。
- **Workspace 运行环境**：定义沙箱镜像、资源配额、Git 仓库、上传文件包、初始化命令、启动脚本、数据卷挂载与 `agents_md`。
- **EnvProfile 环境变量组**：集中托管普通变量与加密凭据，可挂载至 Agent、Workspace、Session 或 Trigger。
- **Session 会话**：承载多轮对话历史、记忆挂载、临时工作区与环境变量覆盖、沙箱隔离级别与工作区快照。

## 2. 运行时双轨模型

查询当前环境已启用的全部内置与自定义运行时模板：

```bash
python3 .agents/skills/apex-cloud-agent/scripts/cloud_agent_probe.py runtimes
```

两类核心托管轨道：

- **默认控制面 Harness**：`runner: "builtin-react"`。主循环在控制面无状态执行，仅在调用沙箱工具时按需拉起或复用 gVisor 沙箱，支持热池复用、上下文压缩、工具审批与工作区快照，租户成员均可使用。
- **开发者外部运行时**：包括 `acp`、`omp`、`pi` 与 `cli-json`，需要租户 `developer` 或平台 `admin` 角色。其中 `acp` 通过 stdio JSON-RPC 2.0 零适配托管标准 Coding Agent，`cli-json` 通过环境变量与 stdout JSONL 接入任意自研脚本或镜像。

## 3. 配置顺序与实时 Schema 查法

按以下顺序组装平台资源，每一步先通过 `describe` 拉取目标环境当前生效的参数定义：

```bash
PROBE="python3 .agents/skills/apex-cloud-agent/scripts/cloud_agent_probe.py"

# 1. 模型与出网网关
$PROBE describe model.upsert model.test gateway.upsert

# 2. 运行环境与能力资产
$PROBE describe workspace.create mcp.upsert mcp.discover skill.upsert envProfile.upsert memory.save

# 3. Agent 实例与会话配置
$PROBE describe agent.create session.create session.configure
```

遇到新增配置项如思考强度、隔离策略或工具权限选项时，可用 `$PROBE search <关键词>` 快速定位受影响的方法及实时枚举说明。

### 3.1 模型与出网网关要点

- 调用 `POST /rpc/v1/model.upsert` 写入模型配置后，真实 `api_key` 仅存入 K8s Secret，沙箱内永远只拿到占位符 `"placeholder"`，由出网网关在沙箱外透明注入鉴权头。
- 每次新增或修改模型配置后，必须调用 `POST /rpc/v1/model.test` 验证连通性、鉴权头模式与首字延迟。
- 如沙箱需要访问企业内网 API、私有 Git 或自定义域名，通过 `POST /rpc/v1/gateway.upsert` 配置白名单与凭证注入，不要在沙箱代码内硬编码密钥。

最小模型注册骨架，其余可选参数先以 `$PROBE describe model.upsert` 核对：

```json
{
  "name": "my-model",
  "base_url": "https://api.openai.com/v1",
  "model_id": "gpt-4o",
  "api_key": "sk-..."
}
```

### 3.2 运行环境与能力资产要点

- **本地文件打包入工作区**：先调用 `POST /rpc/v1/files/workspaces/upload` 上传，表单字段为 `files`、`paths`、`extract_archives`，单次上限 100 MiB；将返回的 bundle 对象传入 `workspace.create`。
- **数据卷对象受控浏览**：绑定对象存储挂载后，可通过 `POST /rpc/v1/workspace.listMountObjects` 由控制面按租户前缀列举对象，沙箱无需持有存储密钥。
- **MCP 工具收敛**：通过 `mcp.upsert` 注册后先调用 `mcp.discover` 获取真实工具名，再配置白名单；HTTP/SSE MCP 的鉴权头由控制面代理在沙箱外注入。
- **技能与记忆上传**：
  - 技能 Zip 包走 `POST /rpc/v1/files/skills/upload-zip`，文件字段名为 `file`，上限 50 MiB。
  - Markdown 记忆走 `POST /rpc/v1/files/memories/upload`，文件字段名为 `file`，上限 512 KB；支持 `memory.versions`、`memory.rollback` 与 `memory.dream` 异步会话提炼。

### 3.3 创建 Agent 与会话要点

最小 Agent 创建骨架，扩展参数如工具预设、权限矩阵、推理配置、Skills 与 MCP 绑定一律先执行 `$PROBE describe agent.create` 获取精确字段名：

```json
{
  "name": "order-analyst",
  "runner": "builtin-react",
  "model_config_id": "my-model",
  "gateway_name": "platform-ai-gw",
  "system_prompt": "你是业务分析工程师，最终交付物写入 /workspace/outputs/。"
}
```

安全与成本实践：

- 生产环境对执行命令或写变更类工具配置审批或白名单，避免默认全放行。
- 不同任务或不同用户需要独立文件系统时，通过 `session.create` 或 `session.configure` 配置会话级工作区绑定与隔离模式，字段定义以 `$PROBE describe session.configure` 为准。

## 4. 自定义运行时开发与接入

动手前先直接从运行中的平台拉取最新自定义运行时规范与模板注册 Schema：

```bash
PROBE="python3 .agents/skills/apex-cloud-agent/scripts/cloud_agent_probe.py"
$PROBE spec
$PROBE describe template.register
```

### 4.1 两种核心接入协议

- **ACP v1 协议**：适合 OpenCode、Gemini CLI、Claude Code ACP、Codex ACP、Goose 等标准 Coding Agent。将目标 CLI 打入基于 `ax-runner` 的 Linux amd64 镜像即可，无需打入 `agent-bridge`，注册 `base_runner: "acp"` 后自动获得长驻会话、休眠恢复、流事件映射、MCP 代理、Skills 注入与 HITL 权限审批。
- **`cli-json` 最小契约**：适合自研 Go、Python、Node.js 或 Shell Agent。进程以 `/workspace` 为工作目录，读取环境变量 `AGENT_PROMPT`、`AX_SESSION_ID`、`AGENT_SESSION_ID`、`AI_BASE_URL`、`AI_MODEL`、`AI_API_PROTOCOL`、`OPENAI_API_KEY`、`ANTHROPIC_API_KEY`，向 stdout 逐行输出 JSONL 并立即 flush；退出码为 `0` 表示成功，非 `0` 时 `stderr` 作为错误信息返回。

### 4.2 沙箱固定目录约定

- `/workspace/outputs/`：用户交付产物目录，每轮结束后按 SHA256 增量同步至对象存储并在 `artifacts` 中返回下载路径。
- `/workspace/.state/`：多轮私有状态目录，休眠保留且不混入产物列表。
- `/workspace/.ax/`：平台内部保留目录，禁止修改。

### 4.3 四种模板注册方式

通过 `POST /rpc/v1/template.register` 注册，具体字段以 `$PROBE describe template.register` 为准：

1. **ACP 协议**：指定 `base_runner: "acp"`、`image` 与启动 `command`。
2. **基于内置引擎免代码定制**：指定 `base_runner` 为内置引擎并预绑定提示词、MCP 与 Skills。
3. **免构建脚本模板**：指定 `base_runner: "cli-json"`、启动命令与内联 `files`。
4. **自定义镜像模板**：基于 Linux amd64 镜像打入可执行文件且不覆盖容器入口，指定 `base_runner: "cli-json"`、`image` 与 `command`。

仓库参考实现：

- Go 示例：`examples/custom-agent-go/main.go`
- Python 示例：`examples/custom-agent-py/agent.py`
