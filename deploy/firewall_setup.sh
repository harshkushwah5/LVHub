#!/bin/bash
set -euo pipefail

# Cloudflare Tunnel deployment: all public ingress ports (22, 80, 443, 8080, 5432) are closed.
ufw --force reset
ufw default deny incoming
ufw default allow outgoing
# Optional: keep port 22 open from a single IP as emergency fallback
# ufw allow from <your-home-ip> to any port 22
ufw --force enable
ufw status verbose
