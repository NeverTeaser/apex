# Contributing to Apex

Thank you for considering contributing to **Apex**! We welcome bug reports, feature proposals, documentation improvements, runtime integrations, and pull requests.

## Prerequisites

- Go 1.26+
- Node.js 20+ (for the React Web Console and TypeScript SDK)
- Python 3.9+ (for the Python SDK tests)
- `golangci-lint` v2 (for local lint parity with CI)
- Optional: Docker & a Kubernetes / K3s cluster with AX Server + PostgreSQL + MinIO for live E2E tests

## Development Setup

```bash
git clone https://github.com/NeverTeaser/apex.git
cd apex

# Install Web Console dependencies
cd web && npm ci && cd ..

# Run fast checks
go vet ./...
go test -race -count=1 ./...
```

## Engineering Guidelines

1. **Modularity & File Size**: Keep production `.go` files focused and concise (CI enforces a 500-line cap via `revive` `file-length-limit` in `.golangci.yml`). Fix linter and security issues directly rather than suppressing them with `//nolint`.
2. **Protocol & SDK Parity**: When adding or changing Action JSON-RPC v1 endpoints, update the RPC registry metadata in `internal/transport/httpapi/rpc_handlers_*.go` (which drives `/rpc/v1/openapi.json` and `/rpc/v1/docs`), `web/src/types/api.ts`, and affected SDKs. Keep `pkg/sdk`, `sdk/ts`, and `sdk/python` strictly zero third-party runtime dependencies.
3. **Bilingual Web UI**: All user-facing console strings must provide both Chinese and English translations via `useI18n()`.
4. **Database Migrations**: Add new SQL migrations sequentially under `internal/infra/postgres/migrations/`; never mutate previously released migrations.
5. **Security & Invariants**: Preserve existing formal invariant tests in `internal/formal/` and regression tests across `internal/service/` and `internal/bridge/`.

## Verification Before Opening a PR

```bash
gofmt -s -w cmd internal pkg examples
go vet ./...
go test -race -count=1 ./...
golangci-lint run --build-tags=e2e ./...

(cd web && npm run build && node --test src/__tests__/bugs_prop.test.mjs)
(cd sdk/ts && ../../web/node_modules/.bin/tsc -p tsconfig.json && npm test)
PYTHONPATH=sdk/python/src python3 -m unittest discover -s sdk/python/tests -v
```

If you have PostgreSQL 17 running locally and modified `internal/infra/postgres/`, also run:

```bash
APEX_TEST_POSTGRES_URL="postgres://..." go test -race -count=1 ./internal/infra/postgres
```

## Pull Request Process

- Use clear, conventional commit messages (e.g. `feat(hitl): ...`, `fix(acp): ...`, `docs: ...`).
- Keep PRs scoped to a single feature or bug fix with accompanying unit or regression tests.
- All CI checks (`Lint`, `Go Test & Build`, `PostgreSQL 17 Integration`, `Web UI & TS SDK`, `Python SDK`) must pass before merge.

## License

By contributing to Apex, you agree that your contributions will be licensed under the [Apache License 2.0](LICENSE).
