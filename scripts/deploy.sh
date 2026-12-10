#!/usr/bin/env bash
# Automated prod deploy for a single EC2 instance (Docker Compose).
# Usage:
#   bash scripts/deploy.sh [--pull] [--ref <branch|tag>] [--no-build]
#                           [--site-address <domain>] [--yes] [--check-only]
#   bash scripts/deploy.sh --help
#
# What it does:
#   1. Preflight: docker + compose plugin, required files.
#   2. Validates backend/.env and mcp-server/.env (fails on placeholder/dev secrets).
#   3. (optional) git pull to update code.
#   4. docker compose -f docker-compose.prod.yaml up -d (--build by default).
#   5. Waits for migrate to exit 0, then backend/mcp-server healthy.
#   6. Verifies /health through the caddy container + prints status.
#
# Scope: API plane only (postgres/redis/migrate/backend/mcp-server/caddy).
# The web frontend is hosted on S3 + CloudFront, outside this stack —
# see deploy/README.md.
#
# Must be run from anywhere inside the repo (resolves repo root itself).
# Env files are NEVER created or modified by this script — create them once
# on the server per deploy/README.md, then re-run this script to redeploy.

set -euo pipefail

COMPOSE_FILE="docker-compose.prod.yaml"
BUILD_ARGS="--build"
DO_PULL=0
REF=""
SITE_ADDRESS_OVERRIDE=""
ASSUME_YES=0
CHECK_ONLY=0

log_info() { printf '[deploy] %s\n' "$*"; }
log_ok() { printf '[deploy] OK: %s\n' "$*"; }
log_warn() { printf '[deploy] WARN: %s\n' "$*" >&2; }
log_error() { printf '[deploy] ERROR: %s\n' "$*" >&2; }

usage() {
  sed -n '2,16p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

# --- parse args ---------------------------------------------------------------
while [ $# -gt 0 ]; do
  case "$1" in
    --pull) DO_PULL=1; shift ;;
    --ref) REF="${2:?--ref needs a value}"; shift 2 ;;
    --no-build) BUILD_ARGS=""; shift ;;
    --site-address) SITE_ADDRESS_OVERRIDE="${2:?--site-address needs a value}"; shift 2 ;;
    --yes|-y) ASSUME_YES=1; shift ;;
    --check-only) CHECK_ONLY=1; shift ;;
    --help|-h) usage; exit 0 ;;
    *) log_error "unknown flag: $1 (see --help)"; exit 2 ;;
  esac
done

# --- resolve repo root ----------------------------------------------------------
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
cd "${ROOT}"

COMPOSE=(docker compose -f "${COMPOSE_FILE}")

# --- preflight ------------------------------------------------------------------
command -v docker >/dev/null 2>&1 || { log_error "docker not found. Install docker.io + docker-compose-plugin (see deploy/README.md)."; exit 1; }
docker compose version >/dev/null 2>&1 || { log_error "'docker compose' plugin not found. Install docker-compose-plugin."; exit 1; }

[ -f "${COMPOSE_FILE}" ] || { log_error "${COMPOSE_FILE} not found (run from the repo)."; exit 1; }
[ -f "deploy/Caddyfile" ] || { log_error "deploy/Caddyfile not found."; exit 1; }
[ -f "deploy/migrate.sh" ] || { log_error "deploy/migrate.sh not found."; exit 1; }

# --- env validation --------------------------------------------------------------
require_env_file() {
  local f="$1" example="$2"
  if [ ! -f "${f}" ]; then
    log_error "${f} not found. Create it first:"
    log_error "  cp ${example} ${f} && nano ${f}   # see deploy/README.md"
    exit 1
  fi
}

