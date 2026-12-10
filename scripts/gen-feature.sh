#!/usr/bin/env bash
# Scaffold a new calo domain feature (replaces `make gen-feature NAME=...`).
# Usage: bash scripts/gen-feature.sh <name>   (e.g. bash scripts/gen-feature.sh water)

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
cd "${ROOT}"

NAME="${1:-}"
if [ -z "${NAME}" ]; then
  read -r -p "Enter feature name (snake_case): " NAME
fi
[ -n "${NAME}" ] || { echo "[gen-feature] ERROR: feature name is empty" >&2; exit 1; }

DEST="backend/internal/features/${NAME}"
mkdir -p "${DEST}"
for file in dto.go model.go handler.go service.go repository.go repository_gorm.go; do
  if [ -f "${DEST}/${file}" ]; then
    echo "[gen-feature] SKIP ${DEST}/${file} (already exists)"
  else
    echo "package ${NAME}" > "${DEST}/${file}"
    echo "[gen-feature] created ${DEST}/${file}"
  fi
done
echo "[gen-feature] OK: package ${NAME} ready"
