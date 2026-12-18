#!/usr/bin/env bash
set -euo pipefail

# Script update tengine-panel di VPS Debian / Ubuntu
REPO="agus-salim/tengine-panel"
ARCH="$(dpkg --print-architecture)"

case "$ARCH" in
  amd64) BIN_NAME="tengine-panel-linux-amd64" ;;
  arm64) BIN_NAME="tengine-panel-linux-arm64" ;;
  *) echo "Arsitektur tidak didukung: $ARCH"; exit 1 ;;
esac

echo "[1/3] Mengunduh rilis terbaru $BIN_NAME..."
TMP_BIN="/usr/local/bin/tengine-panel.new"
curl -fsSL "https://github.com/$REPO/releases/latest/download/$BIN_NAME" -o "$TMP_BIN"
chmod 0755 "$TMP_BIN"
mv "$TMP_BIN" /usr/local/bin/tengine-panel

echo "[2/3] Me-restart service tengine-panel..."
systemctl restart tengine-panel

echo "[3/3] Update selesai! Versi terpasang:"
tengine-panel --version
