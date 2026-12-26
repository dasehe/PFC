// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package autosetup

// CIBuildScript is the installer's it87 build adapted to a container: there is
// no running kernel to match, so it builds against whatever headers the
// distribution installs and never loads the module.
func CIBuildScript() string {
	return distroScript + `
set -e
set -E
# Workflow annotations can be read without signing in; the full log cannot.
trap 'echo "::error::line $LINENO: $BASH_COMMAND (exit $?)"' ERR
# Rolling mirrors fail now and then while they are being published.
eval "$(declare -f pkg_install | sed '1s/pkg_install/pkg_install_once/')"
pkg_install() { pkg_install_once "$@" || { sleep 60; pkg_refresh; pkg_install_once "$@"; }; }
pkg_refresh
case $PM in
  apt) if [ -e /etc/os-release ] && grep -q '^ID=ubuntu' /etc/os-release; then pkg_install linux-headers-generic; else pkg_install linux-headers-amd64; fi ;;
  dnf) pkg_install kernel-devel ;;
  zypper) pkg_install kernel-default-devel ;;
  pacman) pacman -Syu --noconfirm --needed linux-headers ;;
  apk) pkg_install linux-lts-dev ;;
esac
case $PM in
  apt) pkg_install build-essential git ca-certificates ;;
  dnf) pkg_install gcc make git ;;
  zypper) pkg_install gcc make git ;;
  pacman) pkg_install base-devel git ;;
  apk) pkg_install build-base git ;;
esac
K="$(ls /lib/modules /usr/lib/modules 2>/dev/null | grep '^[0-9]' | sort -V | tail -1)"
[ -e "/lib/modules/$K/build" ] || K="$(ls -d /usr/src/kernels/* 2>/dev/null | tail -1 | xargs -r basename)"
KDIR="/lib/modules/$K/build"
[ -e "$KDIR" ] || KDIR="/usr/src/kernels/$K"
echo "building for kernel $K"
for try in 1 2 3 4 5; do
  git clone -q https://github.com/frankcrawford/it87.git /tmp/it87 && break
  rm -rf /tmp/it87; sleep 15
done
cd /tmp/it87
for rev in ` + it87Revisions + `; do
  git checkout -q "$rev"
  make clean >/dev/null 2>&1 || true
  if make -j"$(nproc)" TARGET="$K" KERNEL_BUILD="$KDIR" >/tmp/build.log 2>&1; then echo "it87 $rev builds"; exit 0; fi
  echo "it87 $rev does not build: $(grep -m2 -iE 'error' /tmp/build.log)"
  echo "::warning::it87 $rev on $K: $(grep -m1 -iE 'error' /tmp/build.log)"
done
echo "::error::no it87 revision builds on kernel $K"
exit 1
`
}
