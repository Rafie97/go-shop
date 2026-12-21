#!/usr/bin/env bash
# Run every check on this machine. Nothing runs on GitHub.
#
#   scripts/test.sh                        everything: templ, vet, build, Go and browser-side tests
#   scripts/test.sh race                   the Go tests again with the race detector, in a container
#   scripts/test.sh go ./internal/router   only go test, with any go test arguments
#
# Needs Docker. The tests use their own Postgres container, which is removed at
# the end, so they never touch the development database.
set -euo pipefail
cd "$(dirname "$0")/.."

# Windows: use the portable Go toolchain when Go is not on PATH.
if ! command -v go >/dev/null && [ -x "${LOCALAPPDATA:-}/go-toolchain/go/bin/go.exe" ]; then
	PATH="$LOCALAPPDATA/go-toolchain/go/bin:$PATH"
fi

mode="${1:-all}"
case "$mode" in
all | race | go) ;;
*)
	sed -n '2,9p' "$0" | sed 's/^# \{0,1\}//'
	exit 2
	;;
esac
[ $# -gt 0 ] && shift

step() { printf '\n== %s\n' "$*"; }

db="goshop-test-$$"
trap 'docker rm -f "$db-race" "$db" >/dev/null 2>&1 || true' EXIT
trap 'exit 130' INT TERM

step "Starting a throwaway Postgres"
# Durability is off: the data lives in memory and is thrown away.
docker run -d --rm --name "$db" --label goshop-test -p 127.0.0.1::5432 \
	-e POSTGRES_USER=goshop -e POSTGRES_PASSWORD=goshop -e POSTGRES_DB=goshop \
	--tmpfs //var/lib/postgresql/data postgres:16-alpine \
	-c fsync=off -c synchronous_commit=off -c full_page_writes=off -c max_connections=300 >/dev/null
for i in $(seq 1 60); do
	# Over TCP, because the image's first-run server listens on a socket only.
	docker exec "$db" pg_isready -q -h 127.0.0.1 -U goshop && break
	[ "$i" = 60 ] && { echo "Postgres did not start" >&2; exit 1; }
	sleep 0.5
done
port="$(docker port "$db" 5432/tcp | head -n1 | sed 's/.*://')"
export TEST_DATABASE_URL="postgres://goshop:goshop@127.0.0.1:$port/goshop?sslmode=disable"

if [ "$mode" = go ]; then
	go test -tags testcost -count=1 "$@"
	exit
fi

step "Generating templates"
go run github.com/a-h/templ/cmd/templ generate

if [ "$mode" = race ]; then
	step "Go tests with the race detector"
	here="$(pwd -W 2>/dev/null || pwd)"
	# Detached, then "wait": an attached "docker run" can hang on Docker Desktop
	# after the container has ended, which would hide the result.
	MSYS_NO_PATHCONV=1 docker run -d --name "$db-race" --label goshop-test --network "container:$db" \
		-v "$here:/src" -w /src -v goshop-test-cache:/root/.cache/go-build \
		-e TEST_DATABASE_URL="postgres://goshop:goshop@127.0.0.1:5432/goshop?sslmode=disable" \
		golang:1.23 go test -race -tags testcost -count=1 -timeout 15m "$@" ./... >/dev/null
	status="$(docker wait "$db-race")"
	docker logs "$db-race" 2>&1
	if [ "$status" != 0 ]; then
		step "Race check failed"
		exit 1
	fi
	step "Race check passed"
	exit
fi

# These do not depend on each other, so they run at the same time. Each one's
# output is printed whole when it ends.
logs="$(mktemp -d)"
trap 'docker rm -f "$db-race" "$db" >/dev/null 2>&1 || true; rm -rf "$logs"' EXIT
(go vet ./... && go build -o "$logs/server" ./cmd/server) >"$logs/vet" 2>&1 &
vet=$!
node --test scripts/js-tests/*.test.js >"$logs/js" 2>&1 &
js=$!
# testcost makes password hashing cheap. The production cost has its own tests.
go test -tags testcost -count=1 -timeout 15m ./... >"$logs/go" 2>&1 &
gotest=$!
go test -count=1 -run "^TestProductionCost" ./internal/auth >"$logs/cost" 2>&1 &
cost=$!

failed=0
finish() { # name, process ID, log
	local status=0
	wait "$2" || status=$?
	step "$1"
	cat "$logs/$3"
	if [ "$status" -ne 0 ]; then
		echo "FAILED: $1"
		failed=1
	fi
}
finish "Vet and build" "$vet" vet
finish "Browser-side tests" "$js" js
finish "Production password cost" "$cost" cost
finish "Go tests" "$gotest" go
if [ "$failed" -ne 0 ]; then
	step "Some checks failed"
	exit 1
fi

step "All checks passed"
