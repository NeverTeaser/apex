# Apex Portal Demo

独立第三方门户集成示例。门户拥有独立的终端用户体系，与 Apex 平台用户完全解耦，后端统一使用服务端 `APEX_API_KEY` 与 `X-End-User-Id` 通过 Apex Action JSON-RPC v1 调用智能体、团队协作、产物下载与运行观测，不依赖任何数据库扩展。

## 本地运行与构建

需要可访问的 Apex 服务、Go 1.26+、Node.js 20+ 与一个 Apex API Key。

```bash
npm --prefix web ci
APEX_BASE_URL=http://127.0.0.1/platform APEX_API_KEY=kak_xxx PORTAL_LISTEN_ADDR=127.0.0.1:8090 make run
```

访问 `http://127.0.0.1:8090`，选择或输入任意门户用户标识即可进入，切换门户用户可验证会话与历史记录自动隔离。

## 环境变量

| 变量 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `APEX_BASE_URL` | `http://ax-platform.ax-system.svc.cluster.local:8080` | Apex 服务地址 |
| `APEX_API_KEY` | 空 | 服务端调用 Apex 所用的 API Key |
| `APEX_DEFAULT_TENANT` | `default` | 目标租户空间 |
| `PORTAL_LISTEN_ADDR` | `:8090` | 监听地址 |
| `PORTAL_BRAND_NAME` | `Apex Portal Demo` | 页面标题 |
| `PORTAL_SUBTITLE` | 默认副标题 | 页面副标题 |

## 部署到 K8s

创建 Secret 存放 API Key 并部署清单：

```bash
kubectl -n ax-system create secret generic apex-portal-demo-secret --from-literal=apex-api-key=kak_xxx
kubectl apply -f deploy/portal.yaml
```
