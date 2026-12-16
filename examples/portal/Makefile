.PHONY: build run test

build:
	cd web && npm run build
	cp -R web/dist/. cmd/portal-server/webdist/
	go build -o bin/portal-server ./cmd/portal-server

run: build
	./bin/portal-server

test:
	go vet ./...
	go test -race -count=1 ./...
