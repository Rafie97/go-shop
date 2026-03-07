# Nix-based Dockerfile for go-shop
# Uses the Nix package manager to build the app exactly as the flake defines it.
#
# Usage:
#   docker build -f Dockerfile.nix -t go-shop-nix .
#   docker compose -f docker-compose.nix.yml up --build

# ---- Build Stage: Nix builds the package ----
FROM nixos/nix:2.24.11 AS builder

# Enable flakes
RUN echo "experimental-features = nix-command flakes" >> /etc/nix/nix.conf

WORKDIR /app

# Copy flake files first for better layer caching
COPY flake.nix flake.lock* ./

# Copy entire source (nix needs it all for the build)
COPY . .

# Build the go-shop package using the flake
# --no-link avoids symlinks, --print-out-paths gives us the store path
RUN nix build .#go-shop --no-link --print-out-paths > /tmp/store-path

# Copy the built result to a known location
RUN cp -rL "$(cat /tmp/store-path)" /tmp/go-shop-out

# ---- Runtime Stage: Minimal image with just the build output ----
FROM nixos/nix:2.24.11 AS runtime

RUN echo "experimental-features = nix-command flakes" >> /etc/nix/nix.conf

# Copy the built package from the builder
COPY --from=builder /tmp/go-shop-out /app

EXPOSE 8080

ENV LISTEN_ADDR=":8080"
ENV ENV="development"
ENV STATIC_DIR="/app/share/go-shop/static"
ENV DATA_DIR="/var/lib/go-shop"

RUN mkdir -p /var/lib/go-shop

WORKDIR /app/share/go-shop

ENTRYPOINT ["/app/bin/server"]
