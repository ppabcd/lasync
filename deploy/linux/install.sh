#!/bin/sh
# Pasang lansync di server Linux:  sudo ./install.sh [user]
# (jalankan dari folder yang berisi binary lansync untuk arsitektur server ini)
set -eu
user="${1:-${SUDO_USER:-}}"
[ "$(id -u)" = 0 ] || { echo "jalankan dengan sudo"; exit 1; }
[ -n "$user" ] && id "$user" >/dev/null 2>&1 || { echo "pakai: sudo ./install.sh <user>"; exit 1; }
here="$(cd "$(dirname "$0")" && pwd)"

install -m 0755 "$here/lansync" /usr/local/bin/lansync
install -m 0644 "$here/lansync@.service" /etc/systemd/system/lansync@.service
[ -f /etc/default/lansync ] || echo 'LANSYNC_OPTS=""' > /etc/default/lansync
systemctl daemon-reload
systemctl enable --now "lansync@$user"

echo "✅ lansync jalan sebagai $user  (log: journalctl -u lansync@$user -f)"
if command -v ufw >/dev/null 2>&1 && ufw status | grep -q "Status: active"; then
  echo "⚠️  ufw aktif. Buka port supaya perangkat lain bisa menemukan server ini:"
  echo "     sudo ufw allow 47100/udp && sudo ufw allow 47101/tcp"
elif command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then
  echo "⚠️  firewalld aktif. Buka port:"
  echo "     sudo firewall-cmd --permanent --add-port=47100/udp --add-port=47101/tcp && sudo firewall-cmd --reload"
fi
echo "Cek: lansync status"
