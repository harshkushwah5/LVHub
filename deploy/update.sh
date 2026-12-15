#!/usr/bin/env bash
set -euo pipefail

APP_USER="lvhub"
APP_DIR="/opt/lvhub"

echo "=== LVHub Production Update ==="
sudo -u "${APP_USER}" git -C "${APP_DIR}" pull --ff-only origin main
sudo -u "${APP_USER}" "${APP_DIR}/.venv/bin/pip" install -r "${APP_DIR}/requirements.txt"

sudo systemctl restart lvhub
sleep 3

curl -fsS http://127.0.0.1:8000/api/health
echo ""
echo "Update complete and health check passed."
