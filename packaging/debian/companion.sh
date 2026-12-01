#!/usr/bin/env bash
# Run in Debian stable. Build with Debian's Haskell libraries, without Hackage.
set -euo pipefail
out=$(realpath "${1:?output directory}")
source "$(dirname "$0")/companion.env"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
apt-get update
apt-get install -y --no-install-recommends ghc dpkg-dev ca-certificates curl gcc libc6-dev \
  libghc-cereal-dev libghc-lens-dev libghc-megaparsec-dev libghc-optparse-applicative-dev \
  libghc-resourcet-dev libghc-rio-dev libghc-unliftio-dev
url="https://codeload.github.com/kmonad/kmonad/tar.gz/refs/tags/$upstream"
curl --fail --location --retry 3 "$url" -o source.tar.gz
echo "$sha256  source.tar.gz" | sha256sum -c -
tar -xf source.tar.gz
cd "kmonad-$upstream"
printf 'import Distribution.Simple\nmain = defaultMain\n' > Build.hs
runghc Build.hs configure --prefix=/usr
runghc Build.hs build -j2
name=kmonad-device-manager-kmonad
install -Dm755 dist/build/kmonad/kmonad "pkg/usr/bin/kmonad"
strip pkg/usr/bin/kmonad
install -Dm644 LICENSE "pkg/usr/share/doc/$name/copyright"
printf '%s\nSHA-256: %s\n' "$url" "$sha256" > "pkg/usr/share/doc/$name/source"
mkdir -p debian pkg/DEBIAN
touch debian/control
depends=$(dpkg-shlibdeps -O pkg/usr/bin/kmonad)
cat > pkg/DEBIAN/control <<EOF
Package: $name
Version: $upstream-$revision
Architecture: amd64
Maintainer: KMonad Device Manager maintainers <lukelex@users.noreply.github.com>
Depends: ${depends#shlibs:Depends=}
Provides: kmonad (= $upstream)
Conflicts: kmonad
Description: Linux KMonad keyboard remapper for KMonad Device Manager
EOF
dpkg-deb --root-owner-group --build pkg "$out/"
