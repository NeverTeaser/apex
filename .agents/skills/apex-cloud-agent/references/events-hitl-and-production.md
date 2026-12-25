# 多租户隔离、Webhook、HITL、触发器与生产验收手册

本文档覆盖 Apex Cloud Agent 生产环境中稳定的隔离模式、签名校验、人工审批、入站触发、云端工作台与协作实践。涉及具体 RPC 请求字段时，一律先运行 `cloud_agent_probe.py describe <method>` 获取实时定义。

## 1. BFF 代理与终端用户隔离模式

当外部业务门户拥有独立用户体系时，采用服务端 BFF 代理模式：

1. 业务前端只访问业务后端 BFF，由业务后端完成终端用户鉴权。
2. 业务后端统一持有租户级 `invoke` 权限的 `APEX_API_KEY`。
3. 后端每次调用注入 `X-End-User-Id` 请求头或 RPC 体 `end_user_id`。
4. 平台自动将同一 `session_id` 隔离到各终端用户独立空间，保证消息历史、记忆挂载与 `run.stats` 费用统计互不串扰。

## 2. 出站 Webhook 与签名验证

### 2.1 订阅方式

- 单次异步回调：调用 `agent.invoke` 或 `team.run` 时配置异步与回调地址，字段以 `$PROBE describe agent.invoke team.run` 为准。
- 租户级持久订阅：结合 `$PROBE describe webhook.upsert` 配置订阅，后台走 PostgreSQL Outbox 队列持久化重试，可通过 `webhook.deliveries` 查询并用 `webhook.replay` 重放。
- 事件类型：`run.completed`、`run.failed`、`run.canceled`、`approval.requested`、`webhook.ping`。

### 2.2 签名校验规范

平台出站回调请求实际携带以下协议请求头：

- `X-Apex-Event`：事件类型
- `X-Apex-Delivery`：投递 ID，用于幂等去重
- `X-Apex-Timestamp`：Unix 秒级时间戳
- `X-Apex-Signature-256`：签名值，格式为 `sha256=<hex>`

签名原文固定为 `{X-Apex-Timestamp}.{raw_http_body}`，使用配置密钥计算 HMAC-SHA256 十六进制摘要并加前缀 `sha256=`。接收端需同时校验时间戳防重放窗口并使用常量时间比较：

```python
import hashlib
import hmac

def verify_webhook_signature(secret: str, timestamp: str, raw_body: bytes, signature: str) -> bool:
    expected = "sha256=" + hmac.new(
        secret.encode("utf-8"),
        f"{timestamp}.".encode("utf-8") + raw_body,
        hashlib.sha256,
    ).hexdigest()
    return hmac.compare_digest(expected, signature)
```

本地验证签名逻辑：

```bash
python3 .agents/skills/apex-cloud-agent/scripts/cloud_agent_probe.py verify-webhook \
  --secret "$WEBHOOK_SECRET" \
  --timestamp "$TS" \
  --signature "$SIG" \
  --body-file payload.json
```

自定义回调头禁止覆盖 `Host`、`Content-Length` 及任何 `X-Apex-*` 开头请求头；回调地址禁止指向云元数据地址与链路本地地址。

## 3. HITL 人工审批闭环

当高危工具配置为需要审批时，运行会在工具调用前暂停：

1. **发现待审批请求**：流式调用监听 `approval_req` 事件；异步场景接收 `approval.requested` Webhook 或调用 `POST /rpc/v1/approval.list` 查询待处理审批单。
2. **提交审批决定**：业务侧完成人工审核后，先运行 `$PROBE describe approval.decide` 核对字段，再使用 `manage` 权限凭据调用 `POST /rpc/v1/approval.decide` 提交通过或拒绝决定。
3. **恢复执行**：通过后原运行自动继续执行，拒绝时向 Agent 返回拒绝原因。

## 4. 入站触发器接入

运行 `$PROBE describe trigger.upsert trigger.fire trigger.deliveries` 查看最新配置字段，通过 `POST /rpc/v1/trigger.upsert` 绑定目标 Agent 与可选运行环境。

### 4.1 触发入口与验签规则

| `kind` | 触发入口 | 签名或凭据校验方式 |
| :--- | :--- | :--- |
| `cron` | 平台调度器按表达式与时区触发 | 仅内部调度，不接受外部 HTTP 请求 |
| `webhook` | `POST {BASE_URL}/hooks/v1/{id}` | `X-Apex-Signature-256` 为 `sha256=HMAC_SHA256(secret, raw_body)`，或 `X-Apex-Secret` / `Authorization: Bearer <secret>` |
| `github` | `POST {BASE_URL}/hooks/v1/{id}` | `X-Hub-Signature-256` 校验 HMAC-SHA256 |
| `gitlab` | `POST {BASE_URL}/hooks/v1/{id}` | `X-Gitlab-Token` 常量时间比对 |
| `slack` | `POST {BASE_URL}/hooks/v1/{id}` | `X-Slack-Request-Timestamp` 与 `X-Slack-Signature`，基串为 `v0:{ts}:{body}`，或 `X-Apex-Secret`；自动响应 `url_verification` |
| `feishu` / `dingtalk` | `POST {BASE_URL}/hooks/v1/{id}` | `X-Apex-Secret` 或请求体 `token` / `header.token`；飞书自动响应 `url_verification` |

IM 触发器还支持交互式审批回调：向同一 `/hooks/v1/{id}` 发送包含 `approval_id` 与布尔值 `approved` 的签名载荷，可在当前触发器所属租户与目标 Agent 范围内直接完成工具审批。

### 4.2 模板与联调要点

- 首次自动生成的 `generated_secret` 只返回一次，请立即持久化保存。
- `prompt_template` 支持按事件变量渲染，可用 `trigger.fire` 手动触发联调，用 `trigger.deliveries` 排查执行状态。

## 5. 云端工作台、快照与多 Agent 协作

运行 `$PROBE describe session.snapshot session.workspaceTree session.workspaceFile session.workspaceDiff session.compact` 与 `$PROBE describe team.create team.run team.listBoard team.postBoard` 获取最新参数：

- **云端工作台**：在线时实时读取目录树与 Git Diff，休眠时直接读取快照索引且不唤醒沙箱；主动归档释放算力调用 `session.snapshot`，长对话压缩调用 `session.compact`。
- **多 Agent 协作**：创建团队并设定子任务与调用次数护栏后，可通过 `team.run` 总控执行、对 `leader_task` 调用 `agent.invokeStream` 实时观测，并通过 `team.listBoard` 与 `team.postBoard` 读写按会话隔离的共享消息板。

## 6. 生产上线检查清单

- **实时契约核对**：全部集成代码已对照目标环境 `openapi.json` 校验字段名与枚举值。
- **凭据最小权限**：业务后端使用 `invoke` 权限 API Key，绑定目标 `tenant_id` 与 `allowed_agents`。
- **密钥零明文**：模型、私有 Git 与 MCP 凭据全部交由平台托管，沙箱代码与镜像内不落盘明文密钥。
- **隔离验收**：验证多终端用户共享同一 Agent 时的会话、记忆与费用归因隔离。
- **容错与幂等**：处理 `429 rate_limited` 退避重试，出站 Webhook 接收端按 `X-Apex-Delivery` 做幂等，并校验签名与时间戳。
- **资源成本控制**：配置租户配额与 `system.suspendIdle`，对高风险工具开启审批与步数上限。
