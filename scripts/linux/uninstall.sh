#!/usr/bin/env bash
# Stops and removes the pvecenter systemd service and binary. Configuration
# (/etc/pvecenter) and data (/var/lib/pvecenter) are kept by default — pass
# --purge to remove those too, and --purge-user to also drop the 'pvecenter'
# system user.
#
# Usage: sudo ./uninstall.sh [--purge] [--purge-user]
set -euo pipefail

if [ "$(id -u)" -ne 0 ]; then
  echo "error: must be run as root (sudo ./uninstall.sh)" >&2
  exit 1
fi

purge=false
purge_user=false
for arg in "$@"; do
  case "$arg" in
    --purge) purge=true ;;
    --purge-user) purge_user=true ;;
    *) echo "unknown argument: $arg" >&2; exit 1 ;;
  esac
done

echo "==> Stopping and disabling pvecenter.service"
systemctl disable --now pvecenter.service 2>/dev/null || true

echo "==> Removing systemd unit and binary"
rm -f /etc/systemd/system/pvecenter.service
systemctl daemon-reload
rm -f /usr/local/bin/pvecenter

if $purge; then
  echo "==> Purging /etc/pvecenter and /var/lib/pvecenter"
  rm -rf /etc/pvecenter /var/lib/pvecenter
else
  echo "==> Keeping /etc/pvecenter and /var/lib/pvecenter (pass --purge to remove them)"
fi

if $purge_user; then
  echo "==> Removing system user 'pvecenter'"
  userdel pvecenter 2>/dev/null || true
fi

echo "==> Done."
