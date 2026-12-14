# ZTMF Development Environment Makefile

# Use bash (not the default /bin/sh, which on macOS is bash in POSIX mode and
# treats `echo -n` as a literal argument, breaking JWT generation).
SHELL := /bin/bash

# Single source of truth for the local API port
API_PORT ?= 8080
# Postgres host port for the local dev compose stack. Overridable per worktree
# (e.g. impl sets 54322) so dev and impl can run side by side without colliding
# on the published host port. Container isolation is handled by COMPOSE_PROJECT_NAME.
DB_PORT ?= 54321
# Decoder ring: one deployment per catalog, CMS ARS for the
# OpDivs in DECODER_RING_ARS_OPDIVS and NIST SP 800-53 for the rest, each run
# locally with decoder ring's `make dev DEV_APP_PORT=…`. The API container
# reaches them through the host; browsers open links on localhost.
DECODER_RING_ARS_URL ?= http://host.docker.internal:3010
DECODER_RING_ARS_PUBLIC_URL ?= http://localhost:3010
DECODER_RING_NIST_URL ?= http://host.docker.internal:3011
DECODER_RING_NIST_PUBLIC_URL ?= http://localhost:3011
DECODER_RING_ARS_OPDIVS ?= CMS
# The checkouts full-stack-up runs beside this one. They default to siblings of the
# main checkout, so a git worktree of ztmf finds the same ones. Decoder ring's dev
# server listens on the port in DECODER_RING_ARS_PUBLIC_URL.
REPOS_DIR ?= $(abspath $(dir $(shell git rev-parse --path-format=absolute --git-common-dir 2>/dev/null))..)
UI_DIR ?= $(REPOS_DIR)/ztmf-ui
DR_DIR ?= $(REPOS_DIR)/zt-decoder-ring
DR_PORT ?= $(lastword $(subst :, ,$(patsubst %/,%,$(DECODER_RING_ARS_PUBLIC_URL))))

# Emberfall E2E runner install, resolved per platform. Releases are published as
# emberfall_{Darwin,Linux}_{arm64,x86_64,i386}.tar.gz, so a hardcoded Linux URL
# hands macOS (Apple Silicon) developers a binary that will not execute. Detect
# the host OS/arch and build the matching asset URL. Override any var as needed,
# e.g. `make install-emberfall EMBERFALL_BIN_DIR=$HOME/.local/bin`.
EMBERFALL_VERSION ?= v0.4.1
EMBERFALL_OS := $(shell uname -s)
EMBERFALL_UNAME_M := $(shell uname -m)
EMBERFALL_ARCH := $(if $(filter arm64 aarch64,$(EMBERFALL_UNAME_M)),arm64,$(if $(filter i386 i686,$(EMBERFALL_UNAME_M)),i386,x86_64))
EMBERFALL_ASSET := emberfall_$(EMBERFALL_OS)_$(EMBERFALL_ARCH).tar.gz
EMBERFALL_URL := https://github.com/aquia-inc/emberfall/releases/download/$(EMBERFALL_VERSION)/$(EMBERFALL_ASSET)
# Checksums file is published per release as emberfall_<version-no-v>_checksums.txt.
EMBERFALL_CHECKSUMS_URL := https://github.com/aquia-inc/emberfall/releases/download/$(EMBERFALL_VERSION)/emberfall_$(patsubst v%,%,$(EMBERFALL_VERSION))_checksums.txt
# Default to a user-writable dir: /usr/local/bin is root-owned (and often absent
# on Apple Silicon, where Homebrew lives under /opt/homebrew), so it fails the
# install without sudo. Override for a system-wide install, e.g.
# `make install-emberfall EMBERFALL_BIN_DIR=/usr/local/bin`.
EMBERFALL_BIN_DIR ?= $(HOME)/.local/bin

.PHONY: decoder-ring-fixtures dev-setup dev-up dev-down dev-logs generate-jwt generate-openapi lint-openapi clean help test-empire-data test test-unit test-integration test-coverage test-coverage-view test-coverage-text test-build test-e2e test-full install-emberfall full-stack-up full-stack-down full-stack-status frontend-env db-shell-dev db-shell-prod db-forward-dev db-forward-prod check-questionnaire-versions

