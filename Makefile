.PHONY: help fmt vet lint test build-web build-go build deploy clean

help:
	@echo "AX Agent Hub Makefile"
	@echo "  make lint       - Run golangci-lint (v2)"
	@echo "  make test       - Run Go unit tests and go vet"
	@echo "  make build-web  - Build React + TanStack Table + Tailwind frontend into cmd/hub-server/webdist"
	@echo "  make build-go   - Compile static Linux amd64 hub-server and agent-bridge binaries"
	@echo "  make deploy     - Build web + Go binaries and deploy to local K3s"

fmt:
	gofmt -s -w cmd internal pkg examples

vet:
	go vet ./...

lint:
	golangci-lint run --build-tags=e2e ./...

test: vet
	go test -race -count=1 ./...

build-web:
	cd web && npm run build
	rm -rf cmd/hub-server/webdist/*
	cp -r web/dist/* cmd/hub-server/webdist/

build-go:
	mkdir -p bin
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o bin/hub-server ./cmd/hub-server
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o bin/agent-bridge ./cmd/agent-bridge
	chmod 0755 bin/hub-server bin/agent-bridge

build: build-web build-go

deploy:
	bash deploy/build-and-deploy.sh

clean:
	rm -rf bin/hub-server bin/agent-bridge web/dist cmd/hub-server/webdist/*
