#!/usr/bin/env bash
# Start the TLS stack with Caddy's internal test certificates and check the
# HTTP to HTTPS redirect, the Secure cookies, and that a forged
# X-Forwarded-For is ignored.
set -euo pipefail
cd "$(dirname "$0")/../.."
here="$(pwd -W 2>/dev/null || pwd)"
project="goshop-tls-$$"
work="$(mktemp -d)"
work_win="$(cygpath -m "$work" 2>/dev/null || echo "$work")"
domain="shop.test"
octet=$((RANDOM % 16 + 20))
third=$((RANDOM % 200 + 1))
caddy_ip="172.$octet.$third.10"
app_ip="172.$octet.$third.20"
subnet="172.$octet.$third.0/24"

export SHOP_DOMAIN="$domain" ACME_EMAIL="test@example.org" POSTGRES_PASSWORD="goshop"

cleanup() {
	MSYS_NO_PATHCONV=1 docker compose -p "$project" \
		-f "$here/docker-compose.yml" -f "$here/docker-compose.tls.yml" -f "$work_win/tls-override.yml" \
		down -v --rmi local --remove-orphans >/dev/null 2>&1 || true
	rm -rf "$work"
	return 0
}
trap cleanup EXIT
trap 'exit 130' INT TERM
step() { printf '\n== %s\n' "$*"; }
fail() { echo "$*" >&2; compose logs >&2 || true; exit 1; }

compose() {
	MSYS_NO_PATHCONV=1 docker compose -p "$project" \
		-f "$here/docker-compose.yml" -f "$here/docker-compose.tls.yml" -f "$work_win/tls-override.yml" "$@"
}

cat >"$work/Caddyfile.test" <<'EOF'
{
	email {$ACME_EMAIL}
	skip_install_trust
}

{$SHOP_DOMAIN} {
	tls internal
	reverse_proxy app:8080
	request_body {
		max_size 1MB
	}
}
EOF

cat >"$work/tls-override.yml" <<YAML
services:
  app:
    environment:
      TRUSTED_PROXIES: "$caddy_ip/32"
    networks:
      shop:
        ipv4_address: $app_ip
  caddy:
    image: caddy:2.10
    build: !reset null
    ports: !override
      - "127.0.0.1::80"
      - "127.0.0.1::443"
    volumes: !override
      - "$work_win/Caddyfile.test:/etc/caddy/Caddyfile:ro"
      - caddy-data:/data
      - caddy-config:/config
    networks:
      shop:
        ipv4_address: $caddy_ip
networks:
  shop:
    ipam:
      config:
        - subnet: $subnet
YAML

step "Starting the HTTPS stack with Caddy's internal test certificates"
compose up -d --build

app_id="$(compose ps -q app)"
step "Waiting for the app to report healthy"
for i in $(seq 1 120); do
	status="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$app_id" 2>/dev/null || echo missing)"
	[ "$status" = healthy ] && break
	[ "$i" = 120 ] && fail "app did not become healthy (last: $status)"
	sleep 1
done

caddy_id="$(compose ps -q caddy)"
http_port=""
https_port=""
for i in $(seq 1 60); do
	http_port="$(compose port caddy 80 2>/dev/null | head -n1 | sed 's/.*://' || true)"
	https_port="$(compose port caddy 443 2>/dev/null | head -n1 | sed 's/.*://' || true)"
	if [ -n "$http_port" ] && [ "$http_port" != 0 ] && [ -n "$https_port" ] && [ "$https_port" != 0 ]; then
		break
	fi
	http_port=""
	https_port=""
	sleep 1
done
[ -n "$http_port" ] && [ -n "$https_port" ] || fail "could not read Caddy host ports"

for i in $(seq 1 60); do
	MSYS_NO_PATHCONV=1 docker cp "$caddy_id:/data/caddy/pki/authorities/local/root.crt" "$work_win/root.crt" >/dev/null 2>&1 && break
	[ "$i" = 60 ] && fail "Caddy did not create its test root certificate"
	sleep 0.5
