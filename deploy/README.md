# Deploy prod lên EC2 (single instance, Docker Compose)

Stack API: `docker-compose.prod.yaml` — `postgresql` + `redis` (internal
only) + `migrate` (chạy 1 lần) + `backend` + `mcp-server` + `caddy`
(`:80/:443`, single public entrypoint cho API).

> Web frontend KHÔNG nằm trong stack này — deploy lên S3 + CloudFront
> (xem mục "Frontend (S3 + CloudFront)" bên dưới).

## 0. Yêu cầu

- EC2 Ubuntu 22.04/24.04 (tối thiểu 1 vCPU / 2 GB RAM), SG inbound mở
  `22` (SSH, giới hạn IP của bạn), `80`, `443`. **Không mở** `5432/6379/8080/8001`.
- (Khuyến nghị) 1 domain trỏ A-record về Elastic IP — Caddy tự cấp TLS.
  IP-only vẫn chạy được nhưng chỉ HTTP.
- EBS root ≥ 20 GB (data nằm ở docker volumes `postgresql_data/redis_data/caddy_*`).

## 1. Cài Docker trên EC2

```bash
sudo apt-get update && sudo apt-get install -y docker.io docker-compose-plugin git
sudo usermod -aG docker $USER && newgrp docker
docker compose version
```

## 2. Lấy code

```bash
git clone <repo-url> calo_tracking && cd calo_tracking
git checkout <release-tag-hoặc-main>
```

## 3. Tạo env files (không commit)

### `backend/.env` (bắt buộc)

```bash
cp backend/.env.example backend/.env
nano backend/.env
```

Đặt tối thiểu:

```env
PORT=8080
ENVIRONMENT=production
POSTGRES_USER=<đổi>
POSTGRES_PASSWORD=<random 32+ ký tự>
POSTGRES_DB=calo_tracking
POSTGRESQL_PORT=5432
REDIS_HOST=redis
REDIS_PORT=6379
POSTGRES_HOST=localhost
JWT_ACCESS_SECRET=<openssl rand -hex 32>
JWT_REFRESH_SECRET=<openssl rand -hex 32, khác access>
ACCESS_TOKEN_EXPIRATION=5
REFRESH_TOKEN_EXPIRATION=1440
ALLOWED_ORIGINS=https://<cloudfront-domain-của-bạn>
# Có thể nhiều origin, phân tách bằng dấu phẩy (không khoảng trắng):
# ALLOWED_ORIGINS=https://d1234.cloudfront.net,https://calo.example.com
# Webhook-only bot (không long-polling): Telegram gọi ngược vào URL công khai.
# Trên EC2 có domain: https://<domain>/api/v1/telegram/webhook
TELEGRAM_ENABLED=false
TELEGRAM_BOT_TOKEN=
TELEGRAM_WEBHOOK_URL=https://<domain-của-bạn>/api/v1/telegram/webhook
TELEGRAM_WEBHOOK_SECRET=<openssl rand -hex 32>
TELEGRAM_API_BASE=https://api.telegram.org
```

Lưu ý: `POSTGRES_HOST/REDIS_HOST` và `POSTGRESQL_PORT/REDIS_PORT` trong file
này chỉ dùng cho lệnh local; container `backend` đã override thành
`postgresql:5432`/`redis:6379` trong compose (kể cả khi local bạn map
`POSTGRESQL_PORT=5434` ở máy dev thì trong compose vẫn luôn là 5432).

Tạo secret nhanh: `openssl rand -hex 32`.

### `mcp-server/.env` (nếu dùng chatbot)

```bash
cp mcp-server/.env.example mcp-server/.env
nano mcp-server/.env
```

```env
BACKEND_URL=http://backend:8080
HOST=0.0.0.0
PORT=8001
OPENCODE_API_KEY=<oc_sk_...>
# OPENCODE_MODEL=muse-spark-1.3-contributor
# OPENCODE_MAX_TURNS=10
```

Không có `OPENCODE_API_KEY` thì `/health`, `/mcp/*` vẫn chạy,
riêng `POST /chat` trả `502`.

### Domain (optional nhưng nên có)

```bash
export SITE_ADDRESS=calo.example.com   # có domain -> Caddy tự HTTPS
# export SITE_ADDRESS=:80               # IP-only -> HTTP :80 (mặc định)
```

