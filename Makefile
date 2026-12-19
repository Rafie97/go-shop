.PHONY: dev build test generate clean install run

# Development with hot reload
dev:
	@echo "Starting development server..."
	@if command -v air > /dev/null; then \
		air; \
	else \
		echo "air not found. Install with: go install github.com/air-verse/air@latest"; \
		$(MAKE) run; \
	fi

# Build production binary
build: generate
	CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/server ./cmd/server

# Run tests (DB-backed tests skip unless TEST_DATABASE_URL is set; the JS
# lifecycle tests run when node is installed)
test:
	go test ./...
	@if command -v node > /dev/null; then node --test scripts/js-tests/*.test.js; fi

# Generate templ code with the templ version pinned in go.mod (vendored via
# internal/tools), so it always matches the vendored templ runtime.
TEMPL = go run github.com/a-h/templ/cmd/templ
generate:
	@echo "Generating templ templates..."
	$(TEMPL) generate

# Clean build artifacts (vendored modules keep their own *_templ.go files)
clean:
	rm -rf bin/
	rm -rf tmp/
	find . -path ./vendor -prune -o -name "*_templ.go" -type f -print -exec rm {} +

# Install dev tools (templ needs no install: it is vendored)
install:
	go install github.com/air-verse/air@latest

# Run without hot reload
run: generate
	go run ./cmd/server

# Database migrations
migrate:
	@echo "Running migrations..."
	psql $(DATABASE_URL) -f db/schema.sql

# Create database
db-create:
	createdb goshop || true
	$(MAKE) migrate

# Reset database
db-reset:
	dropdb goshop || true
	$(MAKE) db-create

# Format code
fmt:
	go fmt ./...
	goimports -w .

# Lint code
lint:
	golangci-lint run

# Build Docker image
docker:
	docker build -t go-shop .

# Nix build
nix-build:
	nix build .#go-shop

# Nix development shell
nix-dev:
	nix develop

# Download static assets
assets:
	@echo "Downloading HTMX..."
	curl -sL https://unpkg.com/htmx.org@2.0.4/dist/htmx.min.js -o static/js/htmx.min.js

# Help
help:
	@echo "Go Shop - Makefile Commands"
	@echo ""
	@echo "Development:"
	@echo "  make dev       - Start dev server with hot reload (requires air)"
	@echo "  make run       - Run server without hot reload"
	@echo "  make generate  - Generate templ code (pinned templ)"
	@echo "  make test      - Run tests"
	@echo ""
	@echo "Building:"
	@echo "  make build     - Build production binary"
	@echo "  make docker    - Build Docker image"
	@echo "  make nix-build - Build with Nix"
	@echo ""
	@echo "Database:"
	@echo "  make db-create - Create database and run migrations"
	@echo "  make db-reset  - Drop and recreate database"
	@echo "  make migrate   - Run migrations"
	@echo ""
	@echo "Other:"
	@echo "  make install   - Install Go dependencies and tools"
	@echo "  make assets    - Download static assets (HTMX)"
	@echo "  make clean     - Remove build artifacts"
	@echo "  make fmt       - Format code"
	@echo "  make lint      - Run linter"
