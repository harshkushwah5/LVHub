#!/bin/bash
set -euo pipefail

# Oracle Cloud / Ubuntu UFW firewall hardening
# Allow SSH (restrict to your static IP in production), HTTPS, and HTTP (for redirect)
# Block direct access to 8080 (Fiber) and 5432 (PostgreSQL)

ufw default deny incoming
ufw default allow outgoing
ufw allow 22/tcp
ufw allow 80/tcp
ufw allow 443/tcp
ufw deny 8080/tcp
ufw deny 5432/tcp
ufw --force enable

# Install and configure Fail2ban for SSH brute-force protection
apt-get update -y
apt-get install -y fail2ban

cat <<'EOF' > /etc/fail2ban/jail.local
[sshd]
enabled = true
port = ssh
filter = sshd
logpath = /var/log/auth.log
maxretry = 3
bantime = 3600
EOF

systemctl enable fail2ban
systemctl restart fail2ban
