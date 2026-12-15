#!/bin/bash
set -euo pipefail

# Install cloudflared
curl -L https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-amd64.deb -o /tmp/cloudflared.deb
sudo dpkg -i /tmp/cloudflared.deb
rm -f /tmp/cloudflared.deb

# Login (opens browser URL)
cloudflared tunnel login

# Create tunnel
cloudflared tunnel create lvhub-prod

echo ""
echo "Tunnel created. Now:"
echo "1. Copy the UUID + credentials path from output above into deploy/cloudflared/config.yml"
echo "2. sudo cp deploy/cloudflared/config.yml /etc/cloudflared/config.yml"
echo "3. Route DNS:"
echo "   cloudflared tunnel route dns lvhub-prod lvhub.<your-domain>"
echo "   cloudflared tunnel route dns lvhub-prod metrics.lvhub.<your-domain>"
echo "   cloudflared tunnel route dns lvhub-prod ssh.lvhub.<your-domain>"
echo "4. sudo cloudflared service install"
echo "5. sudo systemctl enable --now cloudflared"
