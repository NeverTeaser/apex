# Apex Agent Hub 部署与配置指南

本文档涵盖 Apex 控制面（`hub-server` + 内嵌 Web UI）、沙箱桥接程序（`agent-bridge`）、运行时镜像以及基础设施依赖（PostgreSQL、MinIO、AX / Substrate `WorkerPool`）的完整构建、部署与配置说明。

> 线上正在承接用户流量时的无损升级与蓝绿切换流程，请参考 [平滑更新与零中断运维指南](GRACEFUL_UPDATES.md)；单机与集群容量规划请参考 [沙箱密度与内存压测报告](BENCHMARK_REPORT.md)。

---

## 1. 前置依赖

- **本地构建环境**（仅源码构建时需要）：Go 1.26+、Node.js 20+、Docker（如需构建容器镜像）
- **运行环境**：Kubernetes 或 K3s 集群，已部署：
  - [AX Server](https://github.com/google/ax)（当前 `internal/infra/ax/ax.protoset` 面向 **AX `v0.4.0`**）
  - Agent Substrate 控制面及至少一个 gVisor `WorkerPool`（例如 `default/ax-pool`）
  - PostgreSQL 17（可使用 `deploy/postgres.yaml` 快速拉起）
  - MinIO / S3 兼容对象存储（可使用 `deploy/minio.yaml` 快速拉起）

### Substrate `WorkerPool` 规格建议

Apex 默认按 **`1 CPU : 2 GiB 内存`** 比例为沙箱分配上限（`builtin-react` 为 `500m/1Gi`，`omp`/`pi`/`acp` 为 `1C/2Gi`）。配置 `WorkerPool` 时需确保：
- 单 Worker `limits.cpu` 与 `limits.memory` 比例接近 `1:2`（内存适当多留 gVisor/worker 余量），避免出现内存富余但 CPU 耗尽触发 `ResourceExhausted: no worker has room for the actor`；
- `limits.memory` 必须大于单个 Task 的内存上限（至少 `>= 4Gi`）；
- 例如 16C / 48G 单节点测试集群可配置 `replicas: 2`、单 Worker `requests: 250m/1Gi`、`limits: 6C/16Gi`（合计 `12C/32Gi`）。

---

## 2. 准备 Kubernetes 密钥

> **安全提示**：仓库不包含任何明文密码或 API Key，请勿提交 `deploy/secrets.yaml`（已在 `.gitignore` 中忽略）。

```bash
# 1. 复制密钥模板并填写强密码、连接串与真实模型 API Key
cp deploy/secrets.example.yaml deploy/secrets.yaml
vim deploy/secrets.yaml

# 2. 创建命名空间并应用密钥
kubectl create namespace ax-system --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f deploy/secrets.yaml
```

模板包含两个 Secret：
- `ax-system/apex-secrets`：控制面所需 `POSTGRES_PASSWORD`、`DATABASE_URL`、`MINIO_ROOT_PASSWORD`、`BRIDGE_TOKEN`、`ADMIN_PASSWORD`。
- `default/platform-ai-creds`（可选，需带标签 `ax.io/credential=true`）：供 AX Egress Gateway 零明文注入 LLM API Key。

---

## 3. 构建镜像与本地测试（可选）

若使用预构建镜像可跳过本节，直接进入第 4 节。

### 3.1 本地编译与质量检查

```bash
# 安装前端依赖
cd web && npm ci && cd ..

# 构建 Web 控制台并编译静态 hub-server / agent-bridge 二进制
make build

# 运行 golangci-lint v2、静态检查与竞态检测单元测试
make lint
go vet ./...
go test -race -count=1 ./...
```

### 3.2 构建容器镜像

从仓库根目录执行（确保根目录 `.dockerignore` 生效；如推送至私有仓库，请替换镜像前缀）：

```bash
docker build -f docker/Dockerfile          -t ghcr.io/neverteaser/apex:latest .
docker build -f docker/Dockerfile.omp      -t ghcr.io/neverteaser/apex-omp-runner:latest .
docker build -f docker/Dockerfile.pi       -t ghcr.io/neverteaser/apex-pi-runner:latest .
docker build -f docker/Dockerfile.allinone -t ghcr.io/neverteaser/apex-allinone-runner:latest .
```

所有预构建的多架构（`linux/amd64`、`linux/arm64`）镜像、OCI Helm Chart、静态二进制与 SDK 包均由 `.github/workflows/release.yml` 自动托管在 GitHub（GHCR 与 GitHub Releases）。

---

## 4. 部署方式一：Helm Chart（推荐）

Helm Chart 位于 `deploy/helm/apex/`，默认配置文件为 `deploy/helm/apex/values.yaml`，原生支持多副本高可用、PDB、Prometheus 抓取与 OTLP 链路追踪。

### 4.1 准备 PostgreSQL 与 MinIO（如无外部托管实例）

```bash
kubectl apply -f deploy/postgres.yaml -f deploy/minio.yaml
kubectl -n ax-system rollout status deployment/ax-hub-postgres --timeout=90s
kubectl -n ax-system rollout status deployment/ax-minio --timeout=90s
```

### 4.2 单副本快速部署

可直接从 GitHub Container Registry 拉取托管的 OCI Helm Chart（无需克隆源码），也可使用本地目录 `./deploy/helm/apex`：

```bash
# 使用 GitHub 托管的 OCI Helm Chart
helm upgrade --install apex oci://ghcr.io/neverteaser/charts/apex \
  -n ax-system --create-namespace

# 或使用本地源码目录
helm upgrade --install apex ./deploy/helm/apex \
  -n ax-system --create-namespace
```

### 4.3 生产高可用部署（多副本 + PostgreSQL HA 总线）

```bash
helm upgrade --install apex ./deploy/helm/apex \
  -n ax-system --create-namespace \
  --set replicaCount=2 \
  --set config.haMode=postgres \
  --set podDisruptionBudget.enabled=true \
  --set config.autoSuspendIdleSeconds=300
```

如需自定义私有镜像仓库、NodePort/Ingress 或 OTLP 参数，建议编写独立的 `values-prod.yaml` 并通过 `-f values-prod.yaml` 传入。

---

## 5. 部署方式二：原始 Kubernetes Manifest

适用于不引入 Helm 的轻量部署：

```bash
kubectl apply -f deploy/postgres.yaml -f deploy/minio.yaml -f deploy/resources.yaml
kubectl -n ax-system rollout status deployment/ax-platform --timeout=90s
```

> `deploy/resources.yaml` 默认包含 ServiceAccount、Secrets/CoreDNS RBAC、单副本 `Deployment/ax-platform`、ClusterIP Service 以及 Traefik `IngressRoute`（`/platform` 前缀）。

---

## 6. 部署方式三：本地 K3s 开发部署

### 6.1 一键构建并部署（全新本地集群）

```bash
./deploy/build-and-deploy.sh
```

脚本会依次执行前端构建、Go 单测、静态 Linux amd64 二进制编译，并应用 `deploy/postgres.yaml`、`deploy/minio.yaml` 与 `deploy/resources.yaml`。

### 6.2 已有自定义 `hostPath` 集群的增量热更新

如果本地 K3s 的 `ax-system/ax-platform` 已通过 `hostPath` 挂载仓库 `./bin` 且带有自定义环境变量（私有镜像、品牌名、定制凭证等），**不要直接 `kubectl apply -f deploy/resources.yaml` 覆盖集群配置**，改用原子替换二进制并重启：

```bash
(cd web && npm run build)
rm -rf cmd/hub-server/webdist/* && cp -r web/dist/* cmd/hub-server/webdist/

CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o bin/hub-server.new ./cmd/hub-server
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o bin/agent-bridge.new ./cmd/agent-bridge
chmod 0755 bin/hub-server.new bin/agent-bridge.new
mv -f bin/hub-server.new bin/hub-server && mv -f bin/agent-bridge.new bin/agent-bridge

kubectl -n ax-system rollout restart deployment/ax-platform
kubectl -n ax-system rollout status deployment/ax-platform --timeout=90s
```

---

## 7. 启动验证与 E2E 测试

### 7.1 健康检查与首次初始化

```bash
# 存活探针
curl -fsS http://127.0.0.1/platform/healthz

# 就绪探针（校验 PostgreSQL 与 HA 总线状态）
curl -fsS http://127.0.0.1/platform/readyz
```

- 控制台访问路径：`/platform/`（若通过 NodePort 暴露则访问 `http://<node-ip>:30080/`）。
- 首次启动时，Goose 会自动执行内置 SQL 迁移，并根据 `ADMIN_USERNAME` / `ADMIN_PASSWORD` 初始化管理员账号；若未设置 `ADMIN_PASSWORD`，启动日志会输出一次性随机密码。

### 7.2 集群全链路 E2E 测试（可选）

```bash
APEX_E2E_URL=http://127.0.0.1:30080 APEX_E2E_PASSWORD=<管理员密码> \
  go test -tags=e2e -v ./cmd/hub-server
```

---

## 8. 环境变量参考

完整本地开发模板见仓库根目录 [.env.example](../.env.example)。

### 核心与网络

| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `LISTEN_ADDR` | `:8080` | HTTP 服务监听地址 |
| `LOG_FORMAT` | `text` | 日志格式（`text` / `json`） |
| `BRAND_NAME` | `Apex` | 白标部署的控制台品牌名称 |
| `AX_SERVER_ADDR` | `127.0.0.1:8080` | AX Server gRPC/Connect 地址（集群内如 `ax-server.ax-system.svc:8080`） |
| `DEFAULT_ATESPACE` | `default` | 默认租户 / Atespace 名称 |
| `DEFAULT_GATEWAY_NAME` | `platform-ai-gw` | 默认出网网关名 |
| `EXTRA_DEFAULT_EGRESS_HOSTS` | 空 | 合并到所有出网网关的额外放行域名（逗号分隔） |
| `EGRESS_ALIAS_DOMAIN` | `egress.apex.local` | 裸 IP 出网目标的内部 CoreDNS 解析后缀 |
| `PLATFORM_BRIDGE_HOST` / `PLATFORM_BRIDGE_PORT` | `ax-platform.ax-system.svc.cluster.local` / `8080` | 沙箱内 `agent-bridge` 回调控制面的主机与端口 |
| `BRIDGE_BINARY_PATH` | `./bin/agent-bridge` | 供沙箱下载的 `agent-bridge` 静态二进制路径 |
| `BRIDGE_TOKEN` | 自动生成 | 控制面与 `agent-bridge` 间的共享鉴权令牌（多副本模式必须显式固定） |

### 存储与初始化

| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `DATABASE_URL` | 空 | PostgreSQL 连接串（通过 Secret 注入，启动时自动执行 Goose 迁移） |
| `MINIO_ENDPOINT` | 空 | MinIO / S3 对象存储地址 |
| `MINIO_BUCKET` | `ax-artifacts` | 产物与工作区上传包存储桶 |
| `MINIO_ACCESS_KEY` / `MINIO_SECRET_KEY` | — | MinIO 访问凭据 |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD` | `admin` / 随机 | 仅在 `users` 表为空时生效的初始管理员凭据 |

### 沙箱镜像、默认配额与模型

| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `DEFAULT_WORKSPACE_IMAGE` | AX 官方 Runner 镜像 | `builtin-react` 基础沙箱镜像（建议按 Digest 锁定） |
| `OMP_WORKSPACE_IMAGE` | — | OMP 运行时沙箱镜像 |
| `PI_WORKSPACE_IMAGE` | — | Pi 运行时沙箱镜像 |
| `DEFAULT_TASK_CPU` / `DEFAULT_TASK_MEMORY` | `500m` / `1Gi` | 新建普通任务的默认 CPU / 内存上限 |
| `DEFAULT_AI_SECRET` | `platform-ai-creds` | 默认注入出网网关的 LLM Credential Secret 名称 |
| `DEFAULT_AI_BASE_URL` / `DEFAULT_AI_MODEL` | OpenAI / `gpt-4o-mini` | 默认模型端点与模型 ID |
| `AUTO_SUSPEND_IDLE_SECONDS` | `1800` | 沙箱空闲自动休眠秒数（推荐生产设为 `180`~`300` 以提升密度） |

### 高可用、治理与可观测

| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `HA_MODE` | `local` | 控制面高可用模式：`local`（单副本）或 `postgres`（PG `LISTEN/NOTIFY` 多副本总线） |
| `DEFAULT_TENANT_RPM` | `0` | 默认租户每分钟请求限流上限（`0` 不限流，可按租户单独覆盖） |
| `DATA_RETENTION_DAYS` | `0` | 历史运行记录、事件、投递与审计日志自动清理保留天数（`0` 关闭） |
| `METRICS_ENABLED` / `METRICS_TOKEN` | `true` / 空 | 是否启用 Prometheus `GET /metrics` 端点及可选 Bearer 鉴权令牌 |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | 空 | 异步导出 OTLP/HTTP JSON 链路追踪 Span 的目标地址 |
| `OTEL_SERVICE_NAME` / `OTEL_EXPORTER_OTLP_HEADERS` | `apex-hub` / 空 | OTLP 服务名与自定义请求头 |

---

## 9. 相关文档

- [平滑更新与零中断运维指南](GRACEFUL_UPDATES.md) — 在线扩容、蓝绿 `WorkerPool` 切换与多副本滚动发布
- [沙箱密度与内存压测报告](BENCHMARK_REPORT.md) — 100 / 1,000 实例容量与宿主机调优参考
- [自定义 Agent 运行时接入规范](AGENT_SPEC.md) — ACP v1 / CLI / 自定义镜像接入指南
