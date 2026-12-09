VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: ui build release test check ticket dev clean

ui:
	cd web && npm ci && npm run build

build:
	go build -o bin/solarview ./cmd/solarview

release: ui
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/solarview ./cmd/solarview

test:
	go vet ./...
	go test ./...

# Everything an agent must pass before committing.
check:
	@unformatted="$$(gofmt -l $$(git ls-files '*.go'))"; \
	if [ -n "$$unformatted" ]; then echo "gofmt needed (run gofmt -w):"; echo "$$unformatted"; exit 1; fi
	go vet ./...
	go test ./...
	@test -d web/node_modules || (echo "web/node_modules missing: run 'cd web && npm ci'"; exit 1)
	cd web && npx --no-install vue-tsc --noEmit

# Prompts for the id and title. Non-interactive: make ticket ID=battery-temp TITLE="..."
ticket:
	@scripts/new-ticket.sh "$(ID)" "$(TITLE)"

dev:
	go run ./cmd/solarview --dev --data-dir ./data

clean:
	rm -rf bin
