# Go Shop

A self-hosted grocery shopping assistant for one store: shoppers scan
barcodes, browse promos and the store map, and keep a cart on their phone;
staff manage inventory, promos, the map, recipes and reviews in `/admin`.
One Go binary (chi, templ, HTMX, PostgreSQL) serves both, on the store LAN.

- Deploying: [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)
- How the code is organised and the rules for changing it: [CLAUDE.md](CLAUDE.md)

## Development

```bash
docker compose up -d db
make generate           # templ, pinned in go.mod
DATABASE_URL="postgres://goshop:goshop@localhost:5432/goshop?sslmode=disable" go run ./cmd/server
```

Windows: `powershell -ExecutionPolicy Bypass -File scripts\dev-windows.ps1`.

Tests: `make test` (set `TEST_DATABASE_URL` to the dev database to include
the DB-backed tests).
