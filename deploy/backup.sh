#!/bin/bash
set -euo pipefail

TIMESTAMP=$(date +%Y%m%d_%H%M%S)
BACKUP_FILE="/var/backups/lvhub/lvhub_${TIMESTAMP}.sql.gz.gpg"
mkdir -p "$(dirname "$BACKUP_FILE")"

pg_dump "$DATABASE_URL" \
  | gzip -9 \
  | gpg --symmetric --cipher-algo AES256 --batch --passphrase-file /etc/lvhub/backup-key \
  > "$BACKUP_FILE"

# Retention: keep last 14 days
find /var/backups/lvhub -name "lvhub_*.sql.gz.gpg" -mtime +14 -delete

# Optional: upload to Oracle Object Storage or S3
# oci os object put --bucket-name lvhub-backups --file "$BACKUP_FILE"
