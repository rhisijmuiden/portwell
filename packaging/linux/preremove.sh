#!/bin/sh
set -e
# Only stop on real removal, not on upgrade (deb: "upgrade", rpm: $1 = 1).
if [ "$1" = "remove" ] || [ "$1" = "0" ]; then
  if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    systemctl disable --now portwell >/dev/null 2>&1 || true
  fi
fi
