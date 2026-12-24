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

Tests: `scripts/test.sh` (or `make test`). It needs Docker and Node, and runs
everything on your machine against a throwaway database. `scripts/test.sh race`
adds the race detector. GitHub Actions runs both on `main` and on pull requests.
