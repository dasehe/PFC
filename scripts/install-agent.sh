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
FINGERPRINT=""
CHANNEL="stable"
VM_NAME="$(hostname 2>/dev/null || cat /etc/hostname 2>/dev/null || uname -n)"
UNINSTALL="false"
BASE_URL=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --server) SERVER_URL="$2"; shift 2 ;;
    --token) TOKEN="$2"; shift 2 ;;
    --fingerprint) FINGERPRINT="$2"; shift 2 ;;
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

if command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then
  INIT=systemd
elif command -v rc-service >/dev/null 2>&1; then
  INIT=openrc
  SVC_PATH="/etc/init.d/pfc-agent"
else
  INIT=none
fi

# Add or remove a kernel argument with whichever boot loader tool exists.
boot_arg() {
  local action="$1" arg="$2"
  if command -v update-grub >/dev/null 2>&1; then
    mkdir -p /etc/default/grub.d
    if [[ $action == add ]]; then
      printf 'GRUB_CMDLINE_LINUX_DEFAULT="$GRUB_CMDLINE_LINUX_DEFAULT %s"\n' "$arg" > /etc/default/grub.d/99-pfc-amdgpu.cfg
    else
      rm -f /etc/default/grub.d/99-pfc-amdgpu.cfg
    fi
    update-grub >/dev/null 2>&1
  elif command -v grubby >/dev/null 2>&1; then
    if [[ $action == add ]]; then grubby --update-kernel=ALL --args="$arg"; else grubby --update-kernel=ALL --remove-args="amdgpu.ppfeaturemask"; fi
  else
    if [[ $action == add ]]; then echo "Add '$arg' to the kernel command line of this guest and reboot it."; fi
    return 1
  fi
}

if [[ "$UNINSTALL" == "true" ]]; then
  case $INIT in
    systemd) systemctl disable --now pfc-agent.service 2>/dev/null || true ;;
    openrc) rc-service pfc-agent stop 2>/dev/null || true; rc-update del pfc-agent 2>/dev/null || true ;;
    none) pkill -x pfc-agent 2>/dev/null || true ;;
  esac
  [[ -x "$BIN_PATH" ]] && "$BIN_PATH" -release 2>/dev/null || true
  rm -f "$SVC_PATH" "$BIN_PATH" "${BIN_PATH}.bak" "$CFG_PATH" "${CFG_DIR}/gpufans.manual"
  rmdir "$CFG_DIR" 2>/dev/null || true
  # Only undo the kernel argument this installer added.
  if [[ -f /etc/default/grub.d/99-pfc-amdgpu.cfg || -f ${CFG_DIR}.amdgpu-arg ]]; then
    boot_arg del amdgpu.ppfeaturemask || true
    rm -f "${CFG_DIR}.amdgpu-arg"
  fi
  if [[ $INIT == systemd ]]; then systemctl daemon-reload; fi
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
if [[ -z "$SUM" ]] || ! echo "${SUM}  ${TMP}" | sha256sum -c - >/dev/null 2>&1; then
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
  "server_fingerprint": "${FINGERPRINT}",
  "interval_s": 3,
  "ttl_seconds": 10,
  "enabled": true
}
EOF
chmod 0600 "$CFG_PATH"

case $INIT in
systemd)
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
;;
openrc)
cat > "$SVC_PATH" <<EOF
#!/sbin/openrc-run
description="PFC - VM Telemetry Agent"
supervisor=supervise-daemon
command=${BIN_PATH}
command_args="-config ${CFG_PATH}"
respawn_delay=5
respawn_max=0
output_log=/var/log/pfc-agent.log
error_log=/var/log/pfc-agent.log
depend() { need localmount; after net; }
EOF
chmod 0755 "$SVC_PATH"
rc-update add pfc-agent default >/dev/null
rc-service pfc-agent restart
;;
*) echo "No systemd or OpenRC found: start '${BIN_PATH} -config ${CFG_PATH}' from your init system." ;;
esac

echo "pfc-agent installed and reporting to ${SERVER_URL} as ${VM_NAME}."
"$BIN_PATH" -config "$CFG_PATH" -detect 2>/dev/null || true

# Recent AMD cards only allow fan control with the amdgpu overdrive feature.
MASK_FILE=/sys/module/amdgpu/parameters/ppfeaturemask
if [[ -r $MASK_FILE ]] && ! compgen -G '/sys/class/drm/card*/device/gpu_od/fan_ctrl' >/dev/null; then
  MASK=$(( $(cat $MASK_FILE) ))
  if (( (MASK & 0x4000) == 0 )); then
    if boot_arg add "$(printf 'amdgpu.ppfeaturemask=0x%x' $(( (MASK | 0x4000) & 0xffffffff )))"; then
      touch "${CFG_DIR}.amdgpu-arg"
      echo "AMD GPU fan control enabled for the next boot: reboot this guest."
    fi
  fi
fi