# Read a single KEY from a dotenv FILE without sourcing it.
# Why not `source`: backend/.env and mcp-server/.env share key names
# (PORT, OPENCODE_*) with different values — sourcing both into this shell
# would let one file silently overwrite the other's values.
dotenv_get() { # <file> <key>
  local file="$1" key="$2" line val
  line="$(grep -E "^[[:space:]]*(export[[:space:]]+)?${key}[[:space:]]*=" "${file}" 2>/dev/null | tail -n 1 || true)"
  [ -z "${line}" ] && return 0
  val="${line#*=}"
  # trim leading/trailing whitespace
  val="${val#"${val%%[![:space:]]*}"}"
  val="${val%"${val##*[![:space:]]}"}"
  # strip matching surrounding quotes
  case "${val}" in
    \"*\") val="${val#\"}"; val="${val%\"}" ;;
    \'*\') val="${val#\'}"; val="${val%\'}" ;;
  esac
  printf '%s' "${val}"
}

require_env_file "backend/.env" "backend/.env.example"
require_env_file "mcp-server/.env" "mcp-server/.env.example"

POSTGRES_USER="$(dotenv_get backend/.env POSTGRES_USER)"
POSTGRES_PASSWORD="$(dotenv_get backend/.env POSTGRES_PASSWORD)"
POSTGRES_DB="$(dotenv_get backend/.env POSTGRES_DB)"
JWT_ACCESS_SECRET="$(dotenv_get backend/.env JWT_ACCESS_SECRET)"
JWT_REFRESH_SECRET="$(dotenv_get backend/.env JWT_REFRESH_SECRET)"
ENVIRONMENT="$(dotenv_get backend/.env ENVIRONMENT)"
ALLOWED_ORIGINS="$(dotenv_get backend/.env ALLOWED_ORIGINS)"
TELEGRAM_ENABLED="$(dotenv_get backend/.env TELEGRAM_ENABLED)"
TELEGRAM_WEBHOOK_URL="$(dotenv_get backend/.env TELEGRAM_WEBHOOK_URL)"
TELEGRAM_WEBHOOK_SECRET="$(dotenv_get backend/.env TELEGRAM_WEBHOOK_SECRET)"

MCP_BACKEND_URL="$(dotenv_get mcp-server/.env BACKEND_URL)"
MCP_OPENCODE_API_KEY="$(dotenv_get mcp-server/.env OPENCODE_API_KEY)"

fail=0
check_secret() { # <label> <value> <placeholder> <minlen>
  local label="$1" val="$2" placeholder="$3" minlen="$4"
  if [ -z "${val}" ]; then
    log_error "${label} is empty in backend/.env"; fail=1
  elif [ "${val}" = "${placeholder}" ]; then
    log_error "${label} still has the placeholder value '${placeholder}' — generate a real one (openssl rand -hex 32)"; fail=1
  elif [ "${#val}" -lt "${minlen}" ]; then
    log_error "${label} is too short (${#val} chars, want >= ${minlen})"; fail=1
  fi
}

for k in POSTGRES_USER POSTGRES_PASSWORD POSTGRES_DB; do
  val="$(dotenv_get backend/.env "${k}")"
  [ -n "${val}" ] || { log_error "$k is empty in backend/.env"; fail=1; }
done
[ "${POSTGRES_PASSWORD:-}" = "password" ] && { log_error "POSTGRES_PASSWORD still uses the dev placeholder 'password'"; fail=1; }
_pw="${POSTGRES_PASSWORD:-}"
[ "${#_pw}" -ge 12 ] || { log_error "POSTGRES_PASSWORD too short (want >= 12 chars)"; fail=1; }

check_secret JWT_ACCESS_SECRET "${JWT_ACCESS_SECRET:-}" "your_jwt_access_secret" 32
check_secret JWT_REFRESH_SECRET "${JWT_REFRESH_SECRET:-}" "your_jwt_refresh_secret" 32
if [ -n "${JWT_ACCESS_SECRET:-}" ] && [ "${JWT_ACCESS_SECRET}" = "${JWT_REFRESH_SECRET:-}" ]; then
  log_error "JWT_ACCESS_SECRET and JWT_REFRESH_SECRET must differ"; fail=1
fi

if [ "${ENVIRONMENT:-}" != "production" ]; then
  log_error "ENVIRONMENT=${ENVIRONMENT:-<unset>} in backend/.env, want 'production' (prod uses Secure cookies + Strict SameSite)"
  fail=1
fi

case "${ALLOWED_ORIGINS:-}" in
  *localhost*) log_warn "ALLOWED_ORIGINS contains localhost (${ALLOWED_ORIGINS}) — the S3/CloudFront frontend will be blocked by CORS. Set it to https://<cloudfront-domain> (comma-separated if more than one)." ;;
  "") log_error "ALLOWED_ORIGINS is empty in backend/.env (want https://<cloudfront-domain>)"; fail=1 ;;
  *) log_info "ALLOWED_ORIGINS=${ALLOWED_ORIGINS} (must include the CloudFront domain)" ;;
