FROM node:22-alpine AS web-builder
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY internal/ ./internal/
COPY cmd/ ./cmd/
COPY --from=web-builder /web/dist/ ./cmd/portal-server/webdist/
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/portal-server ./cmd/portal-server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
COPY --from=go-builder /out/portal-server /app/portal-server
USER 1000
EXPOSE 8090
ENTRYPOINT ["/app/portal-server"]
