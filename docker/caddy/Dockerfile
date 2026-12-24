# Caddy with one DNS provider module, for ACME DNS-01.
# CADDY_DNS_MODULE is a caddy-dns module path (default Cloudflare); see
# https://github.com/caddy-dns for others and change the Caddyfile to match.
ARG CADDY_VERSION=2.10
FROM caddy:${CADDY_VERSION}-builder AS builder
ARG CADDY_DNS_MODULE=github.com/caddy-dns/cloudflare
RUN xcaddy build --with ${CADDY_DNS_MODULE}

FROM caddy:${CADDY_VERSION}
COPY --from=builder /usr/bin/caddy /usr/bin/caddy
