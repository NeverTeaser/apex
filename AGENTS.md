# AGENTS.md — Apex Agent Hub

High-signal project map and engineering rules for coding agents working in this repository. Keep context lean: jump directly to target files using the map below, run targeted tests first, and preserve all performance, security, and protocol invariants.

## 1. Architecture at a Glance

- **Control Plane (`cmd/hub-server`)**: Go 1.26 HTTP/SSE/A2A/OpenAI-compatible server + embedded React 19 SPA (`cmd/hub-server/webdist`).
- **Sandbox Sidecar (`cmd/agent-bridge`)**: Static Linux binary downloaded into each AX sandbox; connects back to `hub-server` via `/internal/bridge/stream`, runs agents (`builtin`, `omp`, `pi`, `acp`, `cli-json`), proxies MCP/web-search/collab, and publishes `/workspace/outputs` artifacts.
- **Infra Dependencies**:
  - **AX Server (`internal/infra/ax`)**: Native gRPC `dynamicpb` client using embedded `ax.protoset` (**AX `v0.4.0`**).
  - **PostgreSQL (`internal/infra/postgres`)**: `pgx/v5` + embedded `goose` migrations (`00001`–`00031`), metadata store + optional `HA_MODE=postgres` LISTEN/NOTIFY bus.
  - **MinIO (`internal/infra/minio`)**: Artifact & workspace bundle object storage.
  - **K8s (`internal/infra/k8s`)**: Secret, CoreDNS custom ConfigMap, and cluster resource/node/pod inspection (`secret.go`, `resources.go`).

## 2. Project Map

| Area | Path | Responsibility & Key Entry Files |
|---|---|---|
| Binaries | `cmd/hub-server/` | Entrypoint (`main.go`), embedded SPA (`assets.go`), E2E (`e2e_test.go`, tag `e2e`) |
| | `cmd/agent-bridge/` | Sandbox bridge entrypoint (`main.go`) |
| Config & Domain | `internal/config/` | Viper env config loaded once into immutable `Config` (`config.go`) |
| | `internal/domain/` | Domain structs, sentinel errors, auth principal/tenant context (`types.go`, `auth.go`, `collab.go`, `studio.go`, `memories.go`, `observability.go`, `resources.go`, `context.go`, `lifecycle.go`, `env_profiles.go`) |
| Control Plane Logic | `internal/service/` | Modular `HubService`: `platform.go` (core/ready/HA), `tasks.go`, `tasks_invoke.go`, `runs.go`, `sessions.go`, `collab*.go` (`collab.go`, `collab_board.go`, `collab_dispatch.go`), `studio*.go` (`studio.go`, `studio_agents.go`, `studio_profile.go`), `memories*.go` (`memories.go`, `memories_dream.go`, `memories_dream_llm.go`, `memories_session_config.go`), `resources.go`, `templates.go`, `workspaces.go`, `gateways.go`, `artifacts.go`, `auth.go`, `rbac.go`, `tenants.go`, `quotas.go`, `models.go`, `env_profiles.go`, `webhooks.go`, `webhooks_delivery.go`, `observability.go`, `lifecycle.go`, `audit.go`, `hub.go`, `hub_events.go` (bridge session hub), `bus.go`, `cache.go`, `metrics.go` |
| | `internal/service/{gateway,sessionid,turn,workspace}/` | Pure helpers: egress rules, collision-free session keys, turn builder, workspace specs |
| HTTP / APIs | `internal/transport/httpapi/` | Route table & auth middleware (`router.go`, `middleware.go`, `response.go`), handlers (`handlers_tasks.go`, `handlers_collab.go`, `handlers_studio.go`, `handlers_memories.go`, `handlers_resources.go`, `handlers_auth.go`, `handlers_bridge.go`, `handlers_hub.go`, `handlers_observability.go`, `handlers_a2a.go`, `handlers_openai.go`) |
| Infra Clients | `internal/infra/ax/` | AX gRPC client + pagination (`client.go`, `ax.protoset` — **must match AX v0.4.0**) |
| | `internal/infra/postgres/` | `Store` (`store.go`, `collab.go`, `runs.go`, `auth_webhooks.go`), HA bus (`bus.go`), migrations (`migrations/000*.sql`), feature stores (`artifacts.go`, `audit_outbox.go`, `approvals_versions.go`, `env_profiles.go`, `lifecycle.go`, `memories.go`, `observability.go`, `quotas.go`, `studio.go`) |
| | `internal/infra/{minio,k8s}/` | S3/MinIO client (`client.go`), K8s secrets/CoreDNS & cluster resources (`secret.go`, `resources.go`) |
| Bridge Runtime | `internal/bridge/app/` | Main bridge loop, SSE stream, coalesced event dispatch (`bridge.go`) |
| | `internal/bridge/runner/` | `builtin/` (`runner.go`, `llm.go`, `llm_openai_chat.go`, `llm_anthropic.go`, `llm_openai_responses.go`, `tools.go`), `acp/` (`runner.go`, `types.go`, `process.go`, `rpc.go`, `handlers.go`), `omp/`, `pi/`, `clijson/` |
| | `internal/bridge/{config,runtime,collab,mcpclient,proxy,artifact}/` | Viper config, runtime helpers (`runtime.go`, `approval.go`, `stream.go`, `profile.go`, `skills.go`, `cli_agent.go`), collab MCP server, MCP client, proxy (`proxy.go`, `websearch_inject.go`, `websearch_observer.go`, `mcp_filter.go`), artifact publisher |
| Verification | `internal/formal/`, `internal/testutil/` | Formal invariant model checkers (`verify_test.go`), shared fakes (`fakes.go`, `fakes_auth.go`, `fakes_collab.go`, `fakes_studio_memories.go`, `fakes_infra.go`) & PBT helpers (`pbt.go`) |
| Public Packages | `pkg/{protocol,a2a,sdk}/` | Bridge wire protocol, A2A v1.0 types, zero-dep Go SDK |
| Multi-Lang SDKs | `sdk/ts/`, `sdk/python/` | Zero-runtime-dependency TypeScript & Python SDKs |
| Web UI | `web/src/` | React 19 + Vite 6 + Tailwind v4 + TanStack Table: `App.tsx`, `lib/{api,format,i18n,snippets,urlState}.ts`, `components/{ui,Modals,Sidebar,DataTable,CollabFlowGraph,TraceDrawer,ObservabilityPanel,...}.tsx`, `pages/*Page.tsx`, `types/api.ts` |
| Docs & Specs | `docs/` | `AGENT_SPEC.md`, `DEPLOYMENT.md`, `GRACEFUL_UPDATES.md`, `PROJECT_STRUCTURE.md`, `BENCHMARK_REPORT.md`, `embed.go` (live OpenAPI 3.1 generated at `/rpc/v1/openapi.json`) |
| Deploy | `deploy/`, `docker/` | K8s/Helm manifests (`deploy/helm/apex/`, `deploy/resources.yaml`), Dockerfiles (`Dockerfile`, `Dockerfile.omp`, `Dockerfile.pi`, `Dockerfile.allinone`) |

