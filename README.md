# Calo Tracking

App theo dõi calo, port từ bản base của money_lover: giữ lại khung identity
(auth/user), Telegram base (link/unlink + webhook), hạ tầng (Postgres + Redis,
MCP + agent, Docker, CI) và FE scaffold. Các feature money (wallet, transaction,
txcategory + flow /add của bot) **không** port — backend calo (food/meal/...)
sẽ phát triển trên khung này.

## Tech Stack

### Backend
- **Go** 1.25+ — primary language
- **Echo** — HTTP framework
- **GORM** — ORM for PostgreSQL
- **PostgreSQL 16** — main database (runs via Docker)
- **Redis 7** — cache / session store (runs via Docker)
- **Viper** — configuration loader (reads `.env`)
- **slog** — structured logging

### Frontend
- **React 19** + **TypeScript**
- **Vite** — dev server / build tool
- **pnpm** — package manager
- **ESLint** — linting

### MCP
- **Python FastAPI** — MCP endpoint + Claude Agent brain

### Infrastructure
- **Docker Compose** — spins up PostgreSQL + Redis (dev: `docker-compose.yaml`)
- **Prod (EC2)** — `docker-compose.prod.yaml`: API plane
  (postgres/redis/migrate/backend/mcp-server/caddy `:80/:443` + auto-TLS);
  web frontend deploy lên S3 + CloudFront (xem `deploy/README.md`)

## Directory Structure

```
.
├── backend/                 # Go API server
│   ├── cmd/
│   │   └── server/
│   │       └── main.go      # Entry point
│   └── internal/
│       ├── config/          # Reads & validates config from .env
│       ├── logger/          # slog wrapper
│       ├── platform/
│       │   ├── db/          # GORM / Postgres connection + UoW
│       │   └── cache/       # Redis client + Cache interface
│       ├── server/          # Echo HTTP server, routes, health check
│       ├── feature/
│       │   ├── auth/        # Register/login/refresh/logout + JWT middleware
│       │   └── user/        # User CRUD
│       └── features/
│           └── telegram/    # Base: link-code, account, webhook (no domain flow)
├── frontend/                # React + Vite SPA (scaffold)
├── mcp-server/              # MCP tools (user/telegram base) + agent
├── scripts/
│   └── bootstrap.sh         # Dev environment setup
├── docker-compose.yaml      # Postgres + Redis services
└── Makefile                 # init, run
```

## Prerequisites

- Node.js 20+
- pnpm 11+
- Go 1.25+
- Docker + Docker Compose
- Make

## Setup

```bash
make init
```

Mở `backend/.env` và thay giá trị mặc định (nhất là `POSTGRES_PASSWORD`).

```bash
docker compose -f docker-compose.yaml up -d
docker compose -f docker-compose.yaml ps
```

## Running locally

### Backend

```bash
make run-be
```

Server runs at `http://localhost:8080`. Verify:

```bash
curl http://localhost:8080/health
# → {"status":"healthy"}
```

Migrations: `make migrate-up` (cần `migrate` CLI: `make install-migrate`).

### MCP + agent

```bash
make mcp-dev   # http://localhost:8001 (/health, /chat, /mcp)
make mcp-test
```

### Frontend

```bash
cd frontend
pnpm dev
```

Frontend runs at `http://localhost:3000`.

### Ports

| Service    | Port |
|------------|------|
| Backend    | 8080 |
| Frontend   | 3000 |
| MCP        | 8001 |
| PostgreSQL | 5432 |
| Redis      | 6379 |

## API base

- `GET /health`
- `POST /api/v1/auth/register|login|refresh` + `POST /api/v1/auth/logout` (JWT)
- `GET/PUT/DELETE /api/v1/users...` (JWT)
- `POST /api/v1/telegram/link-code`, `GET|DELETE /api/v1/telegram/account` (JWT)
- `POST /api/v1/telegram/webhook` (public, secret-token header)
