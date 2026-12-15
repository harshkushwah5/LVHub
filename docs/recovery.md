# LVHub Backup & Recovery Runbook

## 1. Restore from Encrypted Backup
Backups are stored in `/var/backups/lvhub/lvhub_<TIMESTAMP>.sql.gz.gpg` (AES256 encrypted, 14-day retention).

```bash
gpg --decrypt --batch --passphrase-file /etc/lvhub/backup-key \
  /var/backups/lvhub/lvhub_YYYYMMDD_HHMMSS.sql.gz.gpg \
  | gunzip \
  | psql "$DATABASE_URL"
```

## 2. Point-in-Time Recovery (PITR) with WAL Archiving
1. Enable `archive_mode = on` and `archive_command = 'cp %p /var/backups/lvhub/wal/%f'` in `postgresql.conf`.
2. Take a base backup with `pg_basebackup -D /var/backups/lvhub/base -Ft -z -P`.
3. To recover to a specific timestamp, restore the base backup, configure `restore_command = 'cp /var/backups/lvhub/wal/%f %p'` and `recovery_target_time = 'YYYY-MM-DD HH:MM:SS+00'`, and create `recovery.signal` before starting PostgreSQL.

## 3. Rotating the Backup Encryption Key
1. Generate a new passphrase: `openssl rand -base64 48 > /etc/lvhub/backup-key.new && chmod 600 /etc/lvhub/backup-key.new`.
2. Keep the old key in `/etc/lvhub/backup-key.old` until all 14-day backups encrypted with it expire.
3. Atomically replace `/etc/lvhub/backup-key` with `/etc/lvhub/backup-key.new` and run `/opt/lvhub/deploy/backup.sh` to verify.
