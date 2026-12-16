# Apex 项目目录与模块说明

本文档说明 Apex 仓库的完整目录布局与各核心模块职责，方便快速定位控制面、沙箱桥接、前端控制台、多语言 SDK 与部署清单。

---

## 1. 仓库目录树

```text
apex/
├── cmd/
│   ├── hub-server/                  # 控制面二进制入口（内嵌 Web 控制台静态资源与 E2E 测试）
│   └── agent-bridge/                # 轻量级沙箱 Sidecar 入口（反向隧道连接控制面）
├── internal/
│   ├── bridge/                      # 沙箱侧运行态
│   │   ├── app/                     # 主循环、SSE 流监听与合帧事件派发
│   │   ├── artifact/                # /workspace/outputs 产物收集与上传
│   │   ├── collab/                  # 沙箱内多 Agent 协作 MCP Server
│   │   ├── config/                  # Bridge 侧 Viper 配置
│   │   ├── mcpclient/               # HTTP / SSE / stdio MCP 客户端
│   │   ├── proxy/                   # 本地密钥脱敏代理与 Web Search 代理
│   │   ├── runner/                  # 多运行时适配（builtin、acp、omp、pi、clijson）
│   │   └── runtime/                 # Skills 与 Profile 同步、审批代理、重试工具
│   ├── config/                      # 控制面 Viper 环境变量配置（启动一次性加载）
│   ├── domain/                      # 领域模型、错误定义、租户/终端用户上下文、生命周期与环境配置
│   ├── formal/                      # 形式化不变量与并发状态机验证测试
│   ├── infra/
│   │   ├── ax/                      # AX Server v0.4.0 原生 gRPC dynamicpb 客户端与 ax.protoset
│   │   ├── k8s/                     # 集群内 Kubernetes Secret 与 CoreDNS 别名同步客户端
│   │   ├── minio/                   # MinIO / S3 产物与工作区上传包存储客户端
│   │   └── postgres/                # pgx/v5 仓储、PG LISTEN/NOTIFY HA 总线与嵌入式 Goose 迁移
│   ├── service/                     # 控制面核心业务编排（任务、运行、会话、协作、RBAC、配额、观测等）
│   ├── testutil/                    # 共享测试 Fakes 与属性测试辅助工具
│   └── transport/httpapi/           # REST、SSE、OpenAI 兼容、A2A v1.0.0 与内部桥接 HTTP 处理器
├── pkg/
│   ├── a2a/                         # A2A v1.0.0 协议类型定义
│   ├── protocol/                    # 控制面与 agent-bridge 通信线协议
│   └── sdk/                         # 零第三方依赖 Go SDK（含 SSE 流式与 Webhook 验签）
├── sdk/
│   ├── python/                      # 零第三方依赖 Python SDK（同步与 asyncio 异步）
│   └── ts/                          # 零第三方依赖 TypeScript / Node.js SDK
├── web/
│   └── src/                         # React 19 + Vite + Tailwind CSS 4 + TanStack Table 控制台
│       ├── components/              # 通用 UI、弹窗、数据表、协作拓扑图、Trace 抽屉、观测面板
│       ├── lib/                     # API 封装、双语 i18n、代码片段生成、URL 状态同步
│       ├── pages/                   # 各业务视图页面
│       ├── types/                   # 前端 API 类型定义
│       └── __tests__/               # 前端回归与属性测试
├── deploy/
│   ├── helm/apex/                   # 生产级 Helm Chart（多副本 HA、PDB、Prometheus、OTLP、配额）
│   ├── build-and-deploy.sh          # 本地 K3s 一键构建与部署脚本
│   ├── minio.yaml                   # MinIO 快速部署清单
│   ├── postgres.yaml                # PostgreSQL 17 快速部署清单
│   ├── resources.yaml               # 原始 Kubernetes 控制面部署清单与 RBAC
│   └── secrets.example.yaml         # Kubernetes Secret 配置模板
├── docker/
│   ├── Dockerfile                   # 控制面镜像（hub-server + agent-bridge）
│   ├── Dockerfile.omp               # OMP 运行时基础镜像
│   ├── Dockerfile.pi                # Pi 运行时基础镜像
│   └── Dockerfile.allinone          # 集成多运行时的全功能沙箱镜像
├── docs/
│   ├── PROJECT_STRUCTURE.md         # 本文档：项目目录与模块说明
│   ├── DEPLOYMENT.md                # 完整部署、镜像构建与环境变量配置指南
│   ├── GRACEFUL_UPDATES.md          # 平滑更新与零中断运维指南
│   ├── AGENT_SPEC.md                # 自定义 Agent 运行时接入规范（含 ACP v1）
│   ├── BENCHMARK_REPORT.md          # 沙箱密度与内存压测报告
│   ├── images/                      # README 控制台界面截图
│   └── scalar-standalone.js.gz      # 内嵌 Scalar API 文档脚本（/rpc/v1/docs）
├── examples/
│   ├── custom-agent-go/             # Go 自定义 Agent 接入示例
│   └── custom-agent-py/             # Python 自定义 Agent 接入示例
├── .github/workflows/
│   ├── ci.yml                       # CI（Lint、Go 测试、PG 17 集成测试、Web/TS/Python SDK）
│   └── release.yml                  # 多架构 GHCR 镜像、静态二进制与 SDK 发布流水线
├── AGENTS.md                        # 面向 Coding Agent 的仓库地图与工程规范
├── .golangci.yml                    # golangci-lint v2 规则配置
├── .dockerignore                    # Docker 构建上下文忽略规则（需保留在仓库根目录）
├── Makefile                         # 构建、Lint、测试与本地部署入口
└── .env.example                     # 本地开发环境变量模板
```