# Default target
help:
	@echo "ZTMF Development Environment"
	@echo ""
	@echo "Development:"
	@echo "  make dev-setup       Create development docker-compose file and start services"
	@echo "  make dev-up          Start backend services only"
	@echo "  make dev-down        Stop backend services only"
	@echo "  make dev-logs        Show backend service logs"
	@echo "  make frontend-env    Generate frontend .env.development.local (auto-login token)"
	@echo "  make full-stack-up   Start the API, the UI and decoder ring together (WITH_DR=no skips it)"
	@echo "  make full-stack-down Stop what full-stack-up started"
	@echo "  make full-stack-status Show what is running and whether each app answers"
	@echo "  make clean           Clean up generated files"
	@echo ""
	@echo "Testing:"
	@echo "  make test                Run all tests"
	@echo "  make test-unit           Run unit tests only (fast)"
	@echo "  make test-build          Build all binaries (API + Lambdas)"
	@echo "  make test-integration    Run integration tests"
	@echo "  make test-coverage       Run tests and generate HTML coverage report"
	@echo "  make test-coverage-view  Open HTML coverage report in browser"
	@echo "  make test-coverage-text  Show coverage summary in terminal"
	@echo "  make test-e2e            Run Emberfall E2E tests"
	@echo "  make install-emberfall   Install the Emberfall E2E runner for this OS/arch"
	@echo "  make test-full           Run all tests including E2E (comprehensive)"
	@echo ""
	@echo "Authentication:"
	@echo "  make generate-jwt     Generate JWT token for testing (requires EMAIL variable)"
	@echo "  make test-empire-data Generate JWT tokens for Empire test users"
	@echo ""
	@echo "API spec:"
	@echo "  make generate-openapi Regenerate backend/openapi.yaml from Go handler annotations"
	@echo "  make lint-openapi     Lint backend/openapi.yaml with Redocly (correctness gate)"
	@echo ""
	@echo "Aurora access (replaces EC2 bastion, requires aws-vault / SSO):"
	@echo "  make db-shell-<env>   Drop a shell in an ops Fargate task (run psql inside)"
	@echo "  make db-forward-<env> Port-forward Aurora:5432 to localhost:15433 (local psql)"
	@echo "  make check-questionnaire-versions  Version integrity check after 0071 (PG* env vars)"
	@echo ""
	@echo "Examples:"
	@echo "  make dev-setup                           # Full dev environment setup"
	@echo "  make decoder-ring-fixtures               # Refresh the Decoder Ring contract fixtures from running Decoder Rings"
	@echo "  make test                                 # Run all tests"
	@echo "  make generate-jwt EMAIL=test@example.com # Generate JWT for specific user"
	@echo "  make test-empire-data                    # Get tokens for Star Wars test users"

# Create compose-dev.yml and start services
dev-setup: backend/compose-dev.yml backend/dev.compose.env
	@git config core.hooksPath .hooks 2>/dev/null || true
	@echo "🚀 Starting development environment..."
	cd backend && docker compose -f compose-dev.yml up -d --build
	@echo "✅ Development environment ready!"
	@echo "📡 API available at: http://localhost:$(API_PORT)"
	@echo "🗄️  Database available at: localhost:$(DB_PORT)"
	@echo ""
	@echo "🧪 Ready to test! Run:"
	@echo "  make test-empire-data    # Get JWT tokens for all test users"
	@echo ""
	@echo "📋 Example API tests:"
	@echo "  # Basic current user info:"
	@echo "  curl -H \"Authorization: TOKEN\" \"http://localhost:$(API_PORT)/api/v1/users/current\""
	@echo ""
	@echo "  # Scores with pillar breakdown (new feature):"
	@echo "  curl -H \"Authorization: TOKEN\" \"http://localhost:$(API_PORT)/api/v1/scores/aggregate?include_pillars=true\""
	@echo ""
	@echo "  # List all FISMA systems:"
	@echo "  curl -H \"Authorization: TOKEN\" \"http://localhost:$(API_PORT)/api/v1/fismasystems\""
	@echo ""
	@echo "💡 Replace TOKEN with output from 'make test-empire-data'"

