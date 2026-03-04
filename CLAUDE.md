# Go Shop - Claude Code Instructions

Self-hosted grocery store shopping assistant built with Go, HTMX, and templ.
This is a port of the React Native/Expo app in `../scan-containers`.

## Current Status

**Build status**: Compiles successfully
**Runtime status**: Untested - needs database and first run

### What's Complete
- [x] Project structure and architecture
- [x] Go server with chi router (`cmd/server/main.go`)
- [x] Database schema (`db/schema.sql`)
- [x] All templ templates (pages, admin, components, layouts)
- [x] Static assets (CSS, JS including HTMX and barcode scanner)
- [x] NixOS module with SOPS support (`flake.nix`)
- [x] Authentication (sessions, middleware, bcrypt passwords)
- [x] All handlers scaffolded

### What Needs Work
- [ ] Test the app actually runs
- [ ] Verify database migrations work
- [ ] Test all routes return proper responses
- [ ] Ensure HTMX partials work correctly
- [ ] Test barcode scanner with camera
- [ ] Admin portal functionality
- [ ] Fix any runtime errors

## Quick Reference

### Build Commands
```bash
# Enter dev shell
nix develop
# OR without flakes:
nix-shell -p go templ

# Generate templ files (required after .templ changes)
templ generate

# Build binary
go build -o bin/server ./cmd/server

# Run in development
ENV=development go run ./cmd/server
```

### Project Structure
```
cmd/server/main.go      - Entry point
internal/
  config/config.go      - Environment config
  db/db.go              - PostgreSQL connection + migrations
  auth/                 - Sessions, middleware, passwords
  handlers/             - HTTP handlers (pages/, admin/, partials/, api/)
  router/router.go      - All route definitions
  services/             - Business logic
  models/types.go       - Domain types
templates/              - All .templ files
static/                 - CSS, JS assets
```

### Key Files to Check When Debugging
1. `internal/router/router.go` - All routes defined here
2. `internal/db/db.go` - Database connection and migration
3. `cmd/server/main.go` - Server startup sequence
4. `templates/layouts/` - Base HTML layouts

## Human Intervention Points

### 1. Database Setup

**NixOS users**: Skip this - the NixOS module handles it declaratively via `services.postgresql.ensureDatabases`.

**Non-NixOS development only**:
```bash
# Create PostgreSQL database and grant permissions
sudo -u postgres createdb goshop
sudo -u postgres createuser $USER
sudo -u postgres psql -c "GRANT ALL ON DATABASE goshop TO $USER;"
sudo -u postgres psql -d goshop -c "GRANT ALL ON SCHEMA public TO $USER;"
```

### 2. Environment Variables for Development
```bash
# Not needed - defaults work for NixOS with local PostgreSQL
# Just run: ENV=development ./bin/server
```

### 3. NixOS Deployment
Add to configuration.nix:
```nix
let
  goshop = builtins.getFlake "path:/home/rafa/Documents/code/go-shop";
in {
  imports = [ goshop.nixosModules.go-shop ];

  services.go-shop = {
    enable = true;
    domain = "goshop.local";
    port = 8081;
  };
}
```
Then run: `sudo nixos-rebuild switch`

### 4. Testing Camera/Barcode Scanner
Camera requires HTTPS. For local testing:
- Use `localhost` (browsers allow camera on localhost)
- Or configure ACME in the NixOS module for real HTTPS

## Completing the Prototype

### Phase 1: Get It Running
1. Generate templ files: `templ generate`
2. Build: `go build -o bin/server ./cmd/server`
3. Set up database (see above)
4. Run: `ENV=development ./bin/server`
5. Open http://localhost:8080
6. Should redirect to `/setup` for first admin creation

### Phase 2: Verify Core Features
Test each route manually:

**Customer App (mobile-first)**
- `/` - Home/Scan page
- `/promos` - Items on sale
- `/map` - Store map
- `/cart` - Shopping cart
- `/account` - User profile

**Admin Portal**
- `/admin` - Dashboard
- `/admin/inventory` - Item management
- `/admin/promos` - Toggle sales
- `/admin/map` - Edit store layout
- `/admin/recipes` - Create recipes
- `/admin/users` - User management
- `/admin/preview` - Device preview

### Phase 3: Fix Issues
Common issues to watch for:
1. **Template errors**: Check templ syntax, regenerate with `templ generate`
2. **Database errors**: Check schema matches models in `internal/models/types.go`
3. **404s**: Check route definitions in `internal/router/router.go`
4. **HTMX not working**: Check `hx-` attributes and partial templates

### Phase 4: Compare with Original
Reference app: `../scan-containers`
- Compare features side-by-side
- Ensure data models match
- Match the UI/UX patterns

## Architecture Decisions

| Component | Choice | Reason |
|-----------|--------|--------|
| Language | Go | Compiled, simple, great Nix support |
| Templates | templ | Type-safe JSX-like, compiles to Go |
| Interactivity | HTMX | Server-side rendering, minimal JS |
| Router | chi | Lightweight, good middleware |
| Database | PostgreSQL | Robust, NixOS native support |
| Auth | Sessions in DB | Simple, no JWT complexity |

## API Patterns

### Page Handlers (return full HTML)
```go
func (h *Handler) SomePage(w http.ResponseWriter, r *http.Request) {
    data := h.service.GetData(r.Context())
    templates.SomePage(data).Render(r.Context(), w)
}
```

### HTMX Partials (return HTML fragments)
```go
func (h *Handler) SomePartial(w http.ResponseWriter, r *http.Request) {
    data := h.service.GetData(r.Context())
    templates.SomePartial(data).Render(r.Context(), w)
}
```

### API Handlers (return JSON)
```go
func (h *Handler) SomeAPI(w http.ResponseWriter, r *http.Request) {
    data := h.service.GetData(r.Context())
    w.Header().Set("Content-Type", "application/json")
    json.NewEncoder(w).Encode(data)
}
```

## Debugging Tips

1. **Check generated files**: Look at `*_templ.go` files after `templ generate`
2. **Database queries**: Add logging in `internal/db/db.go`
3. **Route matching**: chi has good debug logging, enable it in router
4. **HTMX debugging**: Browser dev tools Network tab shows all requests

## Reference Implementation

The original React Native app is at `../scan-containers`. Key files:
- `apps/expo/` - Mobile app (React Native)
- `apps/admin/` - Admin portal (React)
- `packages/api/` - Backend API (Node.js)
- `packages/db/` - Database schema (Drizzle)
