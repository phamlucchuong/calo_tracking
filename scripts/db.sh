#!/usr/bin/env bash
# DB migration + reset wrapper (replaces `make migrate-*`).
# Usage:
#   bash scripts/db.sh up|down|down-all|version|create [name]|reset [test|dev]
#
#   up        apply pending migrations (idempotent; also reloads seeds)
#   down      roll back one migration
#   version   print current schema version
#   create    scaffold a new up/down migration pair (asks for a name if omitted)
#
# Env:
#   DB_NAME   override target database (default: POSTGRES_DB from backend/.env)
#
# Uses the local `migrate` CLI when available, otherwise the pinned
# migrate/migrate docker image — no global install required.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
cd "${ROOT}"

MIGRATE_IMAGE="migrate/migrate:v4.18.2"
MIGRATIONS_DIR="${ROOT}/backend/migrations"

# Read a single KEY from a dotenv FILE without sourcing it (backend/.env and
# mcp-server/.env share key names like PORT, so never `source` them here).
dotenv_get() { # <file> <key>
  local file="$1" key="$2" line val
  line="$(grep -E "^[[:space:]]*(export[[:space:]]+)?${key}[[:space:]]*=" "${file}" 2>/dev/null | tail -n 1 || true)"
  [ -z "${line}" ] && return 0
  val="${line#*=}"
  val="${val#"${val%%[![:space:]]*}"}"
  val="${val%"${val##*[![:space:]]}"}"
  case "${val}" in
    \"*\") val="${val#\"}"; val="${val%\"}" ;;
    \'*\') val="${val#\'}"; val="${val%\'}" ;;
  esac
  printf '%s' "${val}"
}

[ -f "backend/.env" ] || { echo "[db] ERROR: backend/.env not found. Run 'npm run setup' first." >&2; exit 1; }

POSTGRES_USER="$(dotenv_get backend/.env POSTGRES_USER)"
POSTGRES_PASSWORD="$(dotenv_get backend/.env POSTGRES_PASSWORD)"
POSTGRES_DB="${DB_NAME:-$(dotenv_get backend/.env POSTGRES_DB)}"
POSTGRESQL_PORT="$(dotenv_get backend/.env POSTGRESQL_PORT)"

for k in POSTGRES_USER POSTGRES_PASSWORD POSTGRES_DB POSTGRESQL_PORT; do
  [ -n "${!k:-}" ] || { echo "[db] ERROR: ${k} is empty in backend/.env" >&2; exit 1; }
done

make_db_url() { # <dbname>
  printf 'postgres://%s:%s@localhost:%s/%s?sslmode=disable' \
    "${POSTGRES_USER}" "${POSTGRES_PASSWORD}" "${POSTGRESQL_PORT}" "$1"
}

DB_URL="$(make_db_url "$POSTGRES_DB")"

# Resolve the migrate runner: native binary preferred, docker fallback.
# Docker on macOS can't reach host localhost, so rewrite the host part.
if command -v migrate >/dev/null 2>&1; then
  run_migrate() { migrate -path "${MIGRATIONS_DIR}" -database "${ACTIVE_DB_URL:-$DB_URL}" "$@"; }
else
  if [ "$(uname -s)" = "Darwin" ]; then
    run_migrate() {
      local url="${ACTIVE_DB_URL:-$DB_URL}"
      url="${url/localhost/host.docker.internal}"
      docker run --rm -v "${MIGRATIONS_DIR}:/migrations" \
        "${MIGRATE_IMAGE}" -path /migrations -database "${url}" "$@"
    }
  else
    run_migrate() {
      docker run --rm --network host -v "${MIGRATIONS_DIR}:/migrations" \
        "${MIGRATE_IMAGE}" -path /migrations -database "${ACTIVE_DB_URL:-$DB_URL}" "$@"
    }
  fi
fi

cmd="${1:-up}"
case "${cmd}" in
  up)      echo "[db] migrating ${POSTGRES_DB} up..."; run_migrate up ;;
  down)    echo "[db] rolling back ${POSTGRES_DB} by 1..."; run_migrate down 1 ;;
  down-all) echo "[db] rolling back ALL migrations on ${POSTGRES_DB}..."; run_migrate down -all ;;
  version) run_migrate version ;;
  reset)
    # Clear + re-migrate + reseed. Defaults to the dedicated TEST database
    # (same convention as axgroup-ai-ad-system: never wipe dev by accident).
    # Pass `dev` explicitly to reset the dev database (asks to confirm on TTY).
    TEST_DB="${TEST_DB_NAME:-calo_tracking_test}"
    scope="${2:-test}"
    case "${scope}" in
      test) TARGET="${TEST_DB}" ;;
      dev)  TARGET="$(dotenv_get backend/.env POSTGRES_DB)" ;;
      *) echo "[db] ERROR: unknown reset scope '${scope}' (want test|dev)" >&2; exit 2 ;;
    esac
    if [ "${scope}" = "dev" ] && [ -t 0 ]; then
      printf '[db] WIPE the dev database %s (down -all + up)? [y/N] ' "${TARGET}" >&2
      read -r reply
      case "${reply}" in
        [yY]|[yY][eE][sS]) ;;
        *) echo "[db] aborted"; exit 0 ;;
      esac
    fi
    echo "[db] ensuring infrastructure is up..."
    docker compose -f docker-compose.yaml up -d postgresql redis >/dev/null
    echo "[db] waiting for postgres..."
    for i in $(seq 1 30); do
      if docker compose -f docker-compose.yaml exec -T postgresql \
          pg_isready -U "${POSTGRES_USER}" -d postgres >/dev/null 2>&1; then
        echo "[db] postgres is ready"
        break
      fi
      if [ "${i}" -eq 30 ]; then
        echo "[db] ERROR: postgres did not become ready" >&2
        docker compose -f docker-compose.yaml ps >&2
        exit 1
      fi
      sleep 1
    done
    if [ "$(docker compose -f docker-compose.yaml exec -T postgresql \
        psql -U "${POSTGRES_USER}" -d postgres -tAc \
        "SELECT 1 FROM pg_database WHERE datname='${TARGET}'")" != "1" ]; then
      echo "[db] creating database ${TARGET}..."
      docker compose -f docker-compose.yaml exec -T postgresql \
        psql -U "${POSTGRES_USER}" -d postgres -c "CREATE DATABASE \"${TARGET}\"" >/dev/null
    else
      echo "[db] database ${TARGET} exists"
    fi
    echo "[db] clearing ${TARGET} (down -all)..."
    ACTIVE_DB_URL="$(make_db_url "${TARGET}")" run_migrate down -all || true
    echo "[db] re-migrating + reseeding ${TARGET} (up)..."
    ACTIVE_DB_URL="$(make_db_url "${TARGET}")" run_migrate up
    echo "[db] OK: ${TARGET} is clean, migrated and reseeded"
    ;;
  create)
    name="${2:-}"
    if [ -z "${name}" ]; then
      read -r -p "Enter migration name (snake_case): " name
    fi
    [ -n "${name}" ] || { echo "[db] ERROR: migration name is empty" >&2; exit 1; }
    echo "[db] creating migration ${name}..."
    if command -v migrate >/dev/null 2>&1; then
      migrate create -ext sql -dir "${MIGRATIONS_DIR}" -seq "${name}"
    elif [ "$(uname -s)" = "Darwin" ]; then
      docker run --rm -v "${MIGRATIONS_DIR}:/migrations" "${MIGRATE_IMAGE}" \
        create -ext sql -dir /migrations -seq "${name}"
    else
      docker run --rm --network host -v "${MIGRATIONS_DIR}:/migrations" "${MIGRATE_IMAGE}" \
        create -ext sql -dir /migrations -seq "${name}"
    fi
    ;;
  *) echo "[db] ERROR: unknown command '${cmd}' (want up|down|down-all|version|reset|create)" >&2; exit 2 ;;
esac
