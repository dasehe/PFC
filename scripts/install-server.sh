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
PURGE="false"
BASE_URL=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --port) PORT="$2"; shift 2 ;;
    --channel) CHANNEL="$2"; shift 2 ;;
    --uninstall) UNINSTALL="true"; shift ;;
    --purge) UNINSTALL="true"; PURGE="true"; shift ;;
    --base-url) BASE_URL="${2%/}"; shift 2 ;;
    *) echo "Unknown flag: $1"; exit 1 ;;
  esac
done

if [[ $EUID -ne 0 ]]; then
  echo "Please run as root (e.g. curl ... | sudo bash)"
  exit 1
fi

if [[ "$UNINSTALL" == "true" ]]; then
  systemctl disable --now pfc-server.service 2>/dev/null || true
  # Give the fans back to the BIOS even if the service was not running.
  [[ -x "$BIN_PATH" ]] && "$BIN_PATH" -restore 2>/dev/null || true
  if [[ "$PURGE" == "true" ]]; then
    [[ -x "$BIN_PATH" ]] && "$BIN_PATH" -unprovision 2>/dev/null || true
    rm -rf /etc/pfc /run/pfc
  fi
  rm -f "$SVC_PATH" "$BIN_PATH" "${BIN_PATH}.bak"
  systemctl daemon-reload
  if [[ "$PURGE" == "true" ]]; then
    echo "pfc-server removed, with its configuration and the drivers it installed."
  else
    echo "pfc-server uninstalled (config preserved in $CFG_DIR)."
  fi
  exit 0
fi

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) GOARCH="amd64" ;;
  aarch64|arm64) GOARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH"; exit 1 ;;
esac

ASSET="pfc-server-linux-${GOARCH}"
if [[ -n "$BASE_URL" ]]; then
  URL="${BASE_URL}/${ASSET}"
elif [[ "$CHANNEL" == "dev" ]]; then
  TAG="$(curl -fsSL "https://github.com/${REPO}/releases.atom" | grep -oE 'v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?' | head -n 1)"
  URL="https://github.com/${REPO}/releases/download/${TAG}/${ASSET}"
else
  URL="https://github.com/${REPO}/releases/latest/download/${ASSET}"
fi
TMP="$(mktemp)"

echo "Downloading ${ASSET}..."
curl -fsSL "$URL" -o "$TMP"
SUM="$(curl -fsSL "${URL%/*}/checksums.txt" | awk -v a="$ASSET" '$2 == a {print $1}')"
if [[ -z "$SUM" ]] || ! echo "${SUM}  ${TMP}" | sha256sum -c --status; then
  echo "Checksum verification failed for ${ASSET}"
  rm -f "$TMP"
  exit 1
fi

systemctl stop pfc-server.service 2>/dev/null || true
install -m 0755 "$TMP" "$BIN_PATH"
rm -f "$TMP"

# Packages and kernel drivers this machine needs for its sensors and fans.
if "$BIN_PATH" -h 2>&1 | grep -q -- '-provision'; then
  echo "Detecting hardware and installing what is missing..."
  "$BIN_PATH" -provision || echo "Warning: some drivers could not be installed; see the web UI (Config)."
fi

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
systemctl enable pfc-server.service
systemctl restart pfc-server.service

echo ""
echo "pfc-server installed and running!"
echo "Web UI: http://$(hostname -I | awk '{print $1}'):${PORT}"
echo "UI Login: admin / admin - change it on first sign-in, then press 'Detect & calibrate my fans'."
echo "Fans stay under BIOS control until you do."
echo "Agent Token: $(grep -o '"auth_token": *"[^"]*"' "$CFG_PATH" | cut -d'"' -f4)"
