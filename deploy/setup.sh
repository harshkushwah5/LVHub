#!/usr/bin/env bash
set -euo pipefail

APP_USER="lvhub"
APP_DIR="/opt/lvhub"
REPO_URL="${LVHUB_REPO_URL:-https://github.com/harshkushwah5/LVHub.git}"

echo "=== LVHub Production Setup (Idempotent) ==="

if ! id -u "${APP_USER}" >/dev/null 2>&1; then
  sudo useradd --system --create-home --shell /bin/bash "${APP_USER}"
fi

if [ ! -d "${APP_DIR}/.git" ]; then
  sudo mkdir -p "${APP_DIR}"
  sudo chown -R "${APP_USER}:${APP_USER}" "${APP_DIR}"
  sudo -u "${APP_USER}" git clone "${REPO_URL}" "${APP_DIR}"
else
  sudo -u "${APP_USER}" git -C "${APP_DIR}" fetch --all --prune
fi

if [ ! -d "${APP_DIR}/.venv" ]; then
  sudo -u "${APP_USER}" python3 -m venv "${APP_DIR}/.venv"
fi

sudo -u "${APP_USER}" "${APP_DIR}/.venv/bin/pip" install --upgrade pip
sudo -u "${APP_USER}" "${APP_DIR}/.venv/bin/pip" install -r "${APP_DIR}/requirements.txt"

sudo -u "${APP_USER}" mkdir -p \
  "${APP_DIR}/data/raw/market" \
  "${APP_DIR}/data/raw/news" \
  "${APP_DIR}/data/processed/reports" \
  "${APP_DIR}/data/processed/trends" \
  "${APP_DIR}/data/processed/sentiment" \
  "${APP_DIR}/data/processed/backtests" \
  "${APP_DIR}/data/processed/briefs" \
  "${APP_DIR}/data/processed/gate" \
  "${APP_DIR}/data/feedback" \
  "${APP_DIR}/data/metrics" \
  "${APP_DIR}/logs"

if [ ! -f "${APP_DIR}/.env" ]; then
  sudo -u "${APP_USER}" cp "${APP_DIR}/.env.example" "${APP_DIR}/.env"
  echo "Created ${APP_DIR}/.env from .env.example — please populate API keys before live runs."
fi

sudo cp "${APP_DIR}/deploy/lvhub.service" /etc/systemd/system/lvhub.service
sudo systemctl daemon-reload
sudo systemctl enable lvhub
sudo systemctl restart lvhub
sudo systemctl status lvhub --no-pager
