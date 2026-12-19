# Deploying Go Shop on a store LAN

Go Shop runs on one host inside the store's network. Shoppers reach it over
the store Wi-Fi, staff use `/admin` from the same address, and nothing is
reachable from the internet (no port forwarding).

## What you need

- A Linux host on the store LAN (NixOS, or any Linux with Docker). Docker
  Desktop on Windows/macOS hides client addresses behind NAT, which merges
  every shopper into one rate-limit bucket: use it for development only.
- A DNS name you control, for example `shop.example.org`, with an API token
  for its DNS provider. The certificate is issued with ACME **DNS-01**, so the
  host needs outbound internet access but no inbound ports from the internet.
- Local DNS on the router (or a DNS server on the LAN) that resolves that name
  to the host's LAN address, so phones open `https://shop.example.org`.

Barcode scanning needs HTTPS: browsers only allow the camera in a secure
context. Over plain `http://<lan-ip>` everything except the scanner works.

## Option A: NixOS

```nix
# flake.nix of the machine
inputs.go-shop.url = "github:Rafie97/go-shop";

# configuration.nix
{ inputs, ... }: {
  imports = [ inputs.go-shop.nixosModules.default ];

  # Your agreement with Let's Encrypt; the module never sets this for you.
  security.acme.acceptTerms = true;

  services.go-shop = {
    enable = true;
    domain = "shop.example.org";
    acme = {
      enable = true;
      email = "you@example.org";
      dnsProvider = "cloudflare";               # any lego provider name
      credentialsFile = "/run/secrets/go-shop-acme.env";
    };
    # Optional, only if staff devices are on their own network:
    # adminAllowedNetworks = [ "10.0.10.0/24" ];
  };
}
```

`credentialsFile` is a lego environment file kept outside the Nix store
(sops-nix, agenix, or a root-only file), for Cloudflare:

```
CF_DNS_API_TOKEN=<token with Zone:DNS:Edit on the zone>
```

What the module sets up: PostgreSQL with a `goshop` database and role, the
app as system user `goshop` on `127.0.0.1:8080`, nginx on 80/443 (HTTP
redirects to HTTPS) with the certificate, `PUBLIC_URL=https://<domain>` and
`TRUSTED_PROXIES` for the local nginx, and the firewall ports 80/443
(`openFirewall`). Secrets for the app itself (for example a remote
`DATABASE_URL` with a password) go in `environmentFile`, never in the Nix
config. Without nginx (`nginx.enable = false`) the app listens on
`0.0.0.0:8080` over plain HTTP.

## Option B: Docker on Linux

```bash
cp .env.example .env      # set SHOP_DOMAIN, ACME_EMAIL, CF_API_TOKEN, POSTGRES_PASSWORD
docker compose -f docker-compose.yml -f docker-compose.tls.yml up -d --build
```

Needs Docker Compose 2.24.4 or newer. Set `POSTGRES_PASSWORD` (letters and
digits only, it goes into a URL) before the first start: PostgreSQL reads it
only when its data volume is created. If you ran the development stack
first, run `docker compose down -v` before starting the TLS stack, or the
app cannot log in to the old `goshop/goshop` database. Caddy (`docker/caddy`) terminates HTTPS on
80/443 with a DNS-01 certificate and is the app's only trusted proxy (fixed
address `172.30.0.10`). For a DNS provider other than Cloudflare set
`CADDY_DNS_MODULE` in `.env`, change the `dns` line in
`docker/caddy/Caddyfile` and put the provider's credentials in
`docker/caddy/caddy.env`.

`docker compose up` without the override is the development stack: plain
HTTP on `:8080`, Postgres on `127.0.0.1:5432` with the `goshop/goshop` dev
password.

## First run

1. Open the server log (`journalctl -u go-shop` or
   `docker compose logs app`) and copy the one-time setup code.
2. Open `https://shop.example.org/setup`, enter the code and create the first
   admin. Setup closes once an admin exists.
3. Sign in at `/admin/login`, then create staff accounts under Users.
4. Open `/connect` on a staff screen: shoppers scan its QR code to open the
   shop on their phones.

## Check after deploying

- **Client IPs:** from two different phones, load any page and check the app
  log (`journalctl -u go-shop -f` or `docker compose logs -f app`). Each
  request line ends with `client=<address> peer=<address>`: `client=` must be
  that phone's LAN address (`peer=` is the proxy). If `client=` shows the
  proxy or a Docker gateway address for every phone, `TRUSTED_PROXIES` or the
  Docker networking is wrong, and all shoppers share one set of rate limits.
- **HTTPS:** the Scan tab asks for the camera and reads a barcode.
- **Staff lockout:** a staff member who has signed in on a device before can
  still sign in while someone else is guessing their password (known devices
  get their own login queue).

## Shopper Wi-Fi on its own network

If the router can put shopper Wi-Fi on a guest network or VLAN, set
`ADMIN_ALLOWED_NETWORKS` (NixOS: `adminAllowedNetworks`) to the staff
network. `/admin` and `/setup` then return 404 to shoppers. On one shared
Wi-Fi this setting adds nothing, and the login protections above still apply.

## Environment variables

See "Deployment model" in `CLAUDE.md` for the full list: `LISTEN_ADDR`,
`DATABASE_URL`, `STATIC_DIR`, `PUBLIC_URL`, `TRUSTED_PROXIES`,
`ADMIN_ALLOWED_NETWORKS` and the `RATE_LIMIT_*` budgets.
