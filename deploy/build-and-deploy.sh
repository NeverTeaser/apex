#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

KUBECTL_CONTEXT="${KUBECTL_CONTEXT:-default}"
APEX_BASE_URL="${APEX_BASE_URL:-http://127.0.0.1/platform}"

mkdir -p bin cmd/hub-server/webdist

echo "[1/5] Building React + TanStack Table + Tailwind frontend..."
(cd web && npm ci && npm run build)
rm -rf cmd/hub-server/webdist/*
cp -r web/dist/* cmd/hub-server/webdist/
cp docs/AGENT_SPEC.md cmd/hub-server/spec.md

echo "[2/5] Running Go vet & unit tests..."
go vet ./...
go test -race -count=1 ./...

echo "[3/5] Building static Linux amd64 binaries..."
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o bin/hub-server ./cmd/hub-server
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o bin/agent-bridge ./cmd/agent-bridge
chmod 0755 bin/hub-server bin/agent-bridge
ls -lh bin/hub-server bin/agent-bridge

echo "[4/5] Deploying PostgreSQL + MinIO + Apex to Kubernetes (context=${KUBECTL_CONTEXT})..."
if ! kubectl --context "${KUBECTL_CONTEXT}" -n ax-system get secret apex-secrets >/dev/null 2>&1; then
  echo "ERROR: Secret ax-system/apex-secrets not found."
  echo "Copy deploy/secrets.example.yaml -> deploy/secrets.yaml, set strong passwords, and run:"
  echo "  kubectl --context ${KUBECTL_CONTEXT} apply -f deploy/secrets.yaml"
  exit 1
fi

kubectl --context "${KUBECTL_CONTEXT}" apply -f deploy/postgres.yaml
kubectl --context "${KUBECTL_CONTEXT}" apply -f deploy/minio.yaml
kubectl --context "${KUBECTL_CONTEXT}" apply -f deploy/resources.yaml
kubectl --context "${KUBECTL_CONTEXT}" -n ax-system rollout status deployment/ax-hub-postgres --timeout=90s
kubectl --context "${KUBECTL_CONTEXT}" -n ax-system rollout status deployment/ax-minio --timeout=90s
kubectl --context "${KUBECTL_CONTEXT}" -n ax-system rollout restart deployment/ax-platform
kubectl --context "${KUBECTL_CONTEXT}" -n ax-system rollout status deployment/ax-platform --timeout=90s

echo "[5/5] Deployed successfully!"
echo "Apex UI:      ${APEX_BASE_URL}/"
echo "Health Check: curl -s ${APEX_BASE_URL}/healthz"