# Generate the compose-dev.yml file (PHONY so it always regenerates and devs
# never run a stale on-disk copy that predates Makefile changes)
.PHONY: backend/compose-dev.yml
backend/compose-dev.yml:
	@echo "📝 Creating compose-dev.yml..."
	@echo "# Generated development docker-compose file" > backend/compose-dev.yml
	@echo "# DO NOT EDIT - Managed by Makefile" >> backend/compose-dev.yml
	@echo "" >> backend/compose-dev.yml
	@echo "services:" >> backend/compose-dev.yml
	@echo "  postgre:" >> backend/compose-dev.yml
	@echo "    image: postgres:16.8" >> backend/compose-dev.yml
	@echo "    env_file:" >> backend/compose-dev.yml
	@echo "      - dev.compose.env" >> backend/compose-dev.yml
	@echo "    ports:" >> backend/compose-dev.yml
	@echo "      - \"$(DB_PORT):$(DB_PORT)\"" >> backend/compose-dev.yml
	@echo "    volumes:" >> backend/compose-dev.yml
	@echo "      - postgres_data:/var/lib/postgresql/data" >> backend/compose-dev.yml
	@echo "    command: -p $(DB_PORT)" >> backend/compose-dev.yml
	@echo "    healthcheck:" >> backend/compose-dev.yml
	@echo "      test: [\"CMD-SHELL\", \"pg_isready -U admin -d ztmf -p $(DB_PORT)\"]" >> backend/compose-dev.yml
	@echo "      interval: 5s" >> backend/compose-dev.yml
	@echo "      timeout: 5s" >> backend/compose-dev.yml
	@echo "      retries: 5" >> backend/compose-dev.yml
	@echo "" >> backend/compose-dev.yml
	@echo "  api:" >> backend/compose-dev.yml
	@echo "    build:" >> backend/compose-dev.yml
	@echo "      context: ." >> backend/compose-dev.yml
	@echo "      dockerfile: Dockerfile" >> backend/compose-dev.yml
	@echo "    command: [\"/usr/local/bin/ztmfapi\"]" >> backend/compose-dev.yml
	@echo "    env_file:" >> backend/compose-dev.yml
	@echo "      - dev.compose.env" >> backend/compose-dev.yml
	@echo "    environment:" >> backend/compose-dev.yml
	@echo "      # Override dev.compose.env's host-facing DB_ENDPOINT (localhost)" >> backend/compose-dev.yml
	@echo "      # with the docker-compose service name so the api container can" >> backend/compose-dev.yml
	@echo "      # reach postgres over the internal docker network." >> backend/compose-dev.yml
	@echo "      DB_ENDPOINT: postgre" >> backend/compose-dev.yml
	@echo "    extra_hosts:" >> backend/compose-dev.yml
	@echo "      - \"host.docker.internal:host-gateway\"" >> backend/compose-dev.yml
	@echo "    ports:" >> backend/compose-dev.yml
	@echo "      - \"$(API_PORT):$(API_PORT)\"" >> backend/compose-dev.yml
	@echo "    volumes:" >> backend/compose-dev.yml
	@echo "      - ./_test_data_empire.sql:/app/_test_data_empire.sql:ro" >> backend/compose-dev.yml
	@echo "    depends_on:" >> backend/compose-dev.yml
	@echo "      postgre:" >> backend/compose-dev.yml
	@echo "        condition: service_healthy" >> backend/compose-dev.yml
	@echo "" >> backend/compose-dev.yml
	@echo "volumes:" >> backend/compose-dev.yml
	@echo "  postgres_data:" >> backend/compose-dev.yml
	@echo "✅ compose-dev.yml created"

# Create dev.compose.env for development (PHONY so it always regenerates)
.PHONY: backend/dev.compose.env
backend/dev.compose.env:
	@echo "📝 Creating dev.compose.env for development..."
	@echo "# Development environment file - Generated by Makefile" > backend/dev.compose.env
	@echo "# Fixed password for local development" >> backend/dev.compose.env
	@echo "" >> backend/dev.compose.env
	@echo "# for postgre container" >> backend/dev.compose.env
	@echo "POSTGRES_DB=ztmf" >> backend/dev.compose.env
	@echo "POSTGRES_USER=admin" >> backend/dev.compose.env
	@echo "POSTGRES_PASSWORD=localdevpassword" >> backend/dev.compose.env
	@echo "" >> backend/dev.compose.env
	@echo "# Shared by api container (docker compose) and host shell (make test-full, pre-push hook)." >> backend/dev.compose.env
	@echo "# Host needs localhost:$(DB_PORT) (port-mapped); the api container's DB_ENDPOINT is overridden" >> backend/dev.compose.env
	@echo "# to the docker service name 'postgre' in compose-dev.yml's environment: block." >> backend/dev.compose.env
	@echo "DB_ENDPOINT=localhost" >> backend/dev.compose.env
	@echo "DB_PORT=$(DB_PORT)" >> backend/dev.compose.env
	@echo "DB_NAME=ztmf" >> backend/dev.compose.env
	@echo "DB_USER=admin" >> backend/dev.compose.env
	@echo "DB_PASS=localdevpassword" >> backend/dev.compose.env
	@echo "DB_POPULATE=/app/_test_data_empire.sql" >> backend/dev.compose.env
	@echo "" >> backend/dev.compose.env
	@echo "# for api auth handling" >> backend/dev.compose.env
	@echo "AUTH_HS256_SECRET=zeroTrust" >> backend/dev.compose.env
	@echo "AUTH_HEADER_FIELD=Authorization" >> backend/dev.compose.env
	@echo "" >> backend/dev.compose.env
	@echo "# api server settings" >> backend/dev.compose.env
	@echo "PORT=$(API_PORT)" >> backend/dev.compose.env
	@echo "ENVIRONMENT=local" >> backend/dev.compose.env
	@echo "" >> backend/dev.compose.env
	@echo "# decoder ring controls on questions; unreachable is fine" >> backend/dev.compose.env
	@echo "DECODER_RING_ARS_URL=$(DECODER_RING_ARS_URL)" >> backend/dev.compose.env
	@echo "DECODER_RING_ARS_PUBLIC_URL=$(DECODER_RING_ARS_PUBLIC_URL)" >> backend/dev.compose.env
	@echo "DECODER_RING_NIST_URL=$(DECODER_RING_NIST_URL)" >> backend/dev.compose.env
	@echo "DECODER_RING_NIST_PUBLIC_URL=$(DECODER_RING_NIST_PUBLIC_URL)" >> backend/dev.compose.env
	@echo "DECODER_RING_ARS_OPDIVS=$(DECODER_RING_ARS_OPDIVS)" >> backend/dev.compose.env
	@echo "✅ dev.compose.env created"

