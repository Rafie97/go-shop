#!/usr/bin/env bash
# Build the app image with the Compose file and check that it reports healthy,
# runs as a non-root user, and keeps its data after a restart.
set -euo pipefail
cd "$(dirname "$0")/../.."
here="$(pwd -W 2>/dev/null || pwd)"
project="goshop-image-$$"
work="$(mktemp -d)"
work_win="$(cygpath -m "$work" 2>/dev/null || echo "$work")"

cleanup() {
	MSYS_NO_PATHCONV=1 docker compose -p "$project" \
		-f "$here/docker-compose.yml" -f "$work_win/ports.yml" down -v --rmi local --remove-orphans >/dev/null 2>&1 || true
	rm -rf "$work"
	return 0
}
trap cleanup EXIT
trap 'exit 130' INT TERM
step() { printf '\n== %s\n' "$*"; }

cat >"$work/ports.yml" <<'YAML'
services:
  db:
    ports: !override
      - "127.0.0.1::5432"
  app:
    ports: !override
      - "127.0.0.1::8080"
YAML

compose() {
	MSYS_NO_PATHCONV=1 docker compose -p "$project" \
		-f "$here/docker-compose.yml" -f "$work_win/ports.yml" "$@"
}

wait_healthy() {
	local id="$1" status
	for i in $(seq 1 120); do
		status="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$id" 2>/dev/null || echo missing)"
		[ "$status" = healthy ] && return 0
		[ "$i" = 120 ] && { echo "app did not become healthy (last: $status)" >&2; compose logs app >&2 || true; exit 1; }
		sleep 1
	done
}

step "Building the image with Compose"
compose up -d --build

app_id="$(compose ps -q app)"

step "Waiting for the app to report healthy"
wait_healthy "$app_id"
# Read the host port after the app is healthy: on a busy machine Docker may
# not have published it yet right after "compose up" returns.
app_port=""
for i in $(seq 1 60); do
	app_port="$(compose port app 8080 2>/dev/null | head -n1 | sed 's/.*://' || true)"
	if [ -n "$app_port" ] && [ "$app_port" != 0 ]; then
		break
	fi
	app_port=""
	sleep 1
done
[ -n "$app_port" ] || { echo "could not read the app host port" >&2; compose logs app >&2 || true; exit 1; }
curl -fsS "http://127.0.0.1:$app_port/api/health" | grep -q '"status":"ok"'

step "Checking the container user"
uid="$(docker exec "$app_id" id -u)"
user="$(docker exec "$app_id" id -un)"
[ "$uid" != 0 ] || { echo "app container runs as root" >&2; exit 1; }
[ "$user" = goshop ] || { echo "app user is $user, want goshop" >&2; exit 1; }
echo "runs as $user ($uid)"

step "Checking that data survives a restart"
compose exec -T db psql -U goshop -d goshop -v ON_ERROR_STOP=1 \
	-c "INSERT INTO app_settings (key, value) VALUES ('image_restart_check', 'kept');" >/dev/null
compose down >/dev/null
compose up -d >/dev/null
app_id="$(compose ps -q app)"
wait_healthy "$app_id"
kept="$(compose exec -T db psql -U goshop -d goshop -tAc "SELECT value FROM app_settings WHERE key = 'image_restart_check'" | tr -d '\r')"
[ "$kept" = kept ] || { echo "data was lost across restart (got '$kept')" >&2; exit 1; }

step "Image checks passed"
