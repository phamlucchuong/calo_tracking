#!/usr/bin/env bash
# Full test run with automatic DB reset (augue convention: tests run
# against a DEDICATED test database, never the dev DB — wiping is
# destructive by design).
#
# Flow:
#   1. reset calo_tracking_test (down -all = clear, up = migrate + reseed)
#   2. backend unit tests  (go test ./...)
#   3. mcp-server tests    (pytest)
#   4. frontend check      (pnpm lint)
#
# Usage: bash scripts/test.sh [--skip-backend] [--skip-mcp] [--skip-frontend]

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
cd "${ROOT}"

SKIP_BE=0; SKIP_MCP=0; SKIP_FE=0
for arg in "$@"; do
  case "${arg}" in
    --skip-backend) SKIP_BE=1 ;;
    --skip-mcp) SKIP_MCP=1 ;;
    --skip-frontend) SKIP_FE=1 ;;
    *) echo "[test] ERROR: unknown flag '${arg}'" >&2; exit 2 ;;
  esac
done

echo "[test] === 1/4 resetting test database (clear + migrate + reseed) ==="
bash scripts/db.sh reset test

if [ "${SKIP_BE}" -eq 0 ]; then
  echo "[test] === 2/4 backend (go test) ==="
  cd backend && go test ./... -count=1
  cd "${ROOT}"
else
  echo "[test] === 2/4 backend SKIPPED ==="
fi

if [ "${SKIP_MCP}" -eq 0 ]; then
  echo "[test] === 3/4 mcp-server (pytest) ==="
  [ -x mcp-server/.venv/bin/python ] || { echo "[test] ERROR: mcp-server/.venv not found. Run 'npm run setup' first." >&2; exit 1; }
  cd mcp-server && .venv/bin/python -m pytest -q
  cd "${ROOT}"
else
  echo "[test] === 3/4 mcp-server SKIPPED ==="
fi

if [ "${SKIP_FE}" -eq 0 ]; then
  echo "[test] === 4/4 frontend (lint) ==="
  cd frontend && pnpm lint
  cd "${ROOT}"
else
  echo "[test] === 4/4 frontend SKIPPED ==="
fi

echo "[test] ALL GREEN"
