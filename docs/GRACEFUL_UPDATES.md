# Apex Agent Hub 平滑更新与零中断运维指南

本文档说明在**用户正在活跃调用 Agent（同步/SSE 流式对话、异步执行、多智能体协作）**期间，如何对 Apex 控制面（`ax-platform`）、沙箱算力池（Agent Substrate `WorkerPool`）以及沙箱运行态（`agent-bridge` / Runner 镜像）进行平滑更新，避免打断在途请求或造成沙箱快照回滚。

---

## 1. 总览（变更决策矩阵）

| 变更层级 | 变更场景 | 是否影响在途调用 | 推荐平滑方案 | 关键注意事项 |
| :--- | :--- | :---: | :--- | :--- |
| **算力层 (`WorkerPool`)** | 仅增加 `spec.replicas`（扩容） | **无影响** | 直接 `patch` 增大 `replicas` | 新增 Worker 仅承接新调度，旧 Pod 不重启 |
| **算力层 (`WorkerPool`)** | 修改 `limits` / `requests` 或升级 `workerImage` | **原地改会中断** | **蓝绿 `WorkerPool`**（建新池 → 旧池休眠排空 → 删旧池） | 原地重建会杀掉旧 Pod，导致运行中 Actor 崩溃并回滚到上次快照 |
| **控制面 (`ax-platform`)** | 升级 `hub-server` / Web UI | 取决于副本与排空配置 | **多副本 + `HA_MODE=postgres` + `/readyz` + `preStop`** | 单副本重启会中断长连接；多副本下 `agent-bridge` 自动重连且上报重试 45s |
| **数据库 (PostgreSQL)** | 新增 `goose` 迁移脚本 | 若破坏旧版 SQL 会报错 | **Expand-and-Contract（向前兼容迁移）** | 滚动期新旧副本共存，禁止直接删列/改类型 |
| **沙箱 Sidecar** | 更新 `agent-bridge` 二进制 | **无影响** | 原子替换二进制文件（`mv -f *.new`） | 存量运行中沙箱不重启；新实例或下次休眠唤醒时自动生效 |
| **Runner 镜像** | 升级 `omp` / `pi` / `acp` 镜像 | **无影响** | 发布不可变版本 Tag，按实例/模板灰度切换 | 避免原地覆盖 `:latest` |

---

## 2. 算力层：Agent Substrate `WorkerPool` 平滑扩缩与升级

### 2.1 为什么不能原地修改活跃 `WorkerPool` 的模板

`ate-controller` 为每个 `WorkerPool` 生成的底层 Deployment 默认使用：
- `strategy.rollingUpdate.maxSurge: 0`
- `strategy.rollingUpdate.maxUnavailable: 10%`（小副本池向上取整为 1）

一旦修改 `spec.template`（例如调整 `limits.cpu` / `limits.memory` 或升级 `workerImage`），控制器会原地销毁旧 Worker Pod。处于运行态的沙箱会被强行中断，并在下次唤醒时触发 `ax-server` 回滚日志：

```text
WARN actor is crashed, reverting it to its last snapshot
```

这会带来两个直接后果：
1. 正在执行的对话或子 Agent 调用中断；
2. 该实例上次休眠快照之后的 `/workspace` 未持久化变更丢失。

### 2.2 资源配比原则（避免 `ResourceExhausted` 碎片）

Apex 派生任务默认按 **`1 CPU : 2 GiB 内存`** 分配上限（参考 `internal/service/platform.go` 与 `internal/service/collab.go`）：
- `builtin-react`：`500m CPU / 1Gi 内存`
- `omp` / `pi` / `acp`（如 OpenCode）：`1000m CPU / 2Gi 内存`

