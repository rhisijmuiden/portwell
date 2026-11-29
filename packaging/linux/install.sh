#!/bin/sh
# Portwell installer for Linux distributions without deb/rpm support.
#   curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/portwell/main/packaging/linux/install.sh | sudo sh
# Options (environment): PORTWELL_CHANNEL=production|test, PORTWELL_VERSION=1.2.3
set -eu

REPO="rhisijmuiden/portwell"
CHANNEL="${PORTWELL_CHANNEL:-production}"

[ "$(id -u)" -eq 0 ] || { echo "Run as root (sudo)." >&2; exit 1; }
command -v curl >/dev/null || { echo "curl is required." >&2; exit 1; }

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "Unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

if [ -n "${PORTWELL_VERSION:-}" ]; then
  TAG="v${PORTWELL_VERSION#v}"
elif [ "$CHANNEL" = "test" ]; then
  TAG=$(curl -fsSL "https://api.github.com/repos/$REPO/releases?per_page=1" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n1)
else
  TAG=$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n1)
fi
[ -n "$TAG" ] || { echo "No release found." >&2; exit 1; }
VER="${TAG#v}"
FILE="portwell_${VER}_linux_${ARCH}.tar.gz"
BASE="https://github.com/$REPO/releases/download/$TAG"

TMP=$(mktemp -d); trap 'rm -rf "$TMP"' EXIT
echo "Downloading Portwell $VER ($ARCH)…"
curl -fsSL -o "$TMP/$FILE" "$BASE/$FILE"
curl -fsSL -o "$TMP/checksums.txt" "$BASE/checksums.txt"
(cd "$TMP" && grep " $FILE\$" checksums.txt | sha256sum -c -)
tar -xzf "$TMP/$FILE" -C "$TMP"

getent group portwell >/dev/null || groupadd --system portwell
getent passwd portwell >/dev/null || useradd --system --gid portwell --home-dir /var/lib/portwell --shell /usr/sbin/nologin portwell
install -d -o portwell -g portwell -m 750 /var/lib/portwell
install -d -o portwell -g portwell /opt/portwell/bin
install -o portwell -g portwell -m 755 "$TMP/portwell" /opt/portwell/bin/portwell
ln -sf /opt/portwell/bin/portwell /usr/bin/portwell
install -d /etc/portwell
[ -f /etc/portwell/portwell.yaml ] || install -o root -g portwell -m 640 "$TMP/packaging/linux/portwell.yaml" /etc/portwell/portwell.yaml
install -m 644 "$TMP/packaging/linux/portwell.service" /etc/systemd/system/portwell.service
if [ "$CHANNEL" = "test" ]; then sed -i 's/^\(\s*channel:\).*/\1 test/' /etc/portwell/portwell.yaml; fi

systemctl daemon-reload
systemctl enable --now portwell
sleep 2
echo
echo "Portwell $VER is running on http://$(hostname -f 2>/dev/null || hostname):8080"
echo "Admin token: $(cat /var/lib/portwell/initial-admin-token.txt 2>/dev/null || echo 'see journalctl -u portwell')"
