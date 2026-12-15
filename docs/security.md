# LVHub Security Operations

## Dependency Security & Weekly Updates
Run the following commands weekly, review `go.mod` / `go.sum` diffs, and ensure tests pass before committing:

```bash
go get -u ./...
go mod tidy
govulncheck ./...
go test ./... -count=1
```

## Secret Rotation
- `LVHUB_API_KEY` and `LVHUB_ADMIN_KEY`: Generate 32+ random bytes with `openssl rand -base64 32`.
- Never commit `.env` or backup passphrases (`/etc/lvhub/backup-key`).
- In production (`APP_ENV=production`), `DATABASE_URL` must include `sslmode=require` or `sslmode=verify-full` and use the `lvhub_app` least-privilege PostgreSQL user.
