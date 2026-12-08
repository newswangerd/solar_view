VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: ui build release test dev clean

ui:
	cd web && npm ci && npm run build

build:
	go build -o bin/solarview ./cmd/solarview

release: ui
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/solarview ./cmd/solarview

test:
	go vet ./...
	go test ./...

dev:
	go run ./cmd/solarview --dev --data-dir ./data

clean:
	rm -rf bin
