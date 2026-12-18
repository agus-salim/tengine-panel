#!/usr/bin/env bash
set -euo pipefail

# Installer lengkap tengine-panel + Tengine + PHP-FPM + PostgreSQL untuk Debian & Ubuntu
VERSION="${VERSION:-latest}"
REPO="agus-salim/tengine-panel"
ARCH="$(dpkg --print-architecture)"
export DEBIAN_FRONTEND=noninteractive

case "$ARCH" in
  amd64) BIN_NAME="tengine-panel-linux-amd64" ;;
  arm64) BIN_NAME="tengine-panel-linux-arm64" ;;
  *) echo "Arsitektur tidak didukung: $ARCH"; exit 1 ;;
esac

if [ "$VERSION" = "latest" ]; then
  DL_URL="https://github.com/$REPO/releases/latest/download/$BIN_NAME"
else
  DL_URL="https://github.com/$REPO/releases/download/$VERSION/$BIN_NAME"
fi

echo "[1/7] Memperbarui indeks paket & memasang dependensi dasar + Certbot..."
apt-get update
apt-get install -y curl tar build-essential libpcre2-dev zlib1g-dev libssl-dev ca-certificates certbot

echo "[2/7] Memasang Web Server Tengine..."
if ! command -v tengine >/dev/null 2>&1; then
  TENGINE_VER="3.1.0"
  cd /tmp
  rm -rf "tengine-${TENGINE_VER}" "tengine-${TENGINE_VER}.tar.gz"
  curl -fsSL "https://tengine.taobao.org/download/tengine-${TENGINE_VER}.tar.gz" -o "tengine-${TENGINE_VER}.tar.gz"
  tar -xzf "tengine-${TENGINE_VER}.tar.gz"
  cd "tengine-${TENGINE_VER}"

  ./configure \
    --prefix=/etc/tengine \
    --sbin-path=/usr/sbin/tengine \
    --conf-path=/etc/tengine/nginx.conf \
    --error-log-path=/var/log/tengine/error.log \
    --http-log-path=/var/log/tengine/access.log \
    --pid-path=/run/tengine.pid \
    --lock-path=/run/tengine.lock \
    --user=www-data \
    --group=www-data \
    --with-http_ssl_module \
    --with-http_v2_module \
    --with-http_realip_module \
    --with-http_gzip_static_module \
    --with-http_stub_status_module

  make -j"$(nproc)"
  make install
  cd /tmp
  rm -rf "tengine-${TENGINE_VER}" "tengine-${TENGINE_VER}.tar.gz"
fi

mkdir -p /etc/tengine/sites-available /etc/tengine/sites-enabled /etc/tengine/snippets /var/log/tengine /var/www

if [ ! -f /etc/tengine/snippets/fastcgi-php.conf ]; then
  cat <<'EOF' > /etc/tengine/snippets/fastcgi-php.conf
fastcgi_split_path_info ^(.+?\.php)(/.*)$;
try_files $fastcgi_script_name =404;
set $path_info $fastcgi_path_info;
fastcgi_param PATH_INFO $path_info;
fastcgi_index index.php;
include fastcgi_params;
EOF
fi

if ! grep -q "sites-enabled" /etc/tengine/nginx.conf; then
  sed -i '/http {/a \    include /etc/tengine/sites-enabled/*.conf;' /etc/tengine/nginx.conf
fi

if [ ! -f /etc/systemd/system/tengine.service ]; then
  cat <<'EOF' > /etc/systemd/system/tengine.service
[Unit]
Description=Tengine Web Server
After=network-online.target remote-fs.target nss-lookup.target
Wants=network-online.target

[Service]
Type=forking
PIDFile=/run/tengine.pid
ExecStartPre=/usr/sbin/tengine -t
ExecStart=/usr/sbin/tengine
ExecReload=/bin/kill -s HUP $MAINPID
ExecStop=/bin/kill -s QUIT $MAINPID
PrivateTmp=true

[Install]
WantedBy=multi-user.target
EOF
fi

systemctl daemon-reload
systemctl enable --now tengine

echo "[3/7] Memasang PHP-FPM default & ekstensi umum..."
apt-get install -y php-fpm php-cli php-common php-pgsql php-mysql php-curl php-mbstring php-xml php-zip
for svc in /lib/systemd/system/php*-fpm.service /usr/lib/systemd/system/php*-fpm.service; do
  if [ -f "$svc" ]; then
    systemctl enable --now "$(basename "$svc")" || true
  fi
done

echo "[4/7] Memasang PostgreSQL..."
apt-get install -y postgresql postgresql-contrib
systemctl enable --now postgresql

echo "[5/7] Mengunduh $BIN_NAME ($VERSION)..."
TMP_BIN="/usr/local/bin/tengine-panel.new"
curl -fsSL "$DL_URL" -o "$TMP_BIN"
chmod +x "$TMP_BIN"
mv -f "$TMP_BIN" /usr/local/bin/tengine-panel

echo "[6/7] Menyiapkan direktori konfigurasi dan data..."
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

echo "[7/7] Memasang service systemd tengine-panel..."
curl -fsSL "https://raw.githubusercontent.com/$REPO/main/deploy/tengine-panel.service" -o /etc/systemd/system/tengine-panel.service
systemctl daemon-reload
systemctl enable tengine-panel
systemctl restart tengine-panel

echo "===================================================="
echo "Instalasi selesai! (Tengine + PHP-FPM + PostgreSQL + tengine-panel)"
echo "Cek password admin awal dengan: journalctl -u tengine-panel -n 30 --no-pager"
echo "Akses panel di: http://<IP-SERVER>:8443"
echo "===================================================="
