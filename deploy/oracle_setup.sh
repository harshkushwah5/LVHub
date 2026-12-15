#!/bin/bash
set -euo pipefail
# Oracle Cloud free-tier VM setup for LVHub (Go + PostgreSQL)

wget -q https://go.dev/dl/go1.21.13.linux-amd64.tar.gz -O /tmp/go.tgz
tar -C /usr/local -xzf /tmp/go.tgz
rm -f /tmp/go.tgz
echo 'export PATH=$PATH:/usr/local/go/bin' >> /etc/profile

mkdir -p /opt/lvhub
if ! id -u lvhub >/dev/null 2>&1; then
  useradd -r -s /bin/false lvhub
fi

chown -R lvhub:lvhub /opt/lvhub
cp deploy/systemd/lvhub.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable lvhub
systemctl start lvhub
