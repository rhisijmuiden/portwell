#!/bin/sh
set -e
if ! getent group portwell >/dev/null; then
  groupadd --system portwell
fi
if ! getent passwd portwell >/dev/null; then
  useradd --system --gid portwell --home-dir /var/lib/portwell --shell /usr/sbin/nologin portwell
fi
mkdir -p /var/lib/portwell
chown -R portwell:portwell /var/lib/portwell
chmod 750 /var/lib/portwell
# The service updates itself from the web UI, so it owns its binary folder.
chown -R portwell:portwell /opt/portwell/bin
chown root:portwell /etc/portwell/portwell.yaml
chmod 640 /etc/portwell/portwell.yaml

if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
  systemctl daemon-reload
  systemctl enable portwell >/dev/null 2>&1 || true
  systemctl restart portwell || true
  echo "Portwell is running on http://$(hostname -f 2>/dev/null || hostname):8080"
  echo "Admin token: sudo cat /var/lib/portwell/initial-admin-token.txt"
fi
