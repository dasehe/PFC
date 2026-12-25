#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 dasehe
set -euo pipefail

REPO="dasehe/PFC"
BIN_PATH="/usr/local/bin/pfc-server"
CFG_DIR="/etc/pfc"
CFG_PATH="${CFG_DIR}/config.json"
SVC_PATH="/etc/systemd/system/pfc-server.service"
PORT="9876"
CHANNEL="stable"
UNINSTALL="false"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --port) PORT="$2"; shift 2 ;;
    --channel) CHANNEL="$2"; shift 2 ;;
    --uninstall) UNINSTALL="true"; shift ;;
    *) echo "Unknown flag: $1"; exit 1 ;;
  esac
done

if [[ $EUID -ne 0 ]]; then
  echo "Please run as root (e.g. curl ... | sudo bash)"
  exit 1
fi

if [[ "$UNINSTALL" == "true" ]]; then
  systemctl disable --now pfc-server.service 2>/dev/null || true
  rm -f "$SVC_PATH" "$BIN_PATH"
  systemctl daemon-reload
  echo "pfc-server uninstalled (config preserved in $CFG_DIR)."
  exit 0
fi

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) GOARCH="amd64" ;;
  aarch64|arm64) GOARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH"; exit 1 ;;
esac

ASSET="pfc-server-linux-${GOARCH}"
if [[ "$CHANNEL" == "dev" ]]; then
  TAG="$(curl -fsSL "https://github.com/${REPO}/releases.atom" | grep -oE 'v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?' | head -n 1)"
  URL="https://github.com/${REPO}/releases/download/${TAG}/${ASSET}"
else
  URL="https://github.com/${REPO}/releases/latest/download/${ASSET}"
fi
TMP="$(mktemp)"

echo "Downloading ${ASSET}..."
if curl -fsSL "$URL" -o "$TMP"; then
  SUM="$(curl -fsSL "${URL%/*}/checksums.txt" | awk -v a="$ASSET" '$2 == a {print $1}')"
  if [[ -z "$SUM" ]] || ! echo "${SUM}  ${TMP}" | sha256sum -c --status; then
    echo "Checksum verification failed for ${ASSET}"
    rm -f "$TMP"
    exit 1
  fi
else
  echo "Release download failed; checking if Go is available to build from source..."
  if command -v go >/dev/null 2>&1 && command -v git >/dev/null 2>&1; then
    SRC_DIR="$(mktemp -d)"
    git clone --depth 1 "https://github.com/${REPO}.git" "$SRC_DIR"
    (cd "$SRC_DIR" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$TMP" ./cmd/pfc-server)
    rm -rf "$SRC_DIR"
  else
    echo "Neither prebuilt release nor Go toolchain available."
    exit 1
  fi
fi

install -m 0755 "$TMP" "$BIN_PATH"
rm -f "$TMP"

mkdir -p "$CFG_DIR"
if [[ ! -f "$CFG_PATH" ]]; then
  TOKEN="$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')"
  cat > "$CFG_PATH" <<EOF
{
  "server": {
    "listen_addr": "0.0.0.0:${PORT}",
    "auth_token": "${TOKEN}"
  },
  "mode": "bios",
  "active_profile": "balanced",
  "critical_temp_c": 85,
  "poll_interval_s": 1,
  "fans": [],
  "curves": [
    {
      "id": "default-quiet",
      "name": "Quiet Curve",
      "combine_mode": "max",
      "sources": [],
      "hysteresis_c": 2,
      "ramp_up_pct_per_s": 15,
      "ramp_down_pct_per_s": 5,
      "points": [
        { "temp_c": 35, "pwm": 25 },
        { "temp_c": 55, "pwm": 40 },
        { "temp_c": 70, "pwm": 65 },
        { "temp_c": 82, "pwm": 100 }
      ]
    }
  ],
  "profiles": [
    { "id": "balanced", "name": "Balanced (Host)", "mode": "host", "fan_curves": {} },
    { "id": "gaming", "name": "Gaming (VM Assisted)", "mode": "vm-assisted", "fan_curves": {} }
  ]
}
EOF
  chmod 0600 "$CFG_PATH"
fi

# Older binaries have no -restore flag and never ping the watchdog.
SAFETY=""
if "$BIN_PATH" -h 2>&1 | grep -q -- '-restore'; then
  SAFETY="ExecStopPost=-${BIN_PATH} -restore
WatchdogSec=30"
fi

cat > "$SVC_PATH" <<EOF
[Unit]
Description=PFC - Proxmox Fan Control Server
After=network.target

[Service]
Type=simple
ExecStart=${BIN_PATH} -config ${CFG_PATH}
Restart=always
RestartSec=2
${SAFETY}

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now pfc-server.service

echo ""
echo "pfc-server installed and running!"
echo "Web UI: http://$(hostname -I | awk '{print $1}'):${PORT}"
echo "UI Login: admin / admin (change in Config -> Security)"
echo "Agent Token: $(grep -o '"auth_token": *"[^"]*"' "$CFG_PATH" | cut -d'"' -f4)"
