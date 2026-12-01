#!/usr/bin/env bash
# Build the checked-out release commit as a non-root makepkg user.
set -euo pipefail
version=${1:?release version}
pacman -Syu --noconfirm --needed base-devel git go
useradd -m builder
dir=/home/builder/build
mkdir "$dir"
name=kmonad-device-manager
archive="$name-$version.tar.gz"
git -c safe.directory=/repo -C /repo archive --prefix="$name-$version/" \
  --format=tar.gz -o "$dir/$archive" HEAD
cp /repo/packaging/arch/PKGBUILD "$dir/"
cd "$dir"
hash=$(sha256sum "$archive")
sed -i "s/sha256sums=('SKIP')/sha256sums=('${hash%% *}')/" PKGBUILD
chown -R builder:builder "$dir"
# The runtime dependency is resolved in a different, clean install container.
runuser -u builder -- makepkg --nodeps
cp "$name-$version-"*-x86_64.pkg.tar.zst /out/
if ! compgen -G "/previous/$name-*.pkg.tar.zst" >/dev/null; then
  # Repackage the same staged layout with an older release number.
  sed -i 's/^pkgrel=.*/pkgrel=0.1/' PKGBUILD
  runuser -u builder -- makepkg --nodeps --repackage
  cp "$name-$version-0.1-x86_64.pkg.tar.zst" /previous/
fi