---

## 2. 核心模块职责速查

| 分层 | 关键路径 | 核心职责 |
| :--- | :--- | :--- |
| **控制面入口** | `cmd/hub-server/` | 初始化配置、PG/MinIO/AX/K8s 客户端、HA 总线，挂载 HTTP 服务与内嵌 `webdist` 静态资源 |
| **控制面编排** | `internal/service/` | `HubService` 模块化实现：任务与运行生命周期、会话管理、多 Agent 协作、Studio、工作区、出网网关、RBAC、配额与审计、Bridge 会话中心（`hub.go`） |
| **协议与 API** | `internal/transport/httpapi/` | 路由表与鉴权中间件，对外暴露动作式 JSON-RPC v1、OpenAI 兼容接口、A2A v1.0.0 与对内 Bridge 隧道接口 |
| **基础设施适配** | `internal/infra/{ax,postgres,minio,k8s}/` | AX gRPC 分页与生命周期调用、PG 持久化与 `LISTEN/NOTIFY` 总线、MinIO 对象存储、K8s Secret/CoreDNS 同步 |
| **沙箱执行引擎** | `cmd/agent-bridge/`, `internal/bridge/` | 运行于 gVisor 沙箱内，驱动 `builtin-react`/`acp`/`omp`/`pi`/`cli-json`，代理 MCP/出网/协作并同步产物 |
| **开放 SDK** | `pkg/sdk/`, `sdk/ts/`, `sdk/python/` | 保持零第三方运行时依赖，提供 Go、TypeScript、Python 客户端与 SSE 流式消费能力 |
| **质量与验证** | `internal/formal/`, `internal/testutil/`, `cmd/hub-server/e2e_test.go` | 形式化不变量检查、属性测试（PBT）、基准测试及真机 K8s E2E 套件 |

---

## 3. 相关文档

- [部署与配置指南](DEPLOYMENT.md) — 构建、Helm/K8s 部署与完整环境变量说明
- [平滑更新与零中断运维指南](GRACEFUL_UPDATES.md) — 在线扩容、蓝绿 `WorkerPool` 切换与多副本滚动发布
- [自定义 Agent 运行时接入规范](AGENT_SPEC.md) — ACP v1 / CLI / 自定义镜像接入说明
- [沙箱密度与内存压测报告](BENCHMARK_REPORT.md) — 单机与集群容量规划参考
