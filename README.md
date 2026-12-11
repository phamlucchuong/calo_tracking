# Calo Tracking

App theo dõi calo: backend Go (identity + profile + body + nutrition +
Telegram bot), MCP-server Python (tools + AI agent chat), frontend
React + Vite. Local chạy bằng Docker Compose; prod chạy API plane trên
EC2 (host nginx reverse proxy), frontend host trên S3 + CloudFront.

## Architecture

```mermaid
graph TB
    subgraph Clients["Clients"]
        Web["Web SPA<br/>(React 19 + Vite)"]
        TG["Telegram App"]
        Ext["MCP clients / AI agent"]
    end

    subgraph Edge["Edge (prod EC2)"]
        CDN["S3 + CloudFront<br/>(frontend hosting)"]
        Nginx["host nginx :80/:443<br/>(reverse proxy, ngoài compose)"]
    end

    subgraph AppPlane["App plane (docker-compose)"]
        BE["Backend (Go 1.25 + Echo)<br/>auth / user / profile / body / nutrition / telegram"]
        MCP["MCP server (FastAPI)<br/>/mcp tools + /chat agent"]
        Mig["migrate (one-shot)<br/>golang-migrate + seeds"]
    end

    subgraph Data["Data"]
        PG[("PostgreSQL 16")]
        RD[("Redis 7<br/>sessions / link-code / blacklist")]
    end

    subgraph External["External systems"]
        TgAPI["Telegram Bot API<br/>(webhook-only, no polling)"]
        LLM["OpenCode LLM<br/>(OpenAI-compatible)"]
    end

    Web --> CDN
    CDN --> Nginx
    TG --> TgAPI
    TgAPI --> Nginx
    Ext --> Nginx
    Nginx --> BE
    Nginx --> MCP
    MCP --> BE
    BE --> PG
    BE --> RD
    Mig --> PG
    BE --> TgAPI
    BE --> LLM
    MCP --> LLM
```

Local dev: `npm run dev` chạy thẳng 3 process (backend `:8080`,
frontend `:3000`, mcp `:8001`); Postgres/Redis chạy trong Docker.

## Setup

### Prerequisites

- Node.js 20+ (kèm `npm`)
- pnpm 11+ (cho `frontend/`)
- Go 1.25+
- Docker + Docker Compose
- Python 3.10+ (cho `mcp-server/.venv`, script setup tự tạo)

### 1. Setup

```bash
git clone <repository-url>
cd calo_tracking

# One-shot: copy env templates, cài deps, dựng DB, migrate + seed
npm install
npm run setup
```

### 2. Environment Variables

**Backend** (`backend/.env`)

| Variable | Description | Local value |
|----------|-------------|-------------|
| `PORT` | API listen port | `8080` |
| `ENVIRONMENT` | `local` / `production` (prod = Secure cookie + Strict SameSite) | `dev` |
| `POSTGRES_HOST` / `POSTGRESQL_PORT` | Dev DB host/port (container luôn `postgresql:5432`) | `localhost` / `5434` |
| `POSTGRES_USER` / `POSTGRES_PASSWORD` / `POSTGRES_DB` | Dev DB credentials | `user` / `password` / `calo_tracking` |
| `REDIS_HOST` / `REDIS_PORT` | Redis (container luôn `redis:6379`) | `localhost` / `6379` |
| `JWT_ACCESS_SECRET` / `JWT_REFRESH_SECRET` | Ký JWT (phải khác nhau, ≥ 32 ký tự ở prod) | placeholder |
| `ACCESS_TOKEN_EXPIRATION` / `REFRESH_TOKEN_EXPIRATION` | TTL token (phút) | `5` / `1440` |
| `ALLOWED_ORIGINS` | CORS origins (prod: domain CloudFront, phân tách bằng `,`) | `http://localhost:3000` |
| `TELEGRAM_ENABLED` / `TELEGRAM_BOT_TOKEN` | Bật bot + token từ @BotFather | `false` / trống |
| `TELEGRAM_WEBHOOK_URL` / `TELEGRAM_WEBHOOK_SECRET` | URL công khai + secret verify webhook | trống |
| `OPENCODE_API_KEY` / `OPENCODE_MODEL` | AI hỏi-đáp trong bot (trống = tắt AI) | trống |

**MCP server** (`mcp-server/.env`)

| Variable | Description | Local value |
|----------|-------------|-------------|
| `BACKEND_URL` | Go backend (trong compose phải là `http://backend:8080`) | `http://localhost:8080` |
| `HOST` / `PORT` | Listen | `0.0.0.0` / `8001` |
| `OPENCODE_API_KEY` | LLM cho `POST /chat` (thiếu → `/chat` trả 502) | trống |

**Frontend** (`frontend/.env`)

