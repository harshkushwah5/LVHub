#!/bin/bash
set -euo pipefail

TIMESTAMP=$(date +%Y%m%d_%H%M%S)
BACKUP_FILE="/tmp/lvhub_${TIMESTAMP}.sql.gz.gpg"

pg_dump "$DATABASE_URL" \
  | gzip -9 \
  | gpg --symmetric --cipher-algo AES256 --batch --passphrase-file /etc/lvhub/backup-key \
  > "$BACKUP_FILE"

rclone copy "$BACKUP_FILE" r2:lvhub-backups/

rm -f "$BACKUP_FILE"

# Prune R2 > 30 days
rclone delete r2:lvhub-backups/ --min-age 30d