done

tls_flags=()
case "$(uname -s)" in
MINGW* | MSYS* | CYGWIN*) tls_flags+=(--ssl-no-revoke) ;;
esac
curl_https() {
	curl -sS ${tls_flags[@]+"${tls_flags[@]}"} --cacert "$work_win/root.crt" \
		--connect-to "$domain:443:127.0.0.1:$https_port" "$@"
}

step "Checking Caddy's certificate against its own root"
verify="$(echo | openssl s_client -connect "127.0.0.1:$https_port" -servername "$domain" -CAfile "$work_win/root.crt" 2>/dev/null | grep 'Verify return code' || true)"
printf '%s' "$verify" | grep -q 'Verify return code: 0 (ok)' || fail "Caddy certificate did not verify against its root: $verify"

step "Checking the HTTP to HTTPS redirect"
redirect="$(curl -sS -o /dev/null -D - --connect-to "$domain:80:127.0.0.1:$http_port" "http://$domain/scan" | tr -d '\r')"
printf '%s\n' "$redirect" | head -n1 | grep -q ' 308 ' || fail "redirect was not 308: $(printf '%s' "$redirect" | head -n1)"
printf '%s\n' "$redirect" | grep -qi "^location: https://$domain/scan$" || fail "unexpected redirect location: $redirect"

setup_code="$(compose logs --no-log-prefix app 2>&1 | sed -n 's/.*one-time setup code: //p' | tail -n1 | tr -d '\r ')"
[ -n "$setup_code" ] || fail "could not read the setup code from the app log"

step "Creating the owner and logging in through Caddy"
status="$(curl_https -o /dev/null -w '%{http_code}' -X POST "https://$domain/setup/admin" \
	--data-urlencode "setup_code=$setup_code" --data-urlencode "username=owner" --data-urlencode "name=Owner" \
	--data-urlencode "email=owner@example.com" --data-urlencode "password=ownerpass123" --data-urlencode "confirm_password=ownerpass123")"
[ "$status" = 303 ] || fail "setup through Caddy returned $status"

login_headers="$(curl_https -D - -o /dev/null -X POST "https://$domain/admin/login" \
	--data "username=owner&password=ownerpass123" | tr -d '\r')"
printf '%s\n' "$login_headers" | grep -qi '^set-cookie: session=' || fail "login did not set a session cookie: $login_headers"
if printf '%s\n' "$login_headers" | grep -i '^set-cookie:' | grep -vi 'secure' | grep -q .; then
	fail "a login cookie is missing Secure: $login_headers"
fi
cookie="$(printf '%s\n' "$login_headers" | sed -n 's/^[Ss]et-[Cc]ookie: \(session=[^;]*\).*/\1/p' | head -n1)"
dashboard="$(curl_https -H "Cookie: $cookie" -w '\n%{http_code}' "https://$domain/admin/dashboard")"
body="${dashboard%$'\n'*}"
code="${dashboard##*$'\n'}"
printf '%s' "$body" | grep -q 'Quick Actions' || fail "dashboard did not load through Caddy"
[ "$code" = 200 ] || fail "dashboard status was $code"

step "Checking that a forged X-Forwarded-For is ignored"
curl_https -o /dev/null -H "X-Forwarded-For: 203.0.113.9" "https://$domain/connect"
sleep 0.3
line="$(compose logs --no-log-prefix app 2>&1 | grep 'GET /connect ' | tail -n1 | tr -d '\r')"
printf '%s' "$line" | grep -q 'client=' || fail "no request log line for /connect: $line"
if printf '%s' "$line" | grep -q 'client=203.0.113.9'; then
	fail "the forged X-Forwarded-For reached the app: $line"
fi
echo "request log: $line"

step "HTTPS checks passed"
