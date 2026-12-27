#!/usr/bin/env bash
set -euo pipefail
version=${1:?manager version}
binary=$(realpath "${2:?manager binary}")
out=$(realpath "${3:?output directory}")
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
DESTDIR="$work" "$(dirname "$0")/../stage.sh" "$binary"
cp -a "$(dirname "$binary")/../lib/kmonad-device-manager" "$work/usr/lib/"
mkdir -p "$work/DEBIAN"
cat > "$work/DEBIAN/control" <<EOF
Package: kmonad-device-manager
Version: $version-1
Architecture: amd64
Maintainer: KMonad Device Manager maintainers <lukelex@users.noreply.github.com>
Depends: libc6 (>= 2.41), libgmp10, libffi8, libnuma1, systemd, udev
Description: Supervise KMonad processes for connected keyboards
EOF
cat > "$work/DEBIAN/postinst" <<'EOF'
#!/bin/sh
set -e
systemd-sysusers /usr/lib/sysusers.d/kmonad-device-manager.conf
EOF
chmod 755 "$work/DEBIAN/postinst"
dpkg-deb --root-owner-group --build "$work" "$out/"