# Start development services
dev-up: backend/compose-dev.yml backend/dev.compose.env
	@if docker ps | grep -q backend-api-1; then \
		echo "✅ Development services already running"; \
	else \
		echo "🚀 Starting development services..."; \
		cd backend && docker compose -f compose-dev.yml up -d --build; \
	fi

# Stop development services
dev-down:
	@echo "🛑 Stopping development services..."
	cd backend && docker compose -f compose-dev.yml down

# Show service logs
dev-logs:
	cd backend && docker compose -f compose-dev.yml logs -f

# Generate JWT token for testing
generate-jwt:
	@if [ -z "$(EMAIL)" ]; then \
		echo "❌ ERROR: EMAIL variable required"; \
		echo "Usage: make generate-jwt EMAIL=your.email@example.com"; \
		exit 1; \
	fi
	@echo "🔑 Generating JWT token for: $(EMAIL)"
	@echo "Header (base64):"
	@echo -n '{"alg":"HS256"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='
	@echo ""
	@echo "Payload (base64):"
	@echo -n '{"email":"$(EMAIL)"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='
	@echo ""
	@echo "Signature:"
	@HEADER=$$(echo -n '{"alg":"HS256"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	PAYLOAD=$$(echo -n '{"email":"$(EMAIL)"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	SIGNATURE=$$(echo -n "$$HEADER.$$PAYLOAD" | openssl dgst -sha256 -hmac 'zeroTrust' -binary | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	echo "$$SIGNATURE"
	@echo ""
	@echo "🎯 Complete JWT Token:"
	@HEADER=$$(echo -n '{"alg":"HS256"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	PAYLOAD=$$(echo -n '{"email":"$(EMAIL)"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	SIGNATURE=$$(echo -n "$$HEADER.$$PAYLOAD" | openssl dgst -sha256 -hmac 'zeroTrust' -binary | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	echo "$$HEADER.$$PAYLOAD.$$SIGNATURE"
	@echo ""
	@echo "📋 Test with curl:"
	@HEADER=$$(echo -n '{"alg":"HS256"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	PAYLOAD=$$(echo -n '{"email":"$(EMAIL)"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	SIGNATURE=$$(echo -n "$$HEADER.$$PAYLOAD" | openssl dgst -sha256 -hmac 'zeroTrust' -binary | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	echo "curl -H \"Authorization: $$HEADER.$$PAYLOAD.$$SIGNATURE\" \"http://localhost:$(API_PORT)/api/v1/users/current\""

# Generate JWT tokens for Empire test users
test-empire-data:
	@echo "🏴 Imperial Test Users and JWT Tokens"
	@echo ""
	@echo "👑 ADMIN - Grand Moff Tarkin:"
	@HEADER=$$(echo -n '{"alg":"HS256"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	PAYLOAD=$$(echo -n '{"email":"Grand.Moff@DeathStar.Empire"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	SIGNATURE=$$(echo -n "$$HEADER.$$PAYLOAD" | openssl dgst -sha256 -hmac 'zeroTrust' -binary | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	echo "  EMAIL: Grand.Moff@DeathStar.Empire"; \
	echo "  TOKEN: $$HEADER.$$PAYLOAD.$$SIGNATURE"
	@echo ""
	@echo "🚢 ISSO - Admiral Piett (Executor Systems):"
	@HEADER=$$(echo -n '{"alg":"HS256"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	PAYLOAD=$$(echo -n '{"email":"Admiral.Piett@executor.empire"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	SIGNATURE=$$(echo -n "$$HEADER.$$PAYLOAD" | openssl dgst -sha256 -hmac 'zeroTrust' -binary | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	echo "  EMAIL: Admiral.Piett@executor.empire"; \
	echo "  TOKEN: $$HEADER.$$PAYLOAD.$$SIGNATURE"
	@echo ""
	@echo "❄️  ISSO - General Veers (Death Star Systems):"
	@HEADER=$$(echo -n '{"alg":"HS256"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	PAYLOAD=$$(echo -n '{"email":"Commander.Veers@hoth.empire"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	SIGNATURE=$$(echo -n "$$HEADER.$$PAYLOAD" | openssl dgst -sha256 -hmac 'zeroTrust' -binary | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	echo "  EMAIL: Commander.Veers@hoth.empire"; \
	echo "  TOKEN: $$HEADER.$$PAYLOAD.$$SIGNATURE"
	@echo ""
	@echo "🛡️  ISSO - Director Krennic (Shield Generator Systems):"
	@HEADER=$$(echo -n '{"alg":"HS256"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	PAYLOAD=$$(echo -n '{"email":"Director.Krennic@scarif.empire"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	SIGNATURE=$$(echo -n "$$HEADER.$$PAYLOAD" | openssl dgst -sha256 -hmac 'zeroTrust' -binary | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	echo "  EMAIL: Director.Krennic@scarif.empire"; \
	echo "  TOKEN: $$HEADER.$$PAYLOAD.$$SIGNATURE"
	@echo ""
	@echo "📋 Test with pillar scores:"
	@HEADER=$$(echo -n '{"alg":"HS256"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	PAYLOAD=$$(echo -n '{"email":"Grand.Moff@DeathStar.Empire"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	SIGNATURE=$$(echo -n "$$HEADER.$$PAYLOAD" | openssl dgst -sha256 -hmac 'zeroTrust' -binary | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	echo "curl -H \"Authorization: $$HEADER.$$PAYLOAD.$$SIGNATURE\" \"http://localhost:$(API_PORT)/api/v1/scores/aggregate?include_pillars=true\""

# Clean up generated files
clean:
	@echo "🧹 Cleaning up generated files..."
	@rm -f backend/compose-dev.yml backend/dev.compose.env backend/dev-postgres.crt backend/dev-postgres.key backend/dev-postgres-certs backend/dev-postgres-init.sh
	@echo "✅ Clean complete"

# Test targets
# Regenerate the OpenAPI spec from swag annotations on the Go handlers. The spec
# is generated, never hand-edited; CI fails if a commit leaves it out of date
# (see .github/workflows/analysis.yml). swag v2 emits OpenAPI 3.1 with --v3.1.
# Like the other targets this assumes a host `go`; on a machine without one, run
# the equivalent in a container (see backend CLAUDE.md / the swag tool dep).
generate-openapi:
	@echo "📝 Generating OpenAPI spec from Go handler annotations..."
	cd backend && go tool swag init -g cmd/api/main.go --dir ./ --parseInternal --v3.1 --outputTypes yaml -o ./ && mv swagger.yaml openapi.yaml
	@echo "✅ Wrote backend/openapi.yaml"

# Lint the generated spec for correctness (the drift check only proves it matches
# the annotations, not that the annotations are valid). Same pinned image and
# config the CI OpenAPI-Spec-Check job uses; rule relaxations are in
# backend/redocly.yaml and the one public-route exception in
# backend/.redocly.lint-ignore.yaml.
lint-openapi:
	@echo "🔎 Linting backend/openapi.yaml with Redocly..."
	docker run --rm -v "$$(pwd)/backend":/work -w /work redocly/cli:2.32.2 lint openapi.yaml

test:
	@echo "🧪 Running all tests..."
	cd backend && go test ./...

test-unit:
	@echo "🧪 Running unit tests (fast)..."
	cd backend && go test -short ./...

test-coverage:
	@echo "Running tests with coverage..."
	cd backend && go test -coverprofile=coverage.out ./...
	cd backend && go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report: backend/coverage.html"

test-coverage-view:
	@if [ ! -f backend/coverage.html ]; then \
		echo "Coverage report not found. Run 'make test-coverage' first."; \
		exit 1; \
	fi
	@echo "Opening coverage report..."
	@if command -v xdg-open >/dev/null 2>&1; then \
		xdg-open backend/coverage.html; \
	elif command -v open >/dev/null 2>&1; then \
		open backend/coverage.html; \
	else \
		echo "Coverage report location: backend/coverage.html"; \
	fi

test-coverage-text:
	@echo "Running tests with coverage..."
	@cd backend && go test -cover ./...

install-emberfall:
	@echo "📥 Installing emberfall $(EMBERFALL_VERSION) for $(EMBERFALL_OS)/$(EMBERFALL_ARCH) -> $(EMBERFALL_BIN_DIR)..."
	@mkdir -p $(EMBERFALL_BIN_DIR)
	@curl -fsSL $(EMBERFALL_URL) -o /tmp/$(EMBERFALL_ASSET)
	@curl -fsSL $(EMBERFALL_CHECKSUMS_URL) -o /tmp/emberfall_checksums.txt
	@cd /tmp && grep " $(EMBERFALL_ASSET)$$" emberfall_checksums.txt | if command -v sha256sum >/dev/null 2>&1; then sha256sum -c -; else shasum -a 256 -c -; fi
	@tar -xzf /tmp/$(EMBERFALL_ASSET) -C $(EMBERFALL_BIN_DIR) emberfall
	@chmod +x $(EMBERFALL_BIN_DIR)/emberfall
	@rm -f /tmp/$(EMBERFALL_ASSET) /tmp/emberfall_checksums.txt
	@echo "✅ emberfall $(EMBERFALL_VERSION) installed to $(EMBERFALL_BIN_DIR)/emberfall (sha256 verified)"
	@case ":$$PATH:" in *":$(EMBERFALL_BIN_DIR):"*) ;; *) echo "⚠️  $(EMBERFALL_BIN_DIR) is not on your PATH. Add it: export PATH=\"$(EMBERFALL_BIN_DIR):$$PATH\"" ;; esac

test-e2e:
	@echo "🧪 Running Emberfall E2E tests (isolated environment)..."
	@if ! command -v emberfall >/dev/null 2>&1; then \
		echo "❌ Emberfall not installed. Run: make install-emberfall"; \
		exit 1; \
	fi
	@echo "🧹 Cleaning up any existing test containers..."
	@cd backend && docker compose -f compose-test.yml down -v 2>/dev/null || true
	@echo "🚀 Starting fresh test environment (port 8090)..."
	@cd backend && docker compose -f compose-test.yml up -d --build
	@echo "⏳ Waiting for API to be ready..."
	@curl -sS -o /dev/null --max-time 5 --retry 90 --retry-delay 1 --retry-all-errors --retry-max-time 90 http://localhost:8090/ || (echo "❌ API did not answer on :8090 within 90 seconds"; cd backend && docker compose -f compose-test.yml logs test-api; docker compose -f compose-test.yml down -v; exit 1)
	@echo "🔥 Running Emberfall tests..."
	@sed 's/localhost:8080/localhost:8090/g' backend/emberfall_tests.yml > /tmp/emberfall_test_isolated.yml
	@emberfall --tests /tmp/emberfall_test_isolated.yml || (echo "❌ Emberfall tests failed"; cd backend && docker compose -f compose-test.yml down -v; exit 1)
	@echo "🧹 Cleaning up test environment..."
	@cd backend && docker compose -f compose-test.yml down -v
	@rm /tmp/emberfall_test_isolated.yml
	@echo "✅ E2E tests passed!"

test-integration:
	@echo "🧪 Running Go integration tests against an isolated, freshly-seeded DB..."
	@echo "   (never the dev DB on :54321 - that volume holds real data on purpose)"
	@echo "🧹 Cleaning up any existing test containers..."
	@cd backend && docker compose -f compose-test.yml down -v 2>/dev/null || true
	@echo "🚀 Starting fresh test environment (db :54399; test-api applies migrations + seed)..."
	@cd backend && docker compose -f compose-test.yml up -d --build
	@echo "⏳ Waiting for migrations + empire seed to apply..."
	@sleep 15
	@echo "🔬 Running integration tests against :54399..."
	@cd backend && DB_SECRET_ID= DB_ENDPOINT=localhost DB_PORT=54399 DB_NAME=ztmf DB_USER=admin DB_PASS=testpass ENVIRONMENT=test \
		go test -p 1 -run Integration ./... -count=1 \
		|| (echo "❌ Integration tests failed"; docker compose -f compose-test.yml down -v; exit 1)
	@echo "🧹 Cleaning up test environment..."
	@cd backend && docker compose -f compose-test.yml down -v
	@echo "✅ Integration tests passed!"

test-build:
	@echo "Building all binaries (API + Lambdas)..."
	@cd backend && go build ./cmd/api/...
	@cd backend && go build ./cmd/lambda-cert-rotation/...
	@cd backend && go build ./cmd/lambda-kion-key-rotate/...
	@echo "✅ All binaries build successfully"

test-full:
	@echo "Running comprehensive test suite..."
	@echo ""
	@echo "1/5 Building all binaries (API + Lambdas)..."
	@cd backend && go build ./cmd/api/...
	@cd backend && go build ./cmd/lambda-cert-rotation/...
	@cd backend && go build ./cmd/lambda-kion-key-rotate/...
	@echo ""
	@echo "2/5 Running unit tests..."
	@cd backend && go test -short ./...
	@echo ""
	@echo "3/5 Generating coverage report (unit only; integration runs isolated in step 4)..."
	@cd backend && go test -short -cover $$(go list ./... | xargs -I{} sh -c 'test -n "$$(find $$(go list -f "{{.Dir}}" {}) -maxdepth 1 -name "*_test.go" 2>/dev/null)" && echo {}' | tr "\n" " ")
	@echo ""
	@echo "4/5 Running integration tests (isolated, freshly-seeded container)..."
	@$(MAKE) test-integration
	@echo ""
	@echo "5/5 Running Emberfall E2E tests (isolated containers)..."
	@make test-e2e
	@echo ""
	@echo "✅ All tests complete"

# Generate frontend .env.development.local and public/config.js (admin token)
# Uses Grand Moff Tarkin (ADMIN) from seed data by default
# Override with: make frontend-env EMAIL=your.email@example.com
frontend-env:
	@if [ ! -d "$(UI_DIR)" ]; then \
		echo "❌ Frontend not found at $(UI_DIR)"; \
		echo "   Clone it there, or set UI_DIR to an existing checkout:"; \
		echo "   git clone https://github.com/CMS-Enterprise/ztmf-ui.git $(UI_DIR)"; \
		exit 1; \
	fi
	@DEV_EMAIL=$${EMAIL:-Grand.Moff@DeathStar.Empire}; \
	HEADER=$$(echo -n '{"alg":"HS256"}' | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	PAYLOAD=$$(echo -n "{\"email\":\"$$DEV_EMAIL\"}" | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	SIGNATURE=$$(echo -n "$$HEADER.$$PAYLOAD" | openssl dgst -sha256 -hmac 'zeroTrust' -binary | openssl base64 -A | tr '+/' '-_' | tr -d '='); \
	TOKEN="$$HEADER.$$PAYLOAD.$$SIGNATURE"; \
	echo "# Local development configuration" > "$(UI_DIR)/.env.development.local"; \
	echo "# Generated by: make frontend-env" >> "$(UI_DIR)/.env.development.local"; \
	echo "# Re-run 'make frontend-env' or 'make frontend-env EMAIL=you@example.com' to update" >> "$(UI_DIR)/.env.development.local"; \
	echo "" >> "$(UI_DIR)/.env.development.local"; \
	echo "# Backend API running locally" >> "$(UI_DIR)/.env.development.local"; \
	echo "VITE_CF_DOMAIN=http://localhost:$(API_PORT)" >> "$(UI_DIR)/.env.development.local"; \
	echo "" >> "$(UI_DIR)/.env.development.local"; \
	echo "# Disable IDP for local dev" >> "$(UI_DIR)/.env.development.local"; \
	echo "VITE_IDP_ENABLED=false" >> "$(UI_DIR)/.env.development.local"; \
	echo "" >> "$(UI_DIR)/.env.development.local"; \
	echo "# Legacy settings" >> "$(UI_DIR)/.env.development.local"; \
	echo "TOKEN=" >> "$(UI_DIR)/.env.development.local"; \
	echo "PROXY_URI=" >> "$(UI_DIR)/.env.development.local"; \
	echo "// Generated by: make frontend-env (auth token for $$DEV_EMAIL)" > "$(UI_DIR)/public/config.js"; \
	echo "window.ZTMF_RUNTIME_CONFIG = { authToken: \"$$TOKEN\" }" >> "$(UI_DIR)/public/config.js"; \
	echo "✅ Frontend configured for: $$DEV_EMAIL"; \
	echo "   Files: $(UI_DIR)/.env.development.local, $(UI_DIR)/public/config.js"; \
	echo ""; \
	echo "   To use a different user:"; \
	echo "   make frontend-env EMAIL=your.email@example.com"

# Refresh the tests' copies of each catalog's responses from running decoder rings:
# the mappings, the whole-catalog export, and decoder ring's own pick export of a
# few functions' controls, which the trim tests compare ZTMF's trim against.
decoder-ring-fixtures:
	@for c in ars:$${DR_ARS_PORT:-3010} nist:$${DR_NIST_PORT:-3011}; do \
		dr="http://localhost:$${c#*:}"; \
		json=backend/internal/decoderring/testdata/ztmm-mappings-$${c%%:*}.json; \
		xl=backend/cmd/api/internal/spreadsheet/testdata/decoder-ring-export-$${c%%:*}; \
		curl -sf "$$dr/api/v1/ztmm-mappings" | \
		python3 -c 'import json,sys; json.dump(json.load(sys.stdin), sys.stdout, indent=1, sort_keys=True)' \
		> $$json || exit 1; \
		picks=$$(python3 scripts/decoder-ring-fixture-picks.py $$json) || exit 1; \
		curl -sf -o $$xl-all.xlsx "$$dr/api/export?format=xlsx" || exit 1; \
		curl -sf -o $$xl.xlsx "$$dr/api/export?format=xlsx&enhancements=without&pick=$$picks" || exit 1; \
	done
	@echo "✅ Fixtures refreshed (ARS's are gitignored and stay local); run: cd backend && go test ./internal/decoderring ./cmd/api/internal/migrations ./cmd/api/internal/spreadsheet"

# Full stack development: the API and its database in Docker, plus the UI and
# decoder ring as dev servers on the host (zt-decoder-ring#748). The sibling
# checkouts come from UI_DIR and DR_DIR; CLONE=yes clones a missing one.
# WITH_DR=no runs ZTMF alone, which hides the controls. scripts/full-stack.sh
# does the work; tmp/full-stack/ holds the dev servers' PIDs and logs.
FULL_STACK = API_PORT=$(API_PORT) UI_DIR="$(UI_DIR)" DR_DIR="$(DR_DIR)" DR_PORT=$(DR_PORT) \
	WITH_DR=$(WITH_DR) CLONE=$(CLONE) MAKE="$(MAKE)" scripts/full-stack.sh

full-stack-up:
	@$(FULL_STACK) up

full-stack-down:
	@$(FULL_STACK) down

full-stack-status:
	@$(FULL_STACK) status

# Database access to Aurora (replaces the EC2 bastion). Launches an on-demand
# Fargate ops task, drops a shell or opens an SSM port-forward, then stops the
# task when the session ends.
#
# Prereqs (caller-managed): the Session Manager Plugin on PATH, and AWS
# credentials already resolvable for the target account (any mechanism). The
# script does not assume a profile name. Set AWS_PROFILE (or other aws CLI
# credential env vars) in your shell before invoking, for example:
#     AWS_PROFILE=<your-dev-profile> make db-forward-dev
#
# The script verifies the active credentials resolve the expected env's VPC
# tag before doing anything, so running against the wrong account fails fast.
db-shell-dev:
	@./scripts/db-tunnel.sh dev --shell

db-shell-prod:
	@./scripts/db-tunnel.sh prod --shell

db-forward-dev:
	@./scripts/db-tunnel.sh dev --forward 15433

db-forward-prod:
	@./scripts/db-tunnel.sh prod --forward 15433

# Questionnaire version integrity (ztmf-misc#394). Before 0071 deploys it runs
# the orphan counts that would stop 0071 starting (ZTMF394_ORPHANED_CATALOG);
# after, it also runs the QUESTIONNAIRE_VERSION_ANOMALY checks. Run it before
# deploying and again before promoting onward, e.g. with `make db-forward-dev`
# open (psql prompts for the password):
#     PGHOST=localhost PGPORT=15433 PGDATABASE=ztmf PGUSER=<user> make check-questionnaire-versions
check-questionnaire-versions:
	@test -n "$$PGHOST" || { echo "Set PGHOST, PGPORT, PGDATABASE and PGUSER for the target database"; exit 2; }
	@out=$$(psql -X -v ON_ERROR_STOP=1 -tA -F ' ' -f backend/docs/check-questionnaire-versions.sql) || exit 1; \
	if [ -n "$$out" ]; then echo "❌ Questionnaire version integrity"; echo "$$out"; exit 1; fi; \
	echo "✅ No questionnaire version anomalies"