## 3. Core Engineering & Performance Rules

### Go Backend & Bridge
- **Go 1.26 & Linters**: All code must pass `gofmt -s`, `go vet ./...`, `go test -race -count=1 ./...`, and `golangci-lint run --build-tags=e2e ./...` (v2 config in `.golangci.yml`: `bodyclose`, `errorlint`, `gosec`, `noctx`, `rowserrcheck`, `sqlclosecheck`, `sloglint`, `revive` including `file-length-limit`).
- **File Length, Modularity & Lint Hygiene**:
  - Keep every production `.go` file focused on a single cohesive responsibility (ideal target **200–400 lines**; **hard cap 500 lines** enforced in CI by `revive` `file-length-limit` in `.golangci.yml`, excluding `*_test.go`).
  - When a file approaches ~450 lines, split it by domain concern within the **same package** (e.g., `types.go` / `process.go` / `rpc.go` / `handlers.go`, or `<domain>_<subfeature>.go`) rather than creating monolithic catch-all files or unnecessary sub-packages.
  - Fix lint and security warnings directly in code (e.g. use streaming `r.MultipartReader()` + `http.MaxBytesReader` instead of suppressing `ParseMultipartForm` with `//nolint:gosec`); avoid adding `//nolint` directives just to make CI pass.
- **Hot-Path Performance**:
  - Avoid reflection, unbounded goroutines, and per-event allocations in streaming/dispatch paths (`internal/bridge/app`, `internal/bridge/runner/acp`, `internal/service/hub.go`).
  - Fan out independent I/O calls concurrently (e.g. `sync.WaitGroup.Go` with bounded timeouts) rather than sequential round-trips.
  - Reuse bounded TTL caches (`internal/service/cache.go`) and paginated/indexed queries (`artifact_metadata`, `listAllPages`) — never N+1 query AX or MinIO on list endpoints.
  - Always bound HTTP/SSE bodies, event queues, and caches; preserve `*_bench_test.go` performance characteristics.
- **HTTP/1.1 & Envoy MITM Safety (Go 1.26)**:
  - When disabling HTTP/2 on a transport cloned from `http.DefaultTransport` (e.g. `newAIUpstreamTransport`), always set `Protocols` to HTTP/1.1 only **and** reset `TLSClientConfig.NextProtos = []string{"http/1.1"}` — `DefaultTransport.Clone()` inherits `NextProtos: ["h2", "http/1.1"]`, which otherwise negotiates `h2` ALPN with Envoy MITM while writing HTTP/1.1 wire bytes.
