# ---- Build Stage ----
FROM golang:1.23-alpine AS builder

RUN apk add --no-cache git curl

# Install templ CLI
RUN go install github.com/a-h/templ/cmd/templ@latest

# Install sqlc CLI
RUN go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest

WORKDIR /app

# Copy go module files first for caching
COPY go.mod go.sum ./
COPY vendor/ vendor/

# Copy source code
COPY . .

# Generate templ templates
RUN templ generate

# Generate sqlc queries
RUN sqlc generate

# Build the binary
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /app/bin/server ./cmd/server

# ---- Runtime Stage ----
FROM alpine:3.19

RUN apk add --no-cache ca-certificates tzdata

WORKDIR /app

# Copy the binary from builder
COPY --from=builder /app/bin/server .

# Copy static assets
COPY --from=builder /app/static ./static

# Expose the default port
EXPOSE 8080

# Environment defaults for container use
ENV LISTEN_ADDR=":8080"
ENV ENV="development"
ENV DATA_DIR="/var/lib/go-shop"

# Create data directory
RUN mkdir -p /var/lib/go-shop

ENTRYPOINT ["./server"]
