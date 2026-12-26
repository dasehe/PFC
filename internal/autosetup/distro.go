// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package autosetup

// distroScript is prepended to every install script so the rest does not care
// which distribution it runs on.
const distroScript = `
export DEBIAN_FRONTEND=noninteractive
K="$(uname -r)"
have() { command -v "$1" >/dev/null 2>&1; }
if have apt-get; then PM=apt
elif have dnf; then PM=dnf
elif have zypper; then PM=zypper
elif have pacman; then PM=pacman
elif have apk; then PM=apk
else echo "unsupported distribution: install lm-sensors, a compiler and kernel headers by hand"; exit 1; fi

pkg_refresh() {
  case $PM in
    apt) apt-get update -qq || true ;;
    zypper) zypper -n -q refresh || true ;;
    apk) apk update -q || true ;;
  esac
}
pkg_install() {
  case $PM in
    apt) apt-get install -y -qq "$@" ;;
    dnf) dnf install -y -q "$@" ;;
    zypper) zypper -n -q install "$@" ;;
    pacman) pacman -Sy --noconfirm --needed "$@" ;;
    apk) apk add -q "$@" ;;
  esac
}
deb_installed() { dpkg-query -W -f='${db:Status-Status}' "$1" 2>/dev/null | grep -qx installed; }

sensors_package() {
  case $PM in
    apt|apk) echo lm-sensors ;;
    zypper) echo sensors ;;
    *) echo lm_sensors ;;
  esac
}

# Headers for the running kernel, plus whatever keeps following kernel updates.
install_headers() {
  pkg_refresh
  case $PM in
    apt)
      want=""
      for p in "proxmox-headers-$K" "pve-headers-$K" "linux-headers-$K"; do
        if apt-cache show "$p" >/dev/null 2>&1; then want="$p"; break; fi
      done
      for meta in $(dpkg-query -W -f='${Package}\n' 'proxmox-kernel-[0-9]*' 'linux-image-*' 2>/dev/null | grep -E '^proxmox-kernel-[0-9]+\.[0-9]+$|^linux-image-[a-z]' ); do
        deb_installed "$meta" || continue
        h="$(echo "$meta" | sed 's/^proxmox-kernel-/proxmox-headers-/; s/^linux-image-/linux-headers-/')"
        apt-cache show "$h" >/dev/null 2>&1 && want="$want $h"
      done
      deb_installed proxmox-default-kernel && want="$want proxmox-default-headers"
      for m in generic virtual; do deb_installed "linux-$m" && want="$want linux-headers-$m"; done
      [ -n "$want" ] || { echo "no headers package found for $K"; return 1; }
      pkg_install $want ;;
    dnf) pkg_install "kernel-devel-$K" || pkg_install kernel-devel ;;
    zypper)
      flavor="${K##*-}"
      pkg_install "kernel-$flavor-devel" ;;
    pacman)
      base="$(cat "/usr/lib/modules/$K/pkgbase" 2>/dev/null || echo linux)"
      pkg_install "$base-headers" ;;
    apk) pkg_install "linux-${K##*-}-dev" ;;
  esac
}

install_build_tools() {
  case $PM in
    apt) pkg_install build-essential git dkms ;;
    dnf)
      pkg_install gcc make git
      # RHEL and its rebuilds ship dkms in EPEL.
      pkg_install dkms || { pkg_install epel-release && pkg_install dkms; } || true ;;
    zypper) pkg_install gcc make git; pkg_install dkms || true ;;
    pacman) pkg_install base-devel git dkms ;;
    apk) pkg_install build-base git ;;
  esac
}
`

// it87Source is kept so the driver can be rebuilt, offline, after a kernel
// update on systems without DKMS.
const it87Source = "/var/lib/pfc/it87"

// it87Revisions are the only commits of the third party driver ever built (it
// runs as root): the newest reviewed one first, then two that compile on older
// kernels. Tested from 5.14 to 7.3. Update them deliberately.
const it87Revisions = "7acfdb0d52c99bb619fbf81def54d3efd5269eba 92bd27843ec7c27701cc97f9df0ea36094b42930 0325dc186f8774abd6e869996b71ad02eda1a96a"

const it87BuildScript = `set -e
install_build_tools
install_headers
[ -e "/lib/modules/$K/build" ] || { echo "no headers for the running kernel $K: update the system and reboot"; exit 1; }
SRC=` + it87Source + `
if [ ! -d "$SRC/.git" ]; then
  rm -rf "$SRC"; mkdir -p "$(dirname "$SRC")"
  for try in 1 2 3; do # a passing network error must not leave the fans without a driver
    git clone -q https://github.com/frankcrawford/it87.git "$SRC" && break
    rm -rf "$SRC"; sleep 10
  done
  [ -d "$SRC/.git" ] || { echo "cannot download the it87 driver"; exit 1; }
fi
cd "$SRC"

remove_dkms() {
  for v in $(dkms status 2>/dev/null | grep '^it87' | cut -d, -f1 | cut -d: -f1 | sort -u); do
    dkms remove "$v" --all >/dev/null 2>&1 || true
    rm -rf "/usr/src/$(echo "$v" | tr / -)"
  done
}
build_it87() {
  make clean >/dev/null 2>&1 || true
  if have dkms; then
    # Start clean: dkms refuses to add a version it already knows.
    remove_dkms
    # Upstream's target ends with a modprobe, which may fail on a good build.
    make dkms TARGET="$K" >/dev/null 2>&1 || true
    dkms status 2>/dev/null | grep '^it87' | grep -F "$K" | grep -q installed
  else
    make -j"$(nproc)" TARGET="$K" >/dev/null 2>&1 && make install TARGET="$K" >/dev/null 2>&1
  fi
}
built=""
for rev in ` + it87Revisions + `; do
  git checkout -q "$rev" 2>/dev/null || { git fetch -q origin && git checkout -q "$rev"; } || continue
  if build_it87; then built="$rev"; break; fi
  echo "it87 $rev does not build on $K, trying an earlier one"
done
[ -n "$built" ] || { echo "it87 does not compile for $K"; exit 1; }
modprobe -r it87 2>/dev/null || true
if ! modprobe it87; then
  mkdir -p /etc/modprobe.d
  echo "options it87 ignore_resource_conflict=1" > /etc/modprobe.d/pfc-it87.conf
  if ! modprobe it87; then
    # No chip to drive: leave nothing behind to rebuild on every start.
    have dkms && remove_dkms
    make clean >/dev/null 2>&1 || true
    rm -rf "$SRC" /etc/modprobe.d/pfc-it87.conf
    find /lib/modules -name 'it87.ko*' -path '*updates*' -delete 2>/dev/null || true
    depmod
    echo "it87 built for $K but no supported ITE chip answered"; exit 3
  fi
fi
touch "$(dirname "$SRC")/it87.built-$K"
echo "it87 installed and loaded."
`

// it87ReadyScript succeeds when the out-of-tree driver already exists for the
// running kernel, so starting the service never recompiles needlessly.
const it87ReadyScript = `
K="$(uname -r)"
[ -e "/var/lib/pfc/it87.built-$K" ] && exit 0
command -v dkms >/dev/null && dkms status 2>/dev/null | grep '^it87' | grep -F "$K" | grep -q installed
`
