# RepoAtlas — tareas de desarrollo.
SHELL := /bin/bash
GOLANGCI ?= $(shell command -v golangci-lint 2>/dev/null || echo $(HOME)/go/bin/golangci-lint)
export TEST_DATABASE_URL ?= postgres://repoatlas:repoatlas@localhost:5432/repoatlas_test?sslmode=disable

.PHONY: gate csindex tsindex help dev db api worker web seed-demo test test-go test-web e2e lint generate ai-bridge ai-check eval-ai build up down

help: ## Lista las tareas
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*## "}{printf "  %-12s %s\n",$$1,$$2}'

db: ## Levanta Postgres 16 (docker) y crea la base de tests
	docker compose up -d --wait postgres
	-@docker compose exec -T postgres psql -U repoatlas -tc "SELECT 1 FROM pg_database WHERE datname='repoatlas_test'" | grep -q 1 || docker compose exec -T postgres psql -U repoatlas -c "CREATE DATABASE repoatlas_test" >/dev/null

dev: db ## API (análisis inline) + web con recarga, contra Postgres en docker
	@[ -d web/node_modules ] || (cd web && npm ci)
	@trap 'kill 0' EXIT; \
	  ANALYSIS_INLINE=true go run ./cmd/api serve & \
	  (cd web && npm run dev) & \
	  wait

api: ## Sólo la API
	go run ./cmd/api serve

worker: ## Sólo el worker (river)
	go run ./cmd/worker

web: ## Sólo el frontend (Vite)
	cd web && npm run dev

seed-demo: db ## Carga el workspace de demo "acme" (7 repos sintéticos)
	go run ./cmd/api seed-demo

test: test-go test-web ## Tests de Go (incluye goldens e integración con Postgres) y del frontend

test-go: db
	go test ./...

test-web:
	@[ -d web/node_modules ] || (cd web && npm ci)
	cd web && npm run typecheck && npm test

e2e: ## Playwright (requiere API con seed-demo y Vite corriendo: make dev)
	cd web && npm run e2e

gate: ## Compuerta de validación: build, tests, lint, frontend y regresión del análisis sobre repos reales
	scripts/gate.sh

lint: ## golangci-lint + tsc
	$(GOLANGCI) run ./...
	cd web && npm run typecheck

generate: ## Regenera sqlc y los goldens
	sqlc generate
	go test ./internal/analysis/pipeline -update

build: csindex tsindex ## Binarios en ./bin y bundle web
	go build -o bin/api ./cmd/api
	go build -o bin/worker ./cmd/worker
	cd web && npm run build

csindex: ## Analizador de C# (Roslyn, requiere el SDK de .NET) en ./bin/csindex
	cd tools/csindex && DOTNET_CLI_TELEMETRY_OPTOUT=1 dotnet publish -c Release -o ../../bin/csindex --nologo -v quiet

tsindex: ## Analizador de TypeScript/JavaScript (compilador de TypeScript, requiere Node) en ./tools/tsindex
	cd tools/tsindex && npm ci --omit=dev --no-audit --no-fund --ignore-scripts

ai-bridge: ## Puente host→docker para agy (Antigravity CLI) en 127.0.0.1:8765
	go run ./cmd/api ai-bridge

ai-check: ## Muestra qué proveedores de IA responden (agy → LM Studio → Anthropic)
	go run ./cmd/api ai-check

eval-ai: db ## Evalúa el agente con 19 preguntas sobre el demo
	go run ./cmd/api eval-ai

up: ## docker compose up --build
	docker compose up --build

down:
	docker compose down
