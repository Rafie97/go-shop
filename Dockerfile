# ---- Build Stage ----
FROM golang:1.23-alpine AS builder

WORKDIR /app

# Module files and the committed vendor tree first, for layer caching.
COPY go.mod go.sum ./
COPY vendor/ vendor/

COPY . .

# Generate templ templates with the templ pinned (and vendored) in go.mod,
# so the generated code always matches the vendored templ runtime.
RUN go run github.com/a-h/templ/cmd/templ generate

# Static binary.
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /app/bin/server ./cmd/server

# ---- Runtime Stage ----
FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 goshop \
    && adduser -S -D -H -u 10001 -G goshop goshop

WORKDIR /app

COPY --from=builder /app/bin/server .
COPY --from=builder /app/static ./static

# The app keeps no local state (everything is in PostgreSQL), so it runs as
# an unprivileged user with nothing writable.
USER goshop

EXPOSE 8080
ENV LISTEN_ADDR=":8080" \
    STATIC_DIR="/app/static"

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/api/health || exit 1

ENTRYPOINT ["./server"]