esac

if [ "${TELEGRAM_ENABLED:-false}" = "true" ]; then
  case "${TELEGRAM_WEBHOOK_URL:-}" in
    https://*) ;;
    *) log_error "TELEGRAM_ENABLED=true but TELEGRAM_WEBHOOK_URL is not an https:// URL (bot uses webhook-only, no polling)"; fail=1 ;;
  esac
  _tg="${TELEGRAM_WEBHOOK_SECRET:-}"
  [ "${#_tg}" -ge 32 ] || { log_error "TELEGRAM_WEBHOOK_SECRET too short (want >= 32 chars, openssl rand -hex 32)"; fail=1; }
fi

if [ "${MCP_BACKEND_URL:-}" != "http://backend:8080" ]; then
  log_warn "BACKEND_URL=${MCP_BACKEND_URL:-<unset>} in mcp-server/.env — inside compose it must be http://backend:8080."
fi
[ -n "${MCP_OPENCODE_API_KEY:-}" ] || log_warn "OPENCODE_API_KEY is empty in mcp-server/.env — /mcp works but POST /chat will return 502."

if [ "${fail}" -ne 0 ]; then
  log_error "env validation failed. Fix backend/.env per deploy/README.md, then re-run."
  exit 1
fi
log_ok "env files validated"

# SITE_ADDRESS controls Caddy: domain -> auto HTTPS, :80 -> plain HTTP.
# Precedence: --site-address flag > shell env > root .env > default :80.
# (Compose also reads the root .env for interpolation, so keep all three in sync.)
if [ -z "${SITE_ADDRESS_OVERRIDE}" ] && [ -z "${SITE_ADDRESS:-}" ] && [ -f ".env" ]; then
  SITE_ADDRESS="$(dotenv_get .env SITE_ADDRESS)"
fi
if [ -n "${SITE_ADDRESS_OVERRIDE}" ]; then
  SITE_ADDRESS="${SITE_ADDRESS_OVERRIDE}"
fi
SITE_ADDRESS="${SITE_ADDRESS:-:80}"
export SITE_ADDRESS
if [ "${SITE_ADDRESS}" = ":80" ]; then
  log_warn "SITE_ADDRESS is :80 — Caddy serves plain HTTP. Secure cookies need HTTPS, so prefer a domain."
else
  log_info "SITE_ADDRESS=${SITE_ADDRESS} (Caddy will obtain TLS)"
fi

"${COMPOSE[@]}" config >/dev/null || { log_error "compose config validation failed"; exit 1; }
log_ok "compose config valid"

if [ "${CHECK_ONLY}" -eq 1 ]; then
  log_ok "check-only passed, nothing was started"
  exit 0
fi

# --- optional code update ---------------------------------------------------------
if [ "${DO_PULL}" -eq 1 ] || [ -n "${REF}" ]; then
  git rev-parse --is-inside-work-tree >/dev/null 2>&1 || { log_error "not a git repo, cannot pull"; exit 1; }
  if ! git diff --quiet || [ -n "$(git status --porcelain)" ]; then
    log_error "working tree is dirty — commit or stash before pulling"
    exit 1
  fi
  if [ -n "${REF}" ]; then
    log_info "checking out ${REF}"
    git fetch origin && git checkout "${REF}" && git pull --ff-only
  else
    log_info "git pull --ff-only"
    git pull --ff-only
  fi
fi