| Variable | Description | Local value |
|----------|-------------|-------------|
| `VITE_API_URL` | Base URL gọi API (build S3: `https://<domain-api>`) | `http://localhost:8080` |
| `VITE_PORT` | Vite dev port | `3000` |

**Root** (`.env`, optional cho `docker-compose.prod.yaml`)

| Variable | Description | Value |
|----------|-------------|-------|
| `BACKEND_IMAGE` / `MCP_SERVER_IMAGE` | Override image khi deploy (mặc định build từ source) | trống |

### 3. Run

```bash
npm run dev   # backend :8080 + frontend :3000 + mcp :8001 (predev tự kill-ports)
```

Mở `backend/.env` và thay giá trị mặc định (nhất là `POSTGRES_PASSWORD`)
trước khi dùng chung DB với người khác.

## Development Commands

| Command | Description |
|---------|-------------|
| `npm run dev` | Chạy cả 3 services cùng lúc (backend + frontend + mcp) |
| `npm run dev:backend` | Go API (`go run ./cmd/server/main.go`, :8080) |
| `npm run dev:frontend` | Vite dev server (:3000) |
| `npm run dev:mcp` | MCP + agent (`uvicorn`, :8001) |
| `npm run kill-ports` | Giải phóng ports 3000/8001/8080 |
| `npm run setup` | Setup môi trường local một lần (xem Setup) |
| `npm run db:migrate` | Migrate dev DB lên bản mới nhất (+ seeds) |
| `npm run db:status` | Xem schema version hiện tại |
| `npm run db:down` | Roll back 1 migration |
| `npm run db:new` | Scaffold cặp migration up/down mới |
| `npm run db:reset` | Reset **test DB**: clear + migrate + nạp lại seed |
| `npm test` | Full test: reset test DB + `go test` + `pytest` + `lint` |
| `npm run test:backend` | Chỉ `go test` (không reset DB) |
| `npm run test:mcp` | Chỉ `pytest` (không reset DB) |
| `npm run test:frontend` | Chỉ `eslint` |
| `cd backend && go build ./...` | Compile check |
| `npm run gen-feature <name>` | Scaffold feature Go mới (`dto/model/handler/service/...`) |
| `npm run dc:up` / `dc:down` / `dc:ps` / `dc:logs` | Điều khiển Postgres + Redis local |
| `npm run deploy` / `deploy:check` | Deploy / kiểm tra deploy EC2 (xem `deploy/README.md`) |
| `npm run backup` | Backup volumes prod vào `./backups/` |

## Environment Configuration

| Environment | DB | API host | Frontend | DB port |
|-------------|----|----------|----------|---------|
| Local | Docker Postgres (`calo_tracking`) | `localhost:8080` | Vite `:3000` | `5434` → container `5432` |
| Test | Docker Postgres (`calo_tracking_test`, auto-reset khi `npm test`) | — | — | `5434` → container `5432` |
| Production (EC2) | Docker Postgres (internal only) | host nginx `https://<domain>` (certbot TLS) | S3 + CloudFront | container `5432` |

### Khi nào dùng dev DB vs test DB

- **Dev DB** (`calo_tracking`, port 5434): dữ liệu dev tay của bạn.
  `npm test` **không bao giờ** động vào DB này.
- **Test DB** (`calo_tracking_test`): mỗi lần `npm test` / `npm run db:reset`
  đều `down -all` (xóa sạch) rồi `up` lại (migrate + seed). Quy ước này
  copy từ axgroup-ai-ad-system để test "xanh" không bao giờ là do dữ liệu
  cũ còn sót.

## Features (chức năng)

### Auth & Identity — `POST /api/v1/auth/*`
- Register/login (bcrypt + cặp JWT access/refresh), refresh rotation có
  phát hiện reuse qua Redis, logout blacklist access `jti`.
- Middleware `JWTAuth` / `OptionalJWTAuth`: đọc cookie `access_token` trước,
  rồi mới `Authorization: Bearer`.

### User — `GET/PUT/DELETE /api/v1/users/*`
- CRUD user, soft-delete qua `deleted_at`.

### Profile — `GET/PUT /api/v1/profiles/me`
- Hồ sơ calo cá nhân (tuổi, giới tính, chiều cao, mục tiêu...).

### Body — `/api/v1/body/*`
- `POST /measurements` ghi cân nặng/số đo, `GET /latest` số đo mới nhất,
  `GET /trend` xu hướng, `GET /measurements` lịch sử.

### Nutrition — `/api/v1/nutrition/*`
- `foods`: search + CRUD món ăn (kèm ~57 món Việt seed sẵn, `user_id IS NULL`).
- `meals`: log bữa ăn, list theo ngày, xóa log.
- `water`: log/lịch sử nước uống.
- `targets` (GET/PUT) + `summary`: chỉ tiêu và tổng kết calo/ngày.

