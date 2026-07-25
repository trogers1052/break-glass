.PHONY: build test run fmt vet tidy docker-build docker-run

BINARY := break-glass
IMAGE   := ghcr.io/trogers1052/break-glass

build:
	go build -trimpath -o dist/$(BINARY) ./cmd/$(BINARY)

test:
	go test -race ./...

run:
	go run ./cmd/$(BINARY)

fmt:
	gofmt -w .

vet:
	go vet ./...

tidy:
	go mod tidy

docker-build:
	docker build -t $(IMAGE):latest .

docker-run:
	docker run --rm -p 8080:8080 $(IMAGE):latest
