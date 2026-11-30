#!/usr/bin/env bash
set -euo pipefail

BIN_PATH="${HOME}/.local/bin/airclipboard"
DATA_DIR="${AIRCLIPBOARD_DATA_DIR:-${HOME}/.local/share/airclipboard}"
SERVICE_FILE="${HOME}/.config/systemd/user/airclipboard.service"

if command -v systemctl >/dev/null 2>&1; then
  systemctl --user disable --now airclipboard.service >/dev/null 2>&1 || true
fi

rm -f "${SERVICE_FILE}"
rm -f "${BIN_PATH}"

if command -v systemctl >/dev/null 2>&1; then
  systemctl --user daemon-reload >/dev/null 2>&1 || true
fi

echo "AirClipboard binary and systemd service removed."
if [[ -d "${DATA_DIR}" ]]; then
  echo "Note: Saved clips & uploads were kept at: ${DATA_DIR}"
  echo "Remove them manually if desired: rm -rf \"${DATA_DIR}\""
fi