Hoặc ghi vào file `.env` ở repo root (có mẫu `.env.example`):
`SITE_ADDRESS=calo.example.com`. Cả `docker compose` và
`scripts/deploy.sh` đều đọc root `.env` này (thứ tự ưu tiên của script:
cờ `--site-address` > biến shell > root `.env` > mặc định `:80`).

## 3b. Frontend (S3 + CloudFront, ngoài compose stack)

Frontend không chạy trên EC2. Quy trình:

```bash
cd frontend
VITE_API_URL=https://<domain-api-của-bạn> pnpm build   # trỏ về EC2/Caddy
aws s3 sync dist/ s3://<bucket-của-bạn>/ --delete
aws cloudfront create-invalidation --distribution-id <id> --paths '/*'
```

Yêu cầu phía backend (đã chuẩn bị trong stack này):

- `ALLOWED_ORIGINS` trong `backend/.env` phải chứa domain CloudFront
  (ví dụ `https://d1234.cloudfront.net`), nếu không browser chặn CORS.
- API luôn cùng origin path: `/api/*`, `/health`, `/mcp*`, `/chat`
  đều đi qua Caddy trên cùng host API.

## 4. Chạy (dùng script tự động — khuyến nghị)

```bash
bash scripts/deploy.sh --check-only   # kiểm tra env + compose trước
sudo SITE_ADDRESS=calo.example.com bash scripts/deploy.sh --yes
# lần sau update code: bash scripts/deploy.sh --pull --yes
```

Script tự: validate secrets (chặn placeholder dev), `up -d --build`,
đợi `migrate` exit 0, đợi `backend`/`mcp-server` healthy, verify `/health`
qua caddy rồi in `ps`. Chi tiết cờ: `bash scripts/deploy.sh --help`.

Chạy tay (tương đương, khi cần debug từng bước):

```bash
docker compose -f docker-compose.prod.yaml up -d --build
docker compose -f docker-compose.prod.yaml ps
docker compose -f docker-compose.prod.yaml logs -f migrate   # expect "up" thành công rồi exit 0
docker compose -f docker-compose.prod.yaml logs -f backend caddy
```

Kiểm tra:

```bash
curl -s http://localhost/health              # qua Caddy -> backend (trên EC2)
curl -s http://localhost:8080/health || true  # backend không publish port -> phải fail từ ngoài, đúng ý đồ
docker compose -f docker-compose.prod.yaml exec postgresql pg_isready -U "$POSTGRES_USER"
```

Từ máy bạn:

```bash
curl -s https://<domain>/health
curl -s https://<domain>/mcp/ -o /dev/null -w "%{http_code}\n"  # MCP endpoint
```

## 5. Vận hành

- Update code: `git pull && docker compose -f docker-compose.prod.yaml up -d --build`
  (`migrate` tự chạy lại, idempotent).
- Backup DB + volumes: `bash scripts/backup.sh` (lưu vào `./backups/`,
  giữ 7 bản mới nhất mỗi volume; đổi qua `BACKUP_DIR=`/`BACKUP_KEEP=` khi
  cần). Lên lịch cron + copy `./backups` ra S3/EBS snapshot.
- Logs: `docker compose -f docker-compose.prod.yaml logs --tail=200 backend|mcp-server|caddy`
  (mỗi service đã giới hạn log `10m x 3 files` để khỏi đầy disk EC2).
- Restart: `docker compose -f docker-compose.prod.yaml restart backend`.

## 6. Sự cố thường gặp

| Triệu chứng | Nguyên nhân / sửa |
|---|---|
| `backend` unhealthy | `docker logs backend`; kiểm tra `backend/.env` sai pass DB, hoặc `migrate` chưa `service_completed_successfully` |
| `migrate` exit != 0 | sai `POSTGRES_USER/PASSWORD/DB`; sửa `backend/.env` rồi `up -d --build` |
| Caddy không có TLS | `SITE_ADDRESS` chưa phải domain trỏ đúng IP; port 80 phải mở để Let's Encrypt verify. IP-only (`:80`) thì chỉ có HTTP — cookie Secure sẽ không lưu, dùng domain + TLS |
| 401/CORS từ web | `ALLOWED_ORIGINS` phải chứa domain CloudFront (`https://d1234.cloudfront.net`), chính xác, không trailing slash; frontend S3 build với `VITE_API_URL=https://<domain-api>` |
| Cookie không lưu | prod dùng `Secure` cookie → bắt buộc HTTPS; IP-only HTTP sẽ mất session持久 — dùng domain + TLS |
| `/chat` 502 | thiếu `OPENCODE_API_KEY` trong `mcp-server/.env` |
