#!/bin/sh
# Installs lansync on a Linux server:  sudo ./install.sh [user]
# (run it from the folder holding the lansync binary for this server's architecture)
set -eu
user="${1:-${SUDO_USER:-}}"
[ "$(id -u)" = 0 ] || { echo "run with sudo"; exit 1; }
[ -n "$user" ] && id "$user" >/dev/null 2>&1 || { echo "usage: sudo ./install.sh <user>"; exit 1; }
here="$(cd "$(dirname "$0")" && pwd)"

install -m 0755 "$here/lansync" /usr/local/bin/lansync
install -m 0644 "$here/lansync@.service" /etc/systemd/system/lansync@.service
[ -f /etc/default/lansync ] || echo 'LANSYNC_OPTS=""' > /etc/default/lansync
systemctl daemon-reload
systemctl enable --now "lansync@$user"

echo "✅ lansync runs as $user  (log: journalctl -u lansync@$user -f)"
if command -v ufw >/dev/null 2>&1 && ufw status | grep -q "Status: active"; then
  echo "⚠️  ufw is active. Open the ports so other devices can find this server:"
  echo "     sudo ufw allow 47100/udp && sudo ufw allow 47101/tcp"
elif command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then
  echo "⚠️  firewalld is active. Open the ports:"
  echo "     sudo firewall-cmd --permanent --add-port=47100/udp --add-port=47101/tcp && sudo firewall-cmd --reload"
fi
echo "Check: lansync status, then connect: lansync connect <device>"
