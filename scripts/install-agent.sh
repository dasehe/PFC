#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 dasehe
set -euo pipefail

REPO="dasehe/PFC"
BIN_PATH="/usr/local/bin/pfc-agent"
CFG_DIR="/etc/pfc"
CFG_PATH="${CFG_DIR}/agent.json"
SVC_PATH="/etc/systemd/system/pfc-agent.service"
SERVER_URL=""
TOKEN=""
CHANNEL="stable"
VM_NAME="$(hostname)"
UNINSTALL="false"
BASE_URL=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --server) SERVER_URL="$2"; shift 2 ;;
    --token) TOKEN="$2"; shift 2 ;;
    --vm) VM_NAME="$2"; shift 2 ;;
    --channel) CHANNEL="$2"; shift 2 ;;
    --uninstall|--purge) UNINSTALL="true"; shift ;;
    --base-url) BASE_URL="${2%/}"; shift 2 ;;
    *) echo "Unknown flag: $1"; exit 1 ;;
  esac
done

if [[ $EUID -ne 0 ]]; then
  echo "Please run as root"
  exit 1
fi

if [[ "$UNINSTALL" == "true" ]]; then
  systemctl disable --now pfc-agent.service 2>/dev/null || true
  [[ -x "$BIN_PATH" ]] && "$BIN_PATH" -release 2>/dev/null || true
  rm -f "$SVC_PATH" "$BIN_PATH" "${BIN_PATH}.bak" "$CFG_PATH" "${CFG_DIR}/gpufans.manual"
  rmdir "$CFG_DIR" 2>/dev/null || true
  if [[ -f /etc/default/grub.d/99-pfc-amdgpu.cfg ]]; then
    rm -f /etc/default/grub.d/99-pfc-amdgpu.cfg
    update-grub >/dev/null 2>&1 || true
  fi
  systemctl daemon-reload
  echo "pfc-agent uninstalled."
  exit 0
fi

if [[ -z "$SERVER_URL" ]]; then
  echo "Usage: install-agent.sh --server http://<PROXMOX_IP>:9876 [--token <TOKEN>] [--vm <NAME>] [--channel stable|dev]"
  exit 1
fi

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) GOARCH="amd64" ;;
  aarch64|arm64) GOARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH"; exit 1 ;;
esac

ASSET="pfc-agent-linux-${GOARCH}"
if [[ -n "$BASE_URL" ]]; then
  URL="${BASE_URL}/${ASSET}"
elif [[ "$CHANNEL" == "dev" ]]; then
  TAG="$(curl -fsSL "https://github.com/${REPO}/releases.atom" | grep -oE 'v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?' | head -n 1)"
  URL="https://github.com/${REPO}/releases/download/${TAG}/${ASSET}"
else
  URL="https://github.com/${REPO}/releases/latest/download/${ASSET}"
fi
TMP="$(mktemp)"

curl -fsSL "$URL" -o "$TMP"
SUM="$(curl -fsSL "${URL%/*}/checksums.txt" | awk -v a="$ASSET" '$2 == a {print $1}')"
if [[ -z "$SUM" ]] || ! echo "${SUM}  ${TMP}" | sha256sum -c --status; then
  echo "Checksum verification failed for ${ASSET}"
  rm -f "$TMP"
  exit 1
fi
install -m 0755 "$TMP" "$BIN_PATH"
rm -f "$TMP"

mkdir -p "$CFG_DIR"
cat > "$CFG_PATH" <<EOF
{
  "server_url": "${SERVER_URL}",
  "auth_token": "${TOKEN}",
  "vm_name": "${VM_NAME}",
  "interval_s": 3,
  "ttl_seconds": 10,
  "enabled": true
}
EOF
chmod 0600 "$CFG_PATH"

cat > "$SVC_PATH" <<EOF
[Unit]
Description=PFC - VM Telemetry Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=${BIN_PATH} -config ${CFG_PATH}
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable pfc-agent.service
systemctl restart pfc-agent.service
echo "pfc-agent installed and reporting to ${SERVER_URL} as ${VM_NAME}."
"$BIN_PATH" -config "$CFG_PATH" -detect 2>/dev/null || true

# Recent AMD cards only allow fan control with the amdgpu overdrive feature.
MASK_FILE=/sys/module/amdgpu/parameters/ppfeaturemask
if [[ -r $MASK_FILE ]] && command -v update-grub >/dev/null 2>&1 \
   && ! compgen -G '/sys/class/drm/card*/device/gpu_od/fan_ctrl' >/dev/null; then
  MASK=$(( $(cat $MASK_FILE) ))
  if (( (MASK & 0x4000) == 0 )); then
    mkdir -p /etc/default/grub.d
    printf 'GRUB_CMDLINE_LINUX_DEFAULT="$GRUB_CMDLINE_LINUX_DEFAULT amdgpu.ppfeaturemask=0x%x"\n' $(( (MASK | 0x4000) & 0xffffffff )) \
      > /etc/default/grub.d/99-pfc-amdgpu.cfg
    update-grub >/dev/null 2>&1
    echo "AMD GPU fan control enabled for the next boot: reboot this guest."
  fi
fi
