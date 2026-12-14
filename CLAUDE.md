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
(FastAPI + Claude Agent SDK), `scripts/setup-local.sh` (dev setup),
`docker-compose.yaml` (Postgres + Redis). Root `package.json` holds the
npm orchestration scripts (à la axgroup-ai-ad-system: `npm run dev`,
`npm test`, `npm run db:*`) — no Makefile.

## Common commands

```bash
npm run setup                          # one-shot: env files, deps, docker DB, migrate+seed
npm run dc:up                          # start Postgres + Redis
npm run dc:ps                          # check service health

# Backend (npm scripts cd into backend/ for you)
npm run dev:backend                    # air hot-reload on :8080 (rebuild on .go/.env change)
cd backend && go build ./...           # compile check

# DB (dev database; migrate CLI auto-falls back to docker if not installed)
npm run db:migrate                      # apply pending migrations (+ seeds)
npm run db:status                       # current schema version
npm run db:new                           # scaffold a new migration pair

# Tests — auto-reset the DEDICATED test DB first (clear + migrate + reseed),
# never the dev DB (same convention as axgroup-ai-ad-system)
npm test                                 # reset calo_tracking_test + go test + pytest + lint
npm run test:backend                     # go test only (no DB reset)
npm run test:mcp                         # pytest only (no DB reset)

# MCP
npm run dev:mcp                          # uvicorn on :8001, --reload --reload-dir app

# Frontend
npm run dev:frontend                     # Vite dev server on :3000 (predev kills ports)
cd frontend && pnpm build              # tsc + vite build
cd frontend && pnpm lint               # eslint

# Everything at once (backend + frontend + mcp, like `npm run dev` in augue)
npm run dev
```

Verify backend health:
```bash
curl http://localhost:8080/health      # → {"status":"healthy"}
```

## Backend architecture

`backend/cmd/server/main.go` wires everything together: load config → init logger → connect Postgres → connect Redis → build Echo server → SetupTelegramWebhook → start. Uses `signal.NotifyContext` for graceful shutdown.

Layered by concern under `internal/`:

- **`config/`** — Viper-backed. Reads `backend/.env` (relative path, so `go run` must happen with `backend/` as cwd; `npm run dev:backend` handles this). Missing `.env` falls back to `SetDefault`.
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
- **`npm run dev:*` must cd into the package dir**, because Viper's `SetConfigFile(".env")` is relative to cwd.
- **Tests run against the dedicated `calo_tracking_test` DB, never the dev DB**: `scripts/test.sh` / `db.sh reset` wipe the target (`down -all`) before re-migrating + reseeding. Same rule as axgroup-ai-ad-system.
- **No Co-Authored-By trailer in commits** — when asked to commit, omit the trailer.
- **Never push without an explicit ask** — `git push` only on "push" / "commit and push" / "push lên remote". Bare "commit" = local-only.
- **Ask when ambiguous** — if a request has multiple valid interpretations where the choice changes the outcome, ask first instead of guessing.
- **Migrations are sequential**: `1` users, `2` unique active email, `3` telegram_accounts. New tables get the next number, with matching up/down files.

## Things that are easy to miss

- `backend/.env` is gitignored; only `.env.example` is tracked. `setup-local.sh` copies one from the other.
- `gen-feature` scaffolds into `backend/internal/features/<name>` (plural) while identity lives under `feature/` (singular) — keep that split.
- The frontend is still the Vite starter template — real calo UI hasn't started.
- Telegram is webhook-only (no polling). Local testing needs a public tunnel (e.g. `cloudflared tunnel --url http://localhost:8080`) + `TELEGRAM_WEBHOOK_URL=https://<host>/api/v1/telegram/webhook`.

## Definition of Done — test gate (bắt buộc)

Implement xong KHÔNG đồng nghĩa với xong việc. Một task chỉ được coi là
hoàn thành khi gate kiểm chứng bên dưới chạy **full xanh**. Nếu đỏ, agent
phải đọc log, sửa những chỗ bị hỏng, rồi chạy lại — lặp lại cho đến khi
xanh toàn bộ. Không được kết luận "xong", không được commit/push code
đang đỏ để "sửa sau".

Gate backend (khớp CI `ci.yaml`: lint + `go test -race` + build):

```bash
cd backend && go build ./...                                    # compile check
cd backend && go test ./... -race -count=1                      # full test, như CI (CI thêm -coverprofile)
CGO_ENABLED=0 go build -o main ./cmd/server/main.go            # verify build như CI (chạy trong backend/)
```

Gate lint:

```bash
cd backend && golangci-lint run ./...                           # phải 0 issues
```

Lưu ý môi trường (đã gặp thực tế): Go local (1.27) mới hơn Go CI dùng
(theo `backend/go.mod`, hiện 1.25.x) khiến `golangci-lint` báo lỗi
`typecheck: export data version ... greater than maximum supported`
dù code không sai. Đây là lỗi toolchain, không phải lỗi code — chạy lại
lint với đúng toolchain của CI để có kết quả thật:

```bash
cd backend && GOTOOLCHAIN=go1.25.1 golangci-lint run ./...
```

(Thay `go1.25.1` bằng đúng version trong `backend/go.mod` nếu nó đổi.)

Quy tắc áp dụng cho mọi thay đổi backend, kể cả refactor "nhỏ" (ví dụ:
xóa/hàm wrapper chết sẽ bị linter `unused` bắt và làm đỏ CI).
Xem thêm rule 3 trong "Commit grouping": build + chạy test liên quan
sau mỗi commit — test gate ở đây là bản đầy đủ của rule đó.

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
