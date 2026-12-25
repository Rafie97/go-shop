#!/usr/bin/env bash
# Run every check on this machine. GitHub Actions runs this same script.
#
#   scripts/test.sh                        everything: templ, vet, build, Go and browser-side tests
#   scripts/test.sh race                   the Go tests again with the race detector, in a container
#   scripts/test.sh fuzz                   each fuzz target for 30 seconds
#   scripts/test.sh browser                real pages in headless Chrome, in containers
#   scripts/test.sh images                 the Docker image, HTTPS setup and NixOS module
#   scripts/test.sh go ./internal/router   only go test, with any go test arguments
#
# Needs Docker. The tests use their own Postgres container, which is removed at
# the end, so they never touch the development database. Two runs can go at
# once: each uses at most half the CPUs, and every test has a time limit
# (scripts/test-budget.js).
set -euo pipefail
cd "$(dirname "$0")/.."

# Windows: use the portable Go toolchain when Go is not on PATH.
if ! command -v go >/dev/null && [ -x "${LOCALAPPDATA:-}/go-toolchain/go/bin/go.exe" ]; then
	PATH="$LOCALAPPDATA/go-toolchain/go/bin:$PATH"
fi

mode="${1:-all}"
case "$mode" in
all | race | go | fuzz | browser | images) ;;
*)
	sed -n '2,10p' "$0" | sed 's/^# \{0,1\}//'
	exit 2
	;;
esac
[ $# -gt 0 ] && shift

step() { printf '\n== %s\n' "$*"; }

if [ "$mode" = images ]; then
	step "Container checks"
	bash scripts/image-tests/run.sh
	exit
fi

# Half the CPUs, at least 2, so a second run or the race check has room.
half=$(($(nproc 2>/dev/null || echo 4) / 2))
[ "$half" -lt 2 ] && half=2
# Each worktree generates its own files and has its own Git directory.
lock="$(git rev-parse --absolute-git-dir)/goshop-test-generate.lock"

db="goshop-test-$$"
cleanup() {
	docker rm -f "$db-race" "$db" >/dev/null 2>&1 || true
	[ -n "${locked:-}" ] && rmdir "$lock" 2>/dev/null
	[ -n "${logs:-}" ] && rm -rf "$logs"
	return 0
}
trap cleanup EXIT
trap 'exit 130' INT TERM

step "Starting a throwaway Postgres"
# Durability is off: the data lives in memory and is thrown away.
MSYS_NO_PATHCONV=1 docker run -d --rm --name "$db" --label goshop-test -p 127.0.0.1::5432 --memory 1g \
	-e POSTGRES_USER=goshop -e POSTGRES_PASSWORD=goshop -e POSTGRES_DB=goshop \
	--tmpfs /var/lib/postgresql/data:size=512m postgres:16-alpine \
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
	go test -tags testcost -p "$half" -count=1 "$@"
	exit
fi

step "Generating templates"
# One run at a time writes the generated files, so another run never compiles
# a half-written one.
for i in $(seq 1 120); do
	mkdir "$lock" 2>/dev/null && { locked=1; break; }
	[ "$i" = 120 ] && { echo "Another run has held $lock for 2 minutes; remove it if no run is going" >&2; exit 1; }
	sleep 1
done
go run github.com/a-h/templ/cmd/templ generate
rmdir "$lock"
locked=

if [ "$mode" = browser ]; then
	step "Browser tests"
	bash scripts/browser-tests/run.sh
	exit
fi

if [ "$mode" = fuzz ]; then
	step "Fuzzing each target for 30 seconds"
	fuzztime="${FUZZTIME:-30s}"
	go test -tags testcost -run '^$' -fuzz '^FuzzParseCartLines$' -fuzztime "$fuzztime" ./internal/handlers/partials
	go test -tags testcost -run '^$' -fuzz '^FuzzParseWishlistSummaries$' -fuzztime "$fuzztime" ./internal/handlers/partials
	go test -tags testcost -run '^$' -fuzz '^FuzzParseReceipt$' -fuzztime "$fuzztime" ./internal/handlers/partials
	go test -tags testcost -run '^$' -fuzz '^FuzzParseReviewFields$' -fuzztime "$fuzztime" ./internal/handlers/partials
	go test -tags testcost -run '^$' -fuzz '^FuzzParseMapSave$' -fuzztime "$fuzztime" ./internal/handlers/admin
	go test -tags testcost -run '^$' -fuzz '^FuzzForwardedClient$' -fuzztime "$fuzztime" ./internal/reqinfo
	go test -tags testcost -run '^$' -fuzz '^FuzzDecodeInvoice$' -fuzztime "$fuzztime" ./internal/lightning
	step "Fuzz checks passed"
	exit
fi

if [ "$mode" = race ]; then
	step "Go tests with the race detector"
	here="$(pwd -W 2>/dev/null || pwd)"
	# Detached, then "wait": an attached "docker run" can hang on Docker Desktop
	# after the container has ended, which would hide the result.
	MSYS_NO_PATHCONV=1 docker run -d --name "$db-race" --label goshop-test --network "container:$db" \
		--cpus "$half" --memory 4g \
		-v "$here:/src" -w /src -v goshop-test-cache:/root/.cache/go-build \
		-e TEST_DATABASE_URL="postgres://goshop:goshop@127.0.0.1:5432/goshop?sslmode=disable" \
		golang:1.23 go test -json -race -tags testcost -p "$half" -count=1 -timeout 10m "$@" ./... >/dev/null
	status="$(docker wait "$db-race")"
	logs="$(mktemp -d)"
	docker logs "$db-race" >"$logs/race" 2>&1
	# The race detector makes code about five times slower.
	node scripts/test-budget.js "$logs/race" 5 || status=1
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
(go vet ./... && go build -o "$logs/server" ./cmd/server) >"$logs/vet" 2>&1 &
vet=$!
node --test scripts/js-tests/*.test.js >"$logs/js" 2>&1 &
js=$!
# testcost makes password hashing cheap. The production cost has its own tests.
gotests() { # log name, go test arguments
	local name="$1" status=0
	shift
	go test -json -p "$half" -count=1 -timeout 2m "$@" >"$logs/$name.json" 2>&1 || status=1
	node scripts/test-budget.js "$logs/$name.json" >"$logs/$name" 2>&1 || status=1
	return "$status"
}
gotests go -tags testcost -coverprofile="$logs/cover.out" ./... &
gotest=$!
gotests cost -run "^TestProductionCost" ./internal/auth &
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

step "Coverage"
node scripts/coverage.js "$logs/cover.out"

step "All checks passed"
