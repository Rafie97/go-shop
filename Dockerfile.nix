# Nix-based image: builds the package exactly as flake.nix defines it, then
# copies the static binary and assets into a small Alpine runtime (the Nix
# build is CGO_ENABLED=0, so nothing from /nix/store is needed at runtime).
#
# Usage:
#   docker build -f Dockerfile.nix -t go-shop-nix .
#   docker compose -f docker-compose.nix.yml up --build

# ---- Build Stage: Nix builds the package ----
FROM nixos/nix:2.24.11 AS builder

RUN echo "experimental-features = nix-command flakes" >> /etc/nix/nix.conf

WORKDIR /app
COPY . .

RUN nix build .#go-shop --no-link --print-out-paths > /tmp/store-path \
    && mkdir -p /out \
    && cp "$(cat /tmp/store-path)/bin/server" /out/server \
    && cp -r "$(cat /tmp/store-path)/share/go-shop/static" /out/static

# ---- Runtime Stage ----
FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 goshop \
    && adduser -S -D -H -u 10001 -G goshop goshop

WORKDIR /app
COPY --from=builder /out/server ./server
COPY --from=builder /out/static ./static

USER goshop

EXPOSE 8080
ENV LISTEN_ADDR=":8080" \
    STATIC_DIR="/app/static"

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/api/health || exit 1

ENTRYPOINT ["./server"]
