#!/usr/bin/env bash
set -euo pipefail

# Installer tengine-panel untuk Debian & Ubuntu (amd64 / arm64)
VERSION="${VERSION:-v1.0.0}"
REPO="agus-salim/tengine-panel"
ARCH="$(dpkg --print-architecture)"

case "$ARCH" in
  amd64) BIN_NAME="tengine-panel-linux-amd64" ;;
  arm64) BIN_NAME="tengine-panel-linux-arm64" ;;
  *) echo "Arsitektur tidak didukung: $ARCH"; exit 1 ;;
esac

echo "[1/4] Mengunduh $BIN_NAME ($VERSION)..."
curl -fsSL "https://github.com/$REPO/releases/download/$VERSION/$BIN_NAME" -o /usr/local/bin/tengine-panel
chmod +x /usr/local/bin/tengine-panel

echo "[2/4] Menyiapkan direktori konfigurasi dan data..."
mkdir -p /etc/tengine-panel /var/lib/tengine-panel /var/backups/tengine-panel /var/www

if [ ! -f /etc/tengine-panel/config.json ]; then
  cat <<'EOF' > /etc/tengine-panel/config.json
{
  "listen_addr": "0.0.0.0:8443",
  "data_dir": "/var/lib/tengine-panel",
  "db_path": "/var/lib/tengine-panel/panel.db",
  "web_root_base": "/var/www",
  "tengine_bin": "tengine",
  "tengine_sites_dir": "/etc/tengine/sites-available",
  "tengine_sites_enabled": "/etc/tengine/sites-enabled",
  "tengine_log_dir": "/var/log/tengine",
  "backup_dir": "/var/backups/tengine-panel",
  "file_manager_root": "/var/www",
  "certbot_bin": "certbot"
}
EOF
fi

echo "[3/4] Memasang service systemd..."
curl -fsSL "https://raw.githubusercontent.com/$REPO/main/deploy/tengine-panel.service" -o /etc/systemd/system/tengine-panel.service
systemctl daemon-reload
systemctl enable --now tengine-panel

echo "[4/4] Selesai!"
echo "Cek password admin awal dengan: journalctl -u tengine-panel -n 30 --no-pager"
echo "Akses panel di: http://<IP-SERVER>:8443"