规划 `WorkerPool` 时需注意：
- **CPU 与内存上限应匹配 `1:2`（且内存略留 gVisor 余量）**：如果单 Worker 只有 `limits.cpu: 2`，即便 `limits.memory` 设到 `16Gi`，调度器也会在 `2 CPU`（对应 `4Gi` 任务）处触发 `no worker has room for the actor`。
- **单 Actor 不可跨 Worker 拆分**：单个 `1C/2Gi` 实例必须完整落入某一个 Worker Pod 的剩余空间；当多 Worker 各剩 `500m` 时仍无法调度 `1000m` 实例。
- **典型单机推荐（如 16C / 48G 节点）**：`replicas: 2`，单 Worker `requests: 250m/1Gi`、`limits: 6C/16Gi`（池合计 `12C/32Gi`，为宿主机和控制面预留约 `4C/15Gi`）。

### 2.3 场景 A：在线扩容（零中断）

仅增加副本数不会触发旧 Pod 重建，可直接执行：

```bash
kubectl -n default patch workerpool ax-pool --type=merge -p '{"spec":{"replicas":4}}'
kubectl -n default rollout status deployment/ax-pool --timeout=90s
```

### 2.4 场景 B：改规格或升级镜像（蓝绿 `WorkerPool` 标准流程）

需要在不中断在线用户的前提下调整单 Worker 的 `limits` 或 `workerImage` 时，采用双池切换：

1. **创建新规格的 `WorkerPool`（例如 `ax-pool-v2`）**
   > 由于 K8s 调度仅校验 `requests`（`250m / 1Gi`），即使单节点也可以短时间与旧池并存。

   ```yaml
   apiVersion: ate.dev/v1
   kind: WorkerPool
   metadata:
     name: ax-pool-v2
     namespace: default
   spec:
     replicas: 2
     sandboxClasses:
       - name: gvisor
     workerImage: ghcr.io/agent-substrate/substrate/ateworker-gvisor:v1.0.0@sha256:f8987236c6256f58c4b2625e543b43f4ae4bdded6ee6821c03d966effb7c0f17
     template:
       resources:
         requests:
           cpu: 250m
           memory: 1Gi
         limits:
           cpu: "6"
           memory: 16Gi
   ```

   ```bash
   kubectl apply -f ax-pool-v2.yaml
   kubectl -n default rollout status deployment/ax-pool-v2 --timeout=90s
   ```

2. **让旧池自然排空（休眠生成完整快照）**
   - 新创建或新唤醒的实例会自动被调度到容量更充裕的 `ax-pool-v2`；
   - 旧池上正在执行的实例不受打扰，运行完毕进入空闲后会由控制面自动休眠（`AUTO_SUSPEND_IDLE_SECONDS`）或由运维在确认空闲后通过 UI / API 手动 `Suspend`；
   - **安全检查旧池是否已清空**（查看旧池各 Pod 最近一条 `GetActiveWorkloadStats` 的 `samples` 是否为空）：

     ```bash
     for pod in $(kubectl -n default get pods -l ate.dev/worker-pool=ax-pool -o name); do
       echo "=== $pod ==="
       kubectl -n default logs "$pod" --tail=50 | grep GetActiveWorkloadStats | tail -n 1
     done
     ```

3. **缩容并下线旧池**
   确认旧池无任何活跃沙箱后，先缩容至 0，再删除旧资源：

   ```bash
   kubectl -n default patch workerpool ax-pool --type=merge -p '{"spec":{"replicas":0}}'
   kubectl -n default delete workerpool ax-pool
   ```

---

## 3. 控制面：`ax-platform`（`hub-server`）平滑滚动更新

### 3.1 现有架构中的高可用与自愈能力

Apex 代码已经为控制面滚动发布提供了核心底层保障：
- **多副本 HA 总线（`HA_MODE=postgres`）**：见 `cmd/hub-server/main.go` 与 `internal/service/platform.go`，通过 PostgreSQL `LISTEN/NOTIFY`（`apex_ha_bus`）同步跨副本 Bridge 在线状态并转发下行指令/运行事件；启用失败时会 fail-fast 拒绝静默降级。
- **就绪探针（`/readyz`）**：见 `ReadyCheck`，同时校验 PostgreSQL 连通性与 `ha_bus` 就绪状态。
- **沙箱侧断流自愈**：见 `internal/bridge/app/bridge.go`：
  - `/internal/bridge/stream` 断开后，`agent-bridge` 按 `1s → 2s → 4s → 5s` 退避自动重连到存活的 `ax-platform` 副本；
  - 上行事件上报（`postUplink`）自带 **45 秒重试窗口**（间隔 `400ms~2s`），控制面短暂切流期间**沙箱内执行不中断、流式事件与最终产出不丢失**。