- **Concurrency & Correctness Invariants**:
  - Do not regress formal invariants in `internal/formal/verify_test.go` or `review_regression_test.go` / `bugs_prop_test.go` (auto-suspend vs active run TOCTOU, SSRF outbound guards, workspace symlink escapes, CSP `sandbox` on inline artifacts, fail-fast `HA_MODE=postgres`).
  - Never log or leak raw API keys, session tokens, or secret env vars (`maskTaskSecretEnv`).
- **Database Migrations**: Add new SQL files sequentially under `internal/infra/postgres/migrations/` (`00027_*.sql`+); never mutate already-shipped migrations.
- **AX Protobuf Compatibility**: `internal/infra/ax/ax.protoset` targets **AX `v0.4.0`**. Any AX version bump must verify wire compatibility of `TaskSpec` / `TaskStatus` / `TaskState` and `ax-runner-volume` against the target `ax-server`.
- **Zero-Dep SDKs**: Keep `pkg/sdk`, `sdk/ts`, and `sdk/python` strictly zero third-party runtime dependencies.

### Web Frontend (`web/`)
- **Full Bilingual i18n**: All user-facing strings must use `useI18n()` (`t('中文', 'English', vars)`) with both zh and en translations; update `web/src/lib/i18n.tsx` if adding localized built-in metadata.
- **Concise Copywriting**: Keep UI copy, empty states, labels, tooltips, and documentation direct and uncluttered. Avoid appending parenthetical explanations or asides like `（……）` / `(...)` in interface copy or docs; omit redundant background explanations or state them plainly as short sentences when truly needed.
- **Render Performance & Safety**:
  - Memoize TanStack Table `columns`, filtered arrays, and derived lists with `useMemo`; keep callbacks stable with `useCallback`.
  - Defensively coerce external API fields (e.g. `String(task.status?.state ?? '')`) so unexpected backend values never crash the SPA into a blank screen.
  - Keep `web/src/lib/urlState.ts` in sync when adding views or deep-link query params.
- **Embedded Assets**: After frontend edits, rebuild `web` and sync `web/dist/*` into `cmd/hub-server/webdist/` (keeping `.gitkeep`) before building `hub-server`.

### API & Docs Parity
- When adding/changing HTTP or Action JSON-RPC v1 endpoints or request/response schemas, update the RPC registry metadata (`internal/transport/httpapi/rpc_handlers_*.go` so `/rpc/v1/openapi.json` stays current), `web/src/types/api.ts`, and affected SDKs together.

## 4. Fast Verification Commands

Run the narrowest relevant check while iterating, then full checks before finishing:

```bash
# Targeted Go test (fastest loop)
go test -race -count=1 ./internal/service/... -run TestName

# Benchmarks (when touching hot paths)
go test -bench=. -benchmem ./internal/service ./internal/bridge/app ./internal/bridge/runner/builtin

# Full Go checks (CI parity)
gofmt -s -w cmd internal pkg
go vet ./...
go test -race -count=1 ./...
golangci-lint run --build-tags=e2e ./...

# PostgreSQL integration tests (when touching internal/infra/postgres)
APEX_TEST_POSTGRES_URL="postgres://..." go test -race -count=1 ./internal/infra/postgres

# Web UI & TS SDK
(cd web && npm run build && node --test src/__tests__/bugs_prop.test.mjs)
(cd sdk/ts && ../../web/node_modules/.bin/tsc -p tsconfig.json && npm test)

# Python SDK
PYTHONPATH=sdk/python/src python3 -m unittest discover -s sdk/python/tests -v
```

## 5. Local Kubernetes Deployment Workflow

> **Important**: The local Kubernetes cluster runs Helm release `apex` (`deploy/values-local.yaml`) in `ax-system` with `image: 127.0.0.1:30500/apex:latest` (`imagePullPolicy: Always`), exposed via NodePort `http://127.0.0.1:30080`. **Do not** blindly `kubectl apply -f deploy/resources.yaml` / `deploy/minio.yaml` / `deploy/postgres.yaml` over the cluster.

To deploy local code changes safely:

```bash
(cd web && npm run build)
rm -rf cmd/hub-server/webdist/* && cp -r web/dist/* cmd/hub-server/webdist/
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/hub-server ./cmd/hub-server
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/agent-bridge ./cmd/agent-bridge
chmod 0755 bin/hub-server bin/agent-bridge
docker build -t 127.0.0.1:30500/apex:latest -f - . <<'EOF'
FROM alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -u 1000 app
COPY --chmod=0755 bin/hub-server /app/bin/hub-server
COPY --chmod=0755 bin/agent-bridge /app/bin/agent-bridge
USER 1000
EXPOSE 8080
ENTRYPOINT ["/app/bin/hub-server"]
EOF
docker push 127.0.0.1:30500/apex:latest
kubectl -n ax-system rollout restart deployment/ax-platform
kubectl -n ax-system rollout status deployment/ax-platform --timeout=120s
curl -fsS http://127.0.0.1:30080/readyz
```
