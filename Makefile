.PHONY: dev build test generate clean install run

# Development with hot reload
dev:
	@echo "Starting development server..."
	@if command -v air > /dev/null; then \
		air; \
	else \
		echo "air not found. Install with: go install github.com/cosmtrek/air@latest"; \
		$(MAKE) run; \
	fi

# Build production binary
build: generate
	CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/server ./cmd/server

# Run tests
test:
	go test -v ./...

# Generate templ and sqlc code
generate:
	@echo "Generating templ templates..."
	@if command -v templ > /dev/null; then \
		templ generate; \
	else \
		echo "templ not found. Install with: go install github.com/a-h/templ/cmd/templ@latest"; \
	fi
	@echo "Generating sqlc queries..."
	@if command -v sqlc > /dev/null; then \
		sqlc generate; \
	else \
		echo "sqlc not found. Install with: go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest"; \
	fi

# Clean build artifacts
clean:
	rm -rf bin/
	rm -rf tmp/
	find . -name "*_templ.go" -delete

# Install dependencies
install:
	go mod download
	go install github.com/a-h/templ/cmd/templ@latest
	go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
	go install github.com/cosmtrek/air@latest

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
	@echo "  make generate  - Generate templ and sqlc code"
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