- **Run 事件流断点续订**：`GET /api/v1/runs/{id}/stream?after_seq=<N>`（见 `internal/transport/httpapi/handlers_tasks.go`）采用**先订阅实时流再补读 PostgreSQL** 的顺序，保证断线重连时零事件遗漏。

### 3.2 生产级零中断部署配置

单副本 + `HA_MODE=local` 在滚动重启期间一定存在窗口期中断。生产环境建议在 Helm（`deploy/helm/apex/values.yaml`）或 Deployment 中启用以下配置：

```yaml
replicaCount: 2

podDisruptionBudget:
  enabled: true
  minAvailable: 1

terminationGracePeriodSeconds: 180

config:
  haMode: "postgres"
  autoSuspendIdleSeconds: 300
```

并在 Deployment 模板中确保以下 3 项：
1. **滚动策略禁止先删后建**：
   ```yaml
   strategy:
     type: RollingUpdate
     rollingUpdate:
       maxSurge: 1
       maxUnavailable: 0
   ```
2. **就绪探针使用 `/readyz`**（切勿用 `/healthz` 作为 Readiness 探针）：
   ```yaml
   readinessProbe:
     httpGet:
       path: /readyz
       port: http
     initialDelaySeconds: 2
     periodSeconds: 5
   ```
3. **添加 `preStop` 延迟摘流**：K8s Pod 终止与 kube-proxy / Traefik / Ingress 摘除 Endpoint 是异步进行的，增加 `preStop` 可消除发版瞬间的 502 尾包：
   ```yaml
   lifecycle:
     preStop:
       exec:
         command: ["sh", "-c", "sleep 5"]
   ```

### 3.3 数据库迁移规范（Expand-and-Contract）

滚动发布期间，旧版与新版 `ax-platform` 会同时连接同一个 PostgreSQL 实例，因此 `internal/infra/postgres/migrations/` 中的新迁移必须遵循向前兼容原则：
- **允许（Expand 阶段）**：新增表、新增带默认值或可为空（`NULL`）的列、新增索引（大表使用 `CONCURRENTLY`）。
- **禁止在单次发布中直接执行**：删除旧副本仍在查询的列、修改既有列数据类型或收紧 `NOT NULL` 约束。此类破坏性变更需拆分为两步发布（先上线兼容代码，确认所有旧副本下线后再在下一版本清理旧列）。
- 遵循仓库约定：只按序号追加新迁移文件（如 `00023_*.sql`），绝不修改已发布的旧迁移文件。

### 3.4 控制面优雅停机的后续代码增强（待办建议）

检查当前 `cmd/hub-server/main.go`（L123–L130）可见两处可继续加固的地方，适合在需要保障超长同步/SSE 请求不被切断时补齐：

1. **可配置停机排空超时**：目前 `shutCtx` 写死为 `10s`，而一次 Agent 同步对话或工具执行可能持续 `30s~300s`。建议新增配置项 `GRACEFUL_SHUTDOWN_SECONDS`（默认如 `120`，且小于 `terminationGracePeriodSeconds`），延长 `httpSrv.Shutdown(shutCtx)` 的等待时间。
2. **收到 `SIGTERM` 立即将 `/readyz` 置为 `draining`（HTTP 503）**：在 `HubService` 中维护 `draining atomic.Bool`，收到信号后先标记 draining 让负载均衡器停止分配新流量（含新用户请求与新 Bridge 建连），等待 `preStop` / `httpSrv.Shutdown` 排空存量长连接，最后再执行 `hubSvc.Shutdown` 关闭残留隧道和后台协程。