# --- confirm -----------------------------------------------------------------------
if [ "${ASSUME_YES}" -ne 1 ] && [ -t 0 ]; then
  printf 'Deploy API stack (postgres/redis/migrate/backend/mcp-server/caddy)%s? [y/N] ' \
    "${BUILD_ARGS:+ with rebuild}" >&2
  read -r reply
  case "${reply}" in
    [yY]|[yY][eE][sS]) ;;
    *) log_info "aborted"; exit 0 ;;
  esac
fi

# --- deploy --------------------------------------------------------------------------
log_info "starting stack: ${COMPOSE_FILE}"
# shellcheck disable=SC2086
"${COMPOSE[@]}" up -d ${BUILD_ARGS}

wait_container_exit() { # <name> <timeout_secs>
  local name="$1" timeout="$2" waited=0 status=""
  while [ "${waited}" -lt "${timeout}" ]; do
    status="$(docker inspect -f '{{.State.Status}}' "${name}" 2>/dev/null || echo missing)"
    [ "${status}" = "exited" ] && return 0
    sleep 5; waited=$((waited + 5))
  done
  return 1
}

wait_healthy() { # <name> <timeout_secs>
  local name="$1" timeout="$2" waited=0 status=""
  while [ "${waited}" -lt "${timeout}" ]; do
    status="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "${name}" 2>/dev/null || echo missing)"
    [ "${status}" = "healthy" ] && return 0
    [ "${status}" = "unhealthy" ] && { log_error "${name} is unhealthy"; return 1; }
    sleep 5; waited=$((waited + 5))
  done
  log_error "timed out waiting for ${name} (last: ${status})"
  return 1
}

log_info "waiting for migrate to complete..."
if ! wait_container_exit migrate 300; then
  log_error "migrate did not finish in 300s"
  "${COMPOSE[@]}" logs --tail=100 migrate || true
  exit 1
fi
code="$(docker inspect -f '{{.State.ExitCode}}' migrate)"
if [ "${code}" != "0" ]; then
  log_error "migrate exited with code ${code}"
  "${COMPOSE[@]}" logs --tail=100 migrate || true
  exit 1
fi
log_ok "migrations applied"

log_info "waiting for backend + mcp-server to become healthy..."
wait_healthy backend 300 || { "${COMPOSE[@]}" logs --tail=100 backend || true; exit 1; }
wait_healthy mcp-server 300 || { "${COMPOSE[@]}" logs --tail=100 mcp-server || true; exit 1; }
log_ok "containers healthy"

# Verify through caddy (works regardless of SITE_ADDRESS, no host ports needed).
log_info "verifying /health via caddy..."
if ! "${COMPOSE[@]}" exec -T caddy wget -qO- http://backend:8080/health 2>&1 | grep -q '"status"'; then
  log_error "backend /health check failed"
  "${COMPOSE[@]}" logs --tail=100 backend caddy || true
  exit 1
fi
if ! "${COMPOSE[@]}" exec -T caddy wget -qO- http://mcp-server:8001/health 2>&1 | grep -q '"status"'; then
  log_error "mcp-server /health check failed"
  "${COMPOSE[@]}" logs --tail=100 mcp-server caddy || true
  exit 1
fi
log_ok "health checks passed"

if [ "${SITE_ADDRESS}" != ":80" ] && command -v curl >/dev/null 2>&1; then
  log_info "public check (best-effort, TLS may still be issuing)..."
  curl -sSfL --max-time 20 "https://${SITE_ADDRESS}/health" >/dev/null \
    && log_ok "public https://${SITE_ADDRESS}/health reachable" \
    || log_warn "public check failed — DNS/TLS may still be propagating; see deploy/README.md"
fi

"${COMPOSE[@]}" ps
log_ok "deploy complete"
if [ "${SITE_ADDRESS}" != ":80" ]; then
  log_info "api: https://${SITE_ADDRESS}/health  |  mcp: https://${SITE_ADDRESS}/mcp"
else
  log_info "api: http://<ec2-ip>/health (set SITE_ADDRESS for TLS)"
fi
log_info "frontend (S3/CloudFront): set VITE_API_URL to this host and add the CloudFront domain to ALLOWED_ORIGINS"
log_info "logs: docker compose -f ${COMPOSE_FILE} logs -f backend mcp-server caddy"
