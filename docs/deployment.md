# LVHub Cloudflare Deployment Guide

LVHub runs behind **Cloudflare Tunnel**, **Cloudflare Access** (Zero Trust JWT auth), **Cloudflare WAF**, and **Cloudflare R2** encrypted backups.

## 1. Cloudflare Account & Domain Setup
1. Create a Cloudflare account and add your domain (`<your-domain>`).
2. Update your domain's nameservers to Cloudflare and wait for DNS activation.
3. Enable **Universal SSL** (Full / Strict).

## 2. Tunnel Setup
Run `deploy/cloudflared/setup.sh` on the Oracle Cloud VM:
```bash
bash deploy/cloudflared/setup.sh
```
Edit `deploy/cloudflared/config.yml` with your Tunnel UUID and domain, copy it to `/etc/cloudflared/config.yml`, route DNS (`lvhub.<your-domain>`, `metrics.lvhub.<your-domain>`, `ssh.lvhub.<your-domain>`), and start the `cloudflared` systemd service.

## 3. Cloudflare Access Applications
1. **Dashboard & API App** (`lvhub.<your-domain>`):
   - Create a Self-Hosted Access Application.
   - Policy: Allow only authorized operator emails (matching `LVHUB_ADMIN_EMAILS`).
   - Copy the **Team Domain** (`CF_ACCESS_TEAM_DOMAIN`) and **AUD Tag** (`CF_ACCESS_AUD`) into `/opt/lvhub/.env`.
2. **Metrics App** (`metrics.lvhub.<your-domain>`):
   - Create a separate Access Application with stricter service-token or admin-only policy.
3. **Service-to-Service (LVTrade Bridge)**:
   - Configure `LVHUB_SERVICE_API_KEY` (32+ random bytes via `openssl rand -base64 32`) for `POST /api/signals/incoming`, and optionally issue a Cloudflare Access Service Token if routed through the public hostname.

## 4. WAF Rules
- Enable **Cloudflare Managed Ruleset** in Security → WAF.
- Add a Rate Limiting rule at the edge (100 req/min per IP).
- Optionally add a country allow-list rule for your operating region.

## 5. R2 Bucket & rclone Setup (Encrypted Backups)
1. Create an R2 bucket named `lvhub-backups` and an R2 API token (Object Read & Write).
2. Configure `rclone` once on the VM:
```bash
rclone config
# -> new remote -> s3 -> Cloudflare -> access key id + secret
# -> endpoint: https://<account-id>.r2.cloudflarestorage.com
```
3. Verify `deploy/backup.sh` runs cleanly and schedule via `deploy/cron/lvhub-backup`.

## 6. Close All Public Ports
Only **after** verifying dashboard login, `/api/signals/incoming`, and SSH via `ssh.lvhub.<your-domain>`:
1. Run `sudo bash deploy/firewall_setup.sh` to enforce `ufw default deny incoming`.
2. Remove ingress rules for ports `22`, `80`, `443`, and `8080` in the Oracle Cloud VCN Security List.
   <!-- Screenshot placeholder: Oracle Cloud VCN Security List with public ingress rules removed -->