---

## 4. 沙箱侧：`agent-bridge` 与 Runner 镜像的灰度更新

### 4.1 `agent-bridge` 原子热更新（存量无感）

创建沙箱时，控制面注入的启动命令（见 `internal/service/tasks.go`）会自动下载并原子替换 `/workspace/.ax/bin/agent-bridge`：

```sh
... download agent-bridge.new && chmod 0755 agent-bridge.new && mv -f agent-bridge.new agent-bridge
exec /workspace/.ax/bin/agent-bridge
```

因此更新 `agent-bridge` 时只需保证服务端的二进制文件也是**原子替换**（避免覆盖正在读取的旧文件或触发 `ETXTBSY`）：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o bin/agent-bridge.new ./cmd/agent-bridge
chmod 0755 bin/agent-bridge.new
mv -f bin/agent-bridge.new bin/agent-bridge
```

- **影响范围**：正在运行的沙箱继续执行内存中的旧版 `agent-bridge`，零中断；新建实例或旧实例下次休眠唤醒时自动拉取新版生效。
- **协议兼容**：新增协议字段保持 JSON 向后兼容，避免新版 `hub-server` 拒绝旧版 `agent-bridge` 的心跳或事件结构。

### 4.2 Runner 镜像更新（`omp` / `pi` / `acp`）

- 构建并推送带不可变版本号的镜像（如 `apex-omp-runner:v2026.12.16`），不要在业务高峰直接覆盖 `:latest`。
- 通过环境变量或自定义模板更新目标镜像后，已有运行中沙箱不受影响；新创建的实例自动使用新镜像，存量实例可在空闲窗口期按需重建。

---

## 5. 调用方（前端 / SDK / 外部集成）平滑配合建议

即使服务端做了完整的高可用与优雅停机，长耗时 Agent 执行仍可能跨越单次 HTTP 代理超时或发版窗口，建议调用方遵循：

1. **长任务优先异步 + 断点续订流**：
   - 使用 `async: true` 发起执行，立即获取 `run_id`；
   - 通过 `GET /api/v1/runs/{id}/stream?after_seq=<last_seq>` 消费实时事件流；
   - 若 SSE 连接因发版中断，客户端记录最后收到的 `seq`，延迟 `1s~3s` 重新连接并带上 `after_seq`，即可无缝续接输出且不丢、不重。
2. **区分“发起请求”与“查询结果”的重试策略**：
   - 对 `GET` 查询、`GET /api/v1/runs/{id}/stream` 在遇到 `502/503/EOF` 时可安全自动退避重试；
   - 对会触发模型调用或工具执行的 `POST` 请求，如未拿到响应，应先查询最近一次 Run 状态或借助会话幂等键确认是否已入队，避免重复触发副作用操作。

---

## 6. 线上平滑发布自检清单

- [ ] **确认集群高可用基线**：`ax-platform` `replicas >= 2`、`HA_MODE=postgres`、`/readyz` 探针与 PDB 生效。
- [ ] **确认迁移兼容性**：新增 SQL 迁移仅含向后兼容变更（无删列/改类型）。
- [ ] **控制面发版**：镜像使用明确版本 Tag，`maxSurge: 1, maxUnavailable: 0`，等待 `kubectl rollout status` 全部就绪并验证 `/readyz` 返回 `ready`。
- [ ] **`agent-bridge` 更新**：采用先写 `.new` 再 `mv -f` 原子切换，抽查新唤醒实例确认版本号。
- [ ] **`WorkerPool` 调规格/升镜像**：新建目标池验证 `readyReplicas` 达标 → 等待旧池所有运行中实例完成并休眠 → 核对旧池 `GetActiveWorkloadStats` 为空 → 缩容并删除旧池。
- [ ] **发版后验证**：检查 Prometheus / 日志中无持续 `5xx`、无 `actor is crashed` 异常回滚、无 `ha_bus` 断连告警。
