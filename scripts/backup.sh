#!/usr/bin/env bash
# Backup prod docker volumes (Postgres data, Redis appendonly, Caddy data/TLS)
# into ./backups/*.tgz. Run on the EC2 host, e.g. daily via cron:
#   0 2 * * * /opt/calo_tracking/scripts/backup.sh >> /var/log/calo-backup.log 2>&1
#
# Restore (example, Postgres): stop the stack first, then:
#   docker run --rm -v <project>_postgresql_data:/data -v $PWD/backups:/bak \
#     alpine sh -c 'rm -rf /data/* && tar xzf /bak/postgresql_data-<stamp>.tgz -C /data'
# then bring the stack back up (migrate is idempotent, backend replays).
#
# Env: BACKUP_DIR (default ./backups), BACKUP_KEEP (default 7 per volume).

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
cd "${ROOT}"

BACKUP_DIR="${BACKUP_DIR:-${ROOT}/backups}"
BACKUP_KEEP="${BACKUP_KEEP:-7}"
STAMP="$(date +%F-%H%M%S)"

mkdir -p "${BACKUP_DIR}"

backed_up=0
for suffix in postgresql_data redis_data caddy_data caddy_config; do
  vol="$(docker volume ls --format '{{.Name}}' 2>/dev/null | grep -E "_${suffix}$" | head -n 1 || true)"
  if [ -z "${vol}" ]; then
    echo "[backup] SKIP: no volume ending with _${suffix} (stack may not be up yet)"
    continue
  fi
  out="${BACKUP_DIR}/${suffix}-${STAMP}.tgz"
  echo "[backup] dumping ${vol} -> ${out}"
  docker run --rm -v "${vol}:/data:ro" -v "${BACKUP_DIR}:/bak" alpine \
    tar czf "/bak/$(basename "${out}")" -C /data .
  backed_up=$((backed_up + 1))
  # Retention: keep the newest $BACKUP_KEEP archives per volume.
  ls -t "${BACKUP_DIR}"/"${suffix}"-*.tgz 2>/dev/null | tail -n +"$((BACKUP_KEEP + 1))" | xargs -r rm -f
done

if [ "${backed_up}" -eq 0 ]; then
  echo "[backup] ERROR: nothing was backed up (is the prod stack running?)" >&2
  exit 1
fi
echo "[backup] OK: ${backed_up} volume(s) saved to ${BACKUP_DIR} (keep=${BACKUP_KEEP})"
