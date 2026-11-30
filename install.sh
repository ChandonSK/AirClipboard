#!/usr/bin/env bash
set -euo pipefail

REPO_URL="${AIRCLIPBOARD_REPO:-https://github.com/ChandonSK/AirClipboard.git}"
PORT="${AIRCLIPBOARD_PORT:-5003}"
USE_TLS="${AIRCLIPBOARD_TLS:-0}"
BIN_DIR="${HOME}/.local/bin"
BIN_PATH="${BIN_DIR}/airclipboard"
DATA_DIR="${AIRCLIPBOARD_DATA_DIR:-${HOME}/.local/share/airclipboard}"
SERVICE_DIR="${HOME}/.config/systemd/user"
SERVICE_FILE="${SERVICE_DIR}/airclipboard.service"

TMP_DIR=""
cleanup() {
  if [[ -n "${TMP_DIR}" && -d "${TMP_DIR}" ]]; then
    rm -rf "${TMP_DIR}"
  fi
}
trap cleanup EXIT

if ! command -v go >/dev/null 2>&1; then
  echo "Error: Go is not installed. Please install Go (1.26+) first: https://go.dev/dl/" >&2
  exit 1
fi

mkdir -p "${BIN_DIR}" "${DATA_DIR}"

# Stop existing user service before replacing the binary to avoid "Text file busy".
if command -v systemctl >/dev/null 2>&1; then
  systemctl --user stop airclipboard.service >/dev/null 2>&1 || true
fi

if [[ -f "./go.mod" && -f "./main.go" ]] && grep -q "^module airclipboard" "./go.mod"; then
  echo "Building AirClipboard from local repository..."
  go build -o "${BIN_PATH}" .
else
  if ! command -v git >/dev/null 2>&1; then
    echo "Error: git is required to download AirClipboard." >&2
    exit 1
  fi
  TMP_DIR="$(mktemp -d)"
  echo "Cloning AirClipboard..."
  git clone --depth 1 "${REPO_URL}" "${TMP_DIR}/AirClipboard" >/dev/null
  echo "Building AirClipboard..."
  (cd "${TMP_DIR}/AirClipboard" && go build -o "${BIN_PATH}" .)
fi

chmod +x "${BIN_PATH}" || true
echo "Installed binary to: ${BIN_PATH}"
echo "Data directory:      ${DATA_DIR}"

has_systemd_user() {
  command -v systemctl >/dev/null 2>&1 || return 1
  systemctl --user list-units >/dev/null 2>&1
}

TLS_FLAG=""
SCHEME="http"
if [[ "${USE_TLS}" == "1" || "${USE_TLS}" == "true" ]]; then
  TLS_FLAG=" -tls"
  SCHEME="https"
fi

# Set up systemd user service for automatic startup without sudo.
if has_systemd_user; then
  mkdir -p "${SERVICE_DIR}"
  cat > "${SERVICE_FILE}" <<EOF
[Unit]
Description=AirClipboard LAN Copy-Paste Sharing Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=${BIN_PATH} -port ${PORT} -data ${DATA_DIR}${TLS_FLAG}
Restart=on-failure
RestartSec=3

[Install]
WantedBy=default.target
EOF

  systemctl --user daemon-reload
  systemctl --user enable --now airclipboard.service

  if command -v loginctl >/dev/null 2>&1; then
    loginctl enable-linger "${USER}" >/dev/null 2>&1 || true
  fi

  echo ""
  echo "AirClipboard service enabled and running!"
  echo "Service status: systemctl --user status airclipboard"
  echo "Service logs:   journalctl --user -u airclipboard -f"
else
  echo ""
  echo "Warning: systemd user session not detected; skipped auto-start service."
  echo "Run manually with: ${BIN_PATH} -port ${PORT} -data ${DATA_DIR}${TLS_FLAG}"
fi

echo ""
echo "Open in browser: ${SCHEME}://localhost:${PORT}"
if command -v hostname >/dev/null 2>&1; then
  for ip in $(hostname -I 2>/dev/null || true); do
    if [[ "${ip}" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
      echo "LAN access URL:  ${SCHEME}://${ip}:${PORT}"
    fi
  done
fi

case ":${PATH}:" in
  *":${BIN_DIR}:"*) ;;
  *)
    echo ""
    echo "Note: Add ${BIN_DIR} to your PATH to run 'airclipboard' directly from terminal."
    ;;
esac
