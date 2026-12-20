# L0wkey Cloudpanel — developer & release tasks
# Requires: Go >= 1.26, Node >= 20.9, pnpm >= 9 (corepack enable), Docker (for dev deps & image builds).
# On Windows use scripts/*.ps1 equivalents or run these targets from WSL.

SHELL := /usr/bin/env bash
VERSION ?= $(shell node -p "require('./apps/web/package.json').version" 2>/dev/null || echo 0.1.0)
CHANNEL ?= stable
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
API_LDFLAGS = -s -w -X github.com/lowkey-cloudpanel/lowkey/services/api/internal/version.Version=$(VERSION) -X github.com/lowkey-cloudpanel/lowkey/services/api/internal/version.Commit=$(COMMIT) -X github.com/lowkey-cloudpanel/lowkey/services/api/internal/version.BuildDate=$(BUILD_DATE) -X github.com/lowkey-cloudpanel/lowkey/services/api/internal/version.Channel=$(CHANNEL)
APP_LDFLAGS = -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.buildDate=$(BUILD_DATE)

.PHONY: help deps dev-deps api-dev web-dev agent-dev sync-installers build-linux build-web build-release build test test-go test-web lint typecheck fmt vet compose-up compose-down compose-logs clean

help:
	@echo "L0wkey Cloudpanel targets:"
	@echo "  deps            Install Go module deps and pnpm workspace packages"
	@echo "  dev-deps        Start PostgreSQL + Redis for local development (Docker)"
	@echo "  api-dev         Run the API locally on :8080 (auto-migrate, dev config)"
	@echo "  web-dev         Run the Next.js dashboard on :3000 (rewrites /api to :8080)"
	@echo "  agent-dev       Run the agent locally (Linux + Docker required)"
	@echo "  sync-installers Copy installer/*.sh into the API embed directory"
	@echo "  build-linux     Build static Linux binaries into bin/linux/"
	@echo "  build-web       Production build of the dashboard"
	@echo "  build-release   Signed/unsigned Linux release bundle into dist/"
	@echo "  test            Go unit tests + web typecheck + lint"
	@echo "  compose-up      Start the Docker Compose stack (needs .env)"
	@echo "  clean           Remove build outputs"

deps:
	go work sync
	pnpm install

dev-deps:
	docker compose up -d postgres redis

api-dev:
	LOWKEY_ENV=development LOWKEY_AUTO_MIGRATE=true \
	LOWKEY_DATABASE_URL=$${LOWKEY_DATABASE_URL:-postgres://lowkey:lowkey_dev_pw@127.0.0.1:5432/lowkey?sslmode=disable} \
	LOWKEY_REDIS_URL=$${LOWKEY_REDIS_URL:-redis://127.0.0.1:6379/0} \
	go run ./services/api/cmd/lowkey-api serve

web-dev:
	pnpm --filter @lowkey/web dev

agent-dev:
	sudo go run ./services/agent/cmd/lowkey-agent run --config /etc/lowkey/agent/config.json

sync-installers:
	bash scripts/sync-installers.sh

build-linux: sync-installers
	mkdir -p bin/linux services/api/internal/downloads/files
	# Build the agent first and embed it into the API so /node.sh can download it.
	cd services/agent && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(APP_LDFLAGS)" -o ../../bin/linux/lowkey-agent ./cmd/lowkey-agent
	cp bin/linux/lowkey-agent services/api/internal/downloads/files/lowkey-agent-linux-amd64
	cd services/api && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(API_LDFLAGS)" -o ../../bin/linux/lowkey-api ./cmd/lowkey-api
	cd cli/lowkey && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(APP_LDFLAGS)" -o ../../bin/linux/lowkey .

build-web:
	pnpm --filter @lowkey/web build

build-release: sync-installers
	LOWKEY_RELEASE_SIGNING_KEY=$(LOWKEY_RELEASE_SIGNING_KEY) bash scripts/build-release.sh --version $(VERSION) --channel $(CHANNEL)

test: test-go test-web

test-go:
	go test ./services/api/... ./services/agent/... ./cli/lowkey/...
	cd pkg/protocol && go test ./...

test-web:
	pnpm --filter @lowkey/web typecheck
	pnpm --filter @lowkey/web lint

typecheck:
	pnpm --filter @lowkey/web typecheck

lint:
	pnpm --filter @lowkey/web lint

fmt:
	gofmt -w pkg services cli

vet:
	go vet ./services/api/... ./services/agent/... ./cli/lowkey/...

compose-up:
	docker compose up -d --build

compose-down:
	docker compose down

compose-logs:
	docker compose logs -f --tail=100

clean:
	rm -rf bin dist apps/web/.next .lowkey
