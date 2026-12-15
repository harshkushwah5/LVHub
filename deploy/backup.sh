#!/usr/bin/env bash
set -euo pipefail

# Cron example: 0 2 * * * /opt/lvhub/deploy/backup.sh
APP_DIR="${LVHUB_APP_DIR:-/opt/lvhub}"
DATA_DIR="${APP_DIR}/data"
BACKUP_DIR="${APP_DIR}/backups"
LOG_FILE="${APP_DIR}/logs/backup.log"
STAMP="$(date -u +%Y-%m-%d_%H%M%S)"
ARCHIVE="${BACKUP_DIR}/lvhub_data_${STAMP}.tar.gz"

mkdir -p "${BACKUP_DIR}" "$(dirname "${LOG_FILE}")"

tar -czf "${ARCHIVE}" -C "${APP_DIR}" data

SIZE_BYTES="$(wc -c < "${ARCHIVE}")"
echo "[$(date -u +%Y-%m-%dT%H:%M:%SZ)] Backup created: ${ARCHIVE} (${SIZE_BYTES} bytes)" | tee -a "${LOG_FILE}"

# Keep only the 7 most recent daily backups
ls -1t "${BACKUP_DIR}"/lvhub_data_*.tar.gz 2>/dev/null | tail -n +8 | xargs -r rm -f