### Telegram bot — `/api/v1/telegram/*` (webhook-only, không polling)
- `POST /link-code` (JWT) tạo mã 10 phút (`tg:link:` trong Redis),
  `GET/DELETE /account` xem/gỡ liên kết.
- `POST /webhook` (public, verify secret-token + identity): nhận `/start`,
  `/link`, `/unlink`, `/help`, flow log món; text lạ được AI trả lời khi
  có `OPENCODE_API_KEY`.

### MCP + AI agent — `:8001`
- `/mcp` (Streamable HTTP): tools `list_users`, `get_user`,
  `create_telegram_link_code`, `get_telegram_account`, `unlink_telegram`
  — domain tools (food/meal/...) thêm theo cùng pattern khi backend có endpoint.
- `POST /chat`: agent hỏi-đáp, gọi ngược backend qua `BackendClient`
  (cần JWT của user + `OPENCODE_API_KEY`, thiếu key → 502).

## Data Preparation (seed & reset)

- Seed món Việt nằm trong migration `11_seed_vietnamese_foods` — chạy
  `npm run db:migrate` là có, không cần import tay.
- `npm test` tự reset test DB mỗi lần chạy (clear + migrate + seed).
- Muốn reset tay: `npm run db:reset` (test) hoặc
  `bash scripts/db.sh reset dev` (dev, có hỏi confirm).
- Prod: `npm run backup` (cron hàng ngày, xem `deploy/README.md`).

## Troubleshooting

| Problem | Solution |
|---------|----------|
| Port 3000/8001/8080 in use | `npm run kill-ports` |
| Migration error / version kẹt | `npm run db:status`, rồi `npm run db:down` + `npm run db:migrate`; test DB thì `npm run db:reset` |
| Cannot connect DB sau restart máy | `npm run dc:up` rồi `npm run dc:ps` |
| Test thấy seed cũ / thiếu bảng | `npm test` luôn reset test DB trước; đừng chạy test vào dev DB |
| CORS từ web S3 | `ALLOWED_ORIGINS` phải chứa domain CloudFront, không trailing slash |
| Cookie không lưu (prod) | Secure cookie cần HTTPS — dùng domain + TLS, đừng chạy IP-only |
| `POST /chat` 502 | Thiếu `OPENCODE_API_KEY` trong `mcp-server/.env` |
| Bot không nhận update | Webhook-only: cần URL công khai (`cloudflared` local / domain prod) + `TELEGRAM_ENABLED=true` |

## Directory Structure

```
.
├── backend/                        # Go API server
│   ├── cmd/server/main.go          # Entry point
│   ├── migrations/                 # golang-migrate (1..11 + seed món Việt)
│   └── internal/
│       ├── config/                 # Viper: đọc & validate backend/.env
│       ├── logger/                 # slog wrapper
│       ├── platform/db|cache/      # GORM/Postgres + Redis client/Cache
│       ├── server/                 # Echo server, routes, /health
│       ├── feature/auth|user|identity/
│       ├── features/profile|body|nutrition|telegram/
│       └── pkg/                    # JSONOK/JSONList/JSONCreated/JSONError
├── frontend/                       # React 19 + Vite SPA (pnpm)
├── mcp-server/                     # FastAPI: /mcp tools + /chat agent
│   └── app/tools.py                # MCP tools (user/telegram base)
├── scripts/
│   ├── setup-local.sh              # Setup dev (numbered steps)
│   ├── db.sh                       # Migrations + reset (up/down/version/new/reset)
│   ├── test.sh                     # Reset test DB + run all suites
│   ├── deploy.sh / backup.sh       # EC2 deploy + backup
│   └── gen-feature.sh              # Scaffold feature Go mới
├── package.json                    # npm orchestration (dev/db/test/deploy)
├── docker-compose.yaml             # Local: Postgres + Redis
├── docker-compose.prod.yaml        # Prod EC2: API plane (postgres/redis/migrate/backend/mcp-server; nginx nằm ngoài compose)
├── deploy/                         # nginx.example.conf, migrate.sh, README deploy
└── docs/
```

## API base

- `GET /health`
- `POST /api/v1/auth/register|login|refresh` + `POST /api/v1/auth/logout` (JWT)
- `GET/PUT/DELETE /api/v1/users...` (JWT)
- `GET/PUT /api/v1/profiles/me` (JWT)
- `POST|GET /api/v1/body/measurements`, `GET /api/v1/body/latest|trend` (JWT)
- `GET|POST|PUT|DELETE /api/v1/nutrition/foods...`, `POST|GET|DELETE .../meals...`, `POST|GET .../water`, `GET|PUT .../targets`, `GET .../summary` (JWT)
- `POST /api/v1/telegram/link-code`, `GET|DELETE /api/v1/telegram/account` (JWT)
- `POST /api/v1/telegram/webhook` (public, secret-token header)
- MCP: `/mcp` (tools), `POST /chat`, `GET /health` (:8001)
