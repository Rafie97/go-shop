#!/usr/bin/env bash
# Real-browser checks: the Linux build, Postgres and headless Chrome in
# containers that share one network, so the shop is on localhost (a secure
# context) and the fake camera works.
set -euo pipefail
cd "$(dirname "$0")/../.."
here="$(pwd -W 2>/dev/null || pwd)"
suffix="$$"
net="goshop-browser-net-$suffix"
db="goshop-browser-db-$suffix"
chrome="goshop-browser-chrome-$suffix"
app="goshop-browser-app-$suffix"
work="$(mktemp -d)"
artifacts="$(mktemp -d)"
work_win="$(cygpath -m "$work" 2>/dev/null || echo "$work")"
artifacts_win="$(cygpath -m "$artifacts" 2>/dev/null || echo "$artifacts")"

cleanup() {
	code=$?
	docker rm -f "$app" "$chrome" "$db" >/dev/null 2>&1 || true
	docker network rm "$net" >/dev/null 2>&1 || true
	rm -rf "$work"
	if [ "$code" -eq 0 ] && [ "${KEEP_ARTIFACTS:-}" != 1 ]; then
		rm -rf "$artifacts"
	else
		echo "browser screenshots kept in $artifacts_win" >&2
	fi
	return 0
}
trap cleanup EXIT
trap 'exit 130' INT TERM

step() { printf '\n== %s\n' "$*"; }

step "Preparing the browser stack"
MSYS_NO_PATHCONV=1 docker network create "$net" >/dev/null
MSYS_NO_PATHCONV=1 docker run -d --rm --name "$db" --label goshop-test --network "$net" --network-alias db \
	-e POSTGRES_USER=goshop -e POSTGRES_PASSWORD=goshop -e POSTGRES_DB=goshop \
	--tmpfs /var/lib/postgresql/data:size=256m postgres:16-alpine \
	-c fsync=off -c synchronous_commit=off -c full_page_writes=off -c max_connections=150 >/dev/null
for i in $(seq 1 60); do
	docker exec "$db" pg_isready -q -h 127.0.0.1 -U goshop && break
	[ "$i" = 60 ] && { echo "Postgres did not start" >&2; exit 1; }
	sleep 0.5
done

node scripts/browser-tests/make-barcode-y4m.js 4006381333931 "$work/barcode.y4m"

step "Building the Linux server"
# The container user does not own the checkout, so git refuses to give version info.
MSYS_NO_PATHCONV=1 docker run --rm -v "$here:/src:ro" -v "$work_win:/out" -v goshop-test-cache:/root/.cache/go-build \
	-w /src -e CGO_ENABLED=0 golang:1.23 \
	go build -buildvcs=false -ldflags "-s -w" -o /out/server ./cmd/server

step "Starting headless Chrome and the shop"
# The app shares Chrome's network namespace, so Chrome reaches the shop on
# localhost (a secure context) and the fake camera works.
MSYS_NO_PATHCONV=1 docker run -d --rm --name "$chrome" --label goshop-test --network "$net" \
	-p 127.0.0.1::9222 -p 127.0.0.1::8080 \
	--add-host api.exchange.coinbase.com:127.0.0.1 \
	--add-host api.coinbase.com:127.0.0.1 \
	--add-host api.kraken.com:127.0.0.1 \
	-v "$work_win:/video:ro" \
	chromedp/headless-shell:latest \
	--disable-dev-shm-usage --disable-gpu \
	--use-fake-ui-for-media-stream \
	--use-fake-device-for-media-stream \
	--use-file-for-fake-video-capture=/video/barcode.y4m \
	--autoplay-policy=no-user-gesture-required about:blank >/dev/null
sleep 0.2
MSYS_NO_PATHCONV=1 docker run -d --rm --name "$app" --label goshop-test --network "container:$chrome" \
	-v "$work_win/server:/app/server:ro" -v "$here/static:/app/static:ro" \
	-e LISTEN_ADDR=:8080 -e STATIC_DIR=/app/static \
	-e DATABASE_URL="postgres://goshop:goshop@db:5432/goshop?sslmode=disable" \
	golang:1.23 /app/server >/dev/null

cdp_port="$(docker port "$chrome" 9222/tcp | head -n1 | sed 's/.*://')"
app_port="$(docker port "$chrome" 8080/tcp | head -n1 | sed 's/.*://')"
for i in $(seq 1 60); do
	if node -e "fetch('http://127.0.0.1:$app_port/api/health').then(r => process.exit(r.ok ? 0 : 1)).catch(() => process.exit(1))"; then break; fi
	[ "$i" = 60 ] && { echo "Shop did not become healthy" >&2; docker logs "$app" >&2 || true; exit 1; }
	sleep 0.5
done
for i in $(seq 1 60); do
	if node -e "fetch('http://127.0.0.1:$cdp_port/json/version').then(r => process.exit(r.ok ? 0 : 1)).catch(() => process.exit(1))"; then break; fi
	[ "$i" = 60 ] && { echo "Chrome DevTools did not start" >&2; docker logs "$chrome" >&2 || true; exit 1; }
	sleep 0.5
done

setup_code="$(docker logs "$app" 2>&1 | sed -n 's/.*one-time setup code: //p' | tail -n1 | tr -d '\r ')"
if [ -z "$setup_code" ]; then
	echo "could not read the setup code from the server log" >&2
	docker logs "$app" >&2 || true
	exit 1
fi

step "Running the browser tests"
CDP_PORT="$cdp_port" APP_URL="http://localhost:8080" SETUP_CODE="$setup_code" ARTIFACT_DIR="$artifacts_win" \
	DB_CONTAINER="$db" node scripts/browser-tests/run.js

step "Browser checks passed"
