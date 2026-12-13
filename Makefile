# Budgetting — common tasks. Reads .env for local runs.
SHELL := /bin/bash
-include .env
export

SQLC_IMAGE := sqlc/sqlc:1.30.0
GO_PKGS    := ./...

.PHONY: release help dev run build web web-dev test test-go test-web vet lint gate sqlc \
        migrate-up migrate-down migrate-version migrate-check db up down logs clean env e2e

help: ## list targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk -F':.*?## ' '{printf "  %-16s %s\n", $$1, $$2}'

env: ## create .env from .env.example with random secrets (never overwrites)
	@if [ -f .env ]; then echo ".env exists, leaving it alone"; exit 0; fi; \
	pw=$$(openssl rand -hex 16); \
	sed -e "s|^APP_ENCRYPTION_KEY=.*|APP_ENCRYPTION_KEY=$$(openssl rand -base64 32)|" \
	    -e "s|^SESSION_SECRET=.*|SESSION_SECRET=$$(openssl rand -hex 32)|" \
	    -e "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=$$pw|" \
	    -e "s|CHANGE_ME|$$pw|" .env.example > .env && chmod 600 .env && echo "wrote .env (secrets generated, not shown)"

db: ## start only Postgres (docker compose)
	docker compose up -d --wait postgres

run: ## run the Go server locally (uses .env, needs `make db`)
	go run ./cmd/server

dev: db ## run Go server + Vite dev server (http://localhost:5173)
	@trap 'kill 0' EXIT; go run ./cmd/server & (cd web && npm run dev) ; wait

web: ## build the SPA into web/dist (embedded by go:embed)
	cd web && npm ci --no-audit --no-fund && npm run build

build: web ## build bin/server with the embedded SPA
	CGO_ENABLED=0 go build -o bin/server ./cmd/server

vet: ## go vet
	go vet $(GO_PKGS)

test-go: ## go tests (needs Postgres for DB tests: `make db`)
	TESTDB_REQUIRED=$${TESTDB_REQUIRED:-1} go test -count=1 $(GO_PKGS)

test-web: ## web typecheck + unit tests
	cd web && npm run typecheck && npx vitest run --passWithNoTests

test: test-go test-web ## all tests

sqlc: ## regenerate internal/db/dbq from migrations + queries
	docker run --rm -u $$(id -u):$$(id -g) -v $(CURDIR):/src -w /src $(SQLC_IMAGE) generate

migrate-up: ## apply migrations to DATABASE_URL
	go run ./cmd/server migrate up

migrate-down: ## roll back one migration (N=all for everything)
	go run ./cmd/server migrate down $${N:-1}

migrate-version:
	go run ./cmd/server migrate version

migrate-check: ## up → down all → up on a throwaway DB
	TESTDB_REQUIRED=1 go test -count=1 -run TestMigrationsUpDownUp ./internal/db/

gate: vet test-go migrate-check web test-web ## phase gate: everything must be green

up: ## docker compose up (build)
	docker compose up -d --build --wait

IMAGE ?= ghcr.io/xenycx/budgetting
release: ## build + push the image for RivetPanel (make release VERSION=x.y.z)
	@test -n "$(VERSION)" || { echo "usage: make release VERSION=x.y.z"; exit 1; }
	docker build -t $(IMAGE):$(VERSION) -t $(IMAGE):latest .
	docker push $(IMAGE):$(VERSION)
	docker push $(IMAGE):latest

down:
	docker compose down

logs:
	docker compose logs -f app

clean:
	rm -rf bin web/dist/assets web/dist/index.html web/dist/favicon.svg
