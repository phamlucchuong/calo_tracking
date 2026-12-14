#!/usr/bin/env bash
# Calo Tracking local dev environment setup (run once after cloning).
# Mirrors the structure of the reference project's scripts/setup-local.sh:
# numbered steps, env templates, deps, docker DB, then migrations.
# Usage: bash scripts/setup-local.sh   (or: npm run setup)

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

echo "=== Calo Tracking local setup ==="
echo "Project root: $PROJECT_ROOT"
echo ""

cd "$PROJECT_ROOT"

# -------------------------
# 1. Environment files
# -------------------------
echo "--- 1/6 Preparing env files ---"

if [ ! -f backend/.env ]; then
  cp backend/.env.example backend/.env
  echo "  created backend/.env (from .env.example)"
else
  echo "  backend/.env already exists (skip)"
fi

if [ ! -f frontend/.env ]; then
  cp frontend/.env.example frontend/.env
  echo "  created frontend/.env (from .env.example)"
else
  echo "  frontend/.env already exists (skip)"
fi

if [ ! -f mcp-server/.env ]; then
  if [ -f mcp-server/.env.example ]; then
    cp mcp-server/.env.example mcp-server/.env
    echo "  created mcp-server/.env (from .env.example)"
  fi
else
  echo "  mcp-server/.env already exists (skip)"
fi

# -------------------------
# 2. Go dependencies
# -------------------------
echo ""
echo "--- 2/6 Installing Go dependencies ---"

command -v go >/dev/null 2>&1 || { echo "  [ERROR] Go not found. Install from https://go.dev/dl/"; exit 1; }
cd backend
go mod download
cd "$PROJECT_ROOT"
echo "  Go modules downloaded"

# Hot-reload runner cho backend (Air cài cục bộ vào backend/bin).
if [ ! -x backend/bin/air ]; then
  echo "  installing air (Go hot reload) into backend/bin..."
  GOBIN="$PROJECT_ROOT/backend/bin" go install github.com/air-verse/air@v1.67.5
else
  echo "  air already installed (backend/bin/air)"
fi

# -------------------------
# 3. Node dependencies (root orchestration + frontend)
# -------------------------
echo ""
echo "--- 3/6 Installing Node dependencies ---"

command -v npm >/dev/null 2>&1 || { echo "  [ERROR] npm not found. Install Node.js 20+ from https://nodejs.org"; exit 1; }
npm install --silent
echo "  root npm packages installed (npm-run-all etc.)"

command -v pnpm >/dev/null 2>&1 || { echo "  [ERROR] pnpm not found. Run: npm install -g pnpm"; exit 1; }
cd frontend
pnpm install --silent
cd "$PROJECT_ROOT"
echo "  frontend pnpm packages installed"

# -------------------------
# 4. MCP Python environment
# -------------------------
echo ""
echo "--- 4/6 Setting up mcp-server Python env ---"

if [ ! -x mcp-server/.venv/bin/python ]; then
  cd mcp-server
  python3 -m venv .venv
  .venv/bin/pip install -q -e ".[dev]"
  cd "$PROJECT_ROOT"
  echo "  mcp-server/.venv created"
else
  echo "  mcp-server/.venv already exists (skip)"
fi

# -------------------------
# 5. Docker infrastructure
# -------------------------
echo ""
echo "--- 5/6 Starting PostgreSQL + Redis containers ---"

docker compose -f docker-compose.yaml up -d
echo "  containers started"

# shellcheck disable=SC1091
POSTGRES_USER="$(grep -E '^[[:space:]]*POSTGRES_USER=' backend/.env | tail -n 1 | cut -d= -f2-)"
POSTGRES_DB="$(grep -E '^[[:space:]]*POSTGRES_DB=' backend/.env | tail -n 1 | cut -d= -f2-)"
POSTGRES_USER="${POSTGRES_USER:-user}"
POSTGRES_DB="${POSTGRES_DB:-calo_tracking}"

echo "  waiting for DB connection..."
for i in $(seq 1 30); do
  if docker compose -f docker-compose.yaml exec -T postgresql \
      pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB" > /dev/null 2>&1; then
    echo "  DB connection OK"
    break
  fi
  if [ "$i" -eq 30 ]; then
    echo "  [ERROR] DB connection timed out. Check 'docker compose -f docker-compose.yaml ps'."
    exit 1
  fi
  sleep 1
done

# -------------------------
# 6. Migrations (+ seeds)
# -------------------------
echo ""
echo "--- 6/6 Running DB migrations ---"

bash scripts/db.sh up
echo "  migrations applied (seeds included)"

# -------------------------
# Done
# -------------------------
echo ""
echo "========================================="
echo "  Setup complete!"
echo "========================================="
echo ""
echo "Start everything:"
echo "  npm run dev"
echo ""
echo "Access:"
echo "  frontend: http://localhost:3000"
echo "  backend:  http://localhost:8080 (health: /health)"
echo "  mcp:      http://localhost:8001 (health: /health, chat: /chat)"
echo ""
echo "Useful:"
echo "  npm test            # reset test DB (clear+migrate+seed) + run all suites"
echo "  npm run db:reset    # reset test DB only"
echo "  npm run db:migrate  # migrate dev DB up"
