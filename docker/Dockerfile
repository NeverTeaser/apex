# Multi-stage production Dockerfile: React (Vite) + Go static binaries (hub-server + agent-bridge)
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /web
COPY web/package.json web/package-lock.json* ./
RUN npm ci || npm install
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-builder
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-builder /web/dist ./cmd/hub-server/webdist
RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/hub-server ./cmd/hub-server \
 && CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/agent-bridge ./cmd/agent-bridge

FROM alpine:3.21
LABEL org.opencontainers.image.title="Apex Control Plane" \
      org.opencontainers.image.description="Apex multi-runtime Cloud Agent Platform control plane (hub-server + embedded Web UI + agent-bridge)" \
      org.opencontainers.image.source="https://github.com/NeverTeaser/apex" \
      org.opencontainers.image.licenses="Apache-2.0"

RUN apk add --no-cache ca-certificates && adduser -D -u 1000 app
COPY --from=go-builder --chmod=0755 /out/hub-server /app/bin/hub-server
COPY --from=go-builder --chmod=0755 /out/agent-bridge /app/bin/agent-bridge
USER 1000
EXPOSE 8080
ENTRYPOINT ["/app/bin/hub-server"]
