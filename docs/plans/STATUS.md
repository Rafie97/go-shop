# Plan status

- 00 — done
- 01 — todo
- 02 — todo
- 03 — todo
- 04 — todo
- 05 — todo
- 06 — todo
- 07 — todo
- 08 — todo

## Plan 00 — Setup and migrations (done)

Files changed:
- internal/db/conn.go — appended the 9 missing CREATE TABLE statements and all CREATE INDEX statements (8 existing + 4 new).
- db/schema.sql — appended the 4 new CREATE INDEX statements.
- cmd/server/main.go — fixed a pre-existing build break: it called `router.New(h, pool)` but `router.New` takes one argument.
- docs/plans/STATUS.md — this file.

Deviations:
- `winget install GoLang.Go` stalled (likely on elevation), so Go 1.27.4 was installed as a portable zip under `%LOCALAPPDATA%\go-toolchain`; templ v0.3.977 (the version in go.mod) was installed with `go install`.
- No column differences were found between the existing conn.go table definitions and db/schema.sql; nothing had to be changed for step 4.
- The pre-existing `setupCheckMiddleware` in router.go is still unused (it does not compile against *pgxpool.Pool); it was left untouched and out of scope for this plan.

Verified in the terminal:
- templ generate, go vet ./..., go build all exit 0.
- `docker compose exec db psql -U goshop -d goshop -c "\dt"` lists all 17 tables.
- Started the app twice; second start was clean and `/api/health` returned 200.
- Created a dev admin via `/setup/admin`, logged in, and `/admin/recipes` returned 200 with no load error.

Manual checks outstanding: none.

