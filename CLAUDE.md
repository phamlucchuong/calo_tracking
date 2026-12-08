# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project

Calo Tracking app, ported from the money_lover base. Keeps the base frame:
identity (`auth`/`user`), Telegram base (link/unlink + webhook, no domain
flow), infra (`platform/db`, `platform/cache`, `server`, `config`, `logger`,
`pkg`), MCP base (user/telegram tools + agent) and the frontend scaffold.
Money features (wallet/transaction/txcategory) were intentionally NOT ported —
new calo domain (food/meal/...) will grow on this frame.

Monorepo: `backend/` (Go API), `frontend/` (React + Vite), `mcp-server/`
(FastAPI + Claude Agent SDK), `scripts/bootstrap.sh` (dev setup),
`docker-compose.yaml` (Postgres + Redis).

## Common commands

```bash
make init                              # one-shot setup: install deps, copy env templates
docker compose -f docker-compose.yaml up -d   # start Postgres + Redis
docker compose -f docker-compose.yaml ps      # check service health

# Backend (run from repo root — Makefile cd's into backend/)
make run-be                            # go run ./cmd/server/main.go on :8080
cd backend && go build ./...           # compile check
cd backend && go test ./...            # unit tests

# MCP
make mcp-dev                           # uvicorn on :8001
make mcp-test                          # pytest

# Frontend
cd frontend && pnpm dev                # Vite dev server on :3000
cd frontend && pnpm build              # tsc + vite build
cd frontend && pnpm lint               # eslint
```

Verify backend health:
```bash
curl http://localhost:8080/health      # → {"status":"healthy"}
```

## Backend architecture

`backend/cmd/server/main.go` wires everything together: load config → init logger → connect Postgres → connect Redis → build Echo server → SetupTelegramWebhook → start. Uses `signal.NotifyContext` for graceful shutdown.

Layered by concern under `internal/`:

- **`config/`** — Viper-backed. Reads `backend/.env` (relative path, so `go run` must happen with `backend/` as cwd; `make run-be` handles this). Missing `.env` falls back to `SetDefault`.
- **`logger/`** — slog wrapper. `development` env → Info level; anything else → Debug + source location, both as JSON.
- **`platform/db/`** — `NewGormConfig` connects to Postgres with `sslmode=disable` (10 open / 5 idle). `IsUniqueViolation` maps PG 23505. `UnitOfWork.Do` wraps `gorm.Transaction`.
- **`platform/cache/`** — `NewRedisClient` + `Cache` interface (`Get/Set/Delete/Exists`, `ErrCacheMiss`).
- **`server/`** — Echo v5 HTTP server. `NewServer` wires user/auth/telegram only. `SetupRoutes` registers `/health`, `/api/v1/auth/*`, `/api/v1/users/*`, `/api/v1/telegram/*`. `SetupTelegramWebhook` is a no-op unless enabled.
- **`pkg/`** — Response helpers. Use `JSONOK/JSONList/JSONCreated/JSONError` for every handler — uniform envelope with `data/error/meta/timestamp`. Don't `c.JSON(...)` directly.
- **`feature/auth/`** — register/login (bcrypt + JWT pair), refresh rotation with Redis blacklist/reuse detection, logout (blacklist access jti), `JWTAuth` + `OptionalJWTAuth` middleware (cookie `access_token` first, then `Authorization: Bearer`).
- **`feature/user/`** — plain CRUD on `users` (soft-delete via `deleted_at`). No domain relations in base.
- **`features/telegram/`** — BASE only: `TelegramAccount` model + repo, link-code via Redis (`tg:link:`, 10m TTL), `HandleUpdate` for `/start|/link|/unlink|/help`. No calo/food flow yet — add it here when the domain exists.

## Key conventions

- **Postgres env var naming**: image-native `POSTGRES_USER`/`POSTGRES_PASSWORD`/`POSTGRES_DB` (so docker-compose `env_file` works without a mapping block). `POSTGRESQL_PORT` is the only `POSTGRESQL_*` name kept, used by both compose and Go DSN.
- **Echo v5**: signature is `func(c *echo.Context) error` (note `*echo.Context`). Use `pkg.JSON*` helpers — don't `c.JSON(...)` directly.
- **`make run-be` must cd into `backend/`**, because Viper's `SetConfigFile(".env")` is relative to cwd.
- **No Co-Authored-By trailer in commits** — when asked to commit, omit the trailer.
- **Never push without an explicit ask** — `git push` only on "push" / "commit and push" / "push lên remote". Bare "commit" = local-only.
- **Ask when ambiguous** — if a request has multiple valid interpretations where the choice changes the outcome, ask first instead of guessing.
- **Migrations are sequential**: `1` users, `2` unique active email, `3` telegram_accounts. New tables get the next number, with matching up/down files.

## Things that are easy to miss

- `backend/.env` is gitignored; only `.env.example` is tracked. `bootstrap.sh` copies one from the other.
- `gen-feature` scaffolds into `backend/internal/features/<name>` (plural) while identity lives under `feature/` (singular) — keep that split.
- The frontend is still the Vite starter template — real calo UI hasn't started.
- Telegram is webhook-only (no polling). Local testing needs a public tunnel (e.g. `cloudflared tunnel --url http://localhost:8080`) + `TELEGRAM_WEBHOOK_URL=https://<host>/api/v1/telegram/webhook`.

## Commit grouping

When asked to commit, split the work into multiple commits grouped by **concern / layer**, not by file or by hunk size. One commit = one coherent change that can stand on its own, be reverted independently, and reviewed without reading the whole stack.

Group by these axes — pick whichever applies, but never blend them in one commit:

- **Refactor vs. feature vs. fix vs. chore**
- **Layer / package** — `feat(db)` vs `feat(user)` stay separate even in the same PR.
- **Migrations vs. code** — schema changes get their own commit.
- **Tests vs. production code** — separate `test:` commits unless the test is non-load-bearing.
- **Wiring / plumbing** — route registration, config keys, generated mocks go in `chore(<area>):`.

Concrete rules:

1. Stage with `git add -p` (or a partial patch + `git apply --cached`). Do not `git add .`.
2. After staging, run `git diff --cached --stat` to confirm only intended files are staged.
3. Build (`cd backend && go build ./...`) and run relevant tests after each commit — never ship a broken tree.
4. Conventional Commits: `<type>(<scope>): <imperative summary>`. Body explains *why*, not *what*. No `Co-Authored-By: Claude` trailer.
