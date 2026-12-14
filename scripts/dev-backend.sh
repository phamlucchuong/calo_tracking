#!/usr/bin/env bash
# Chạy backend ở chế độ hot-reload (Air): sửa .go/.env là tự build + restart.
# Air được cài cục bộ vào backend/bin (gitignored) để không phụ thuộc máy dev.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

cd "${ROOT}/backend"

AIR_BIN="./bin/air"
if [ ! -x "${AIR_BIN}" ]; then
  echo "[dev:backend] chưa có air, đang cài vào backend/bin..."
  GOBIN="${PWD}/bin" go install github.com/air-verse/air@v1.67.5
fi

exec "${AIR_BIN}" -c .air.toml
