#!/usr/bin/env bash
# Run in Debian stable on the target architecture. Source is pinned by git ID.
set -euo pipefail
out=$(realpath "${1:?output directory}")
commit=$(cat "$(dirname "$0")/engine.lock")
apt-get update
apt-get install -y --no-install-recommends git ca-certificates ghc gcc libc6-dev \
  libghc-hinotify-dev libghc-cereal-dev libghc-lens-dev libghc-megaparsec-dev libghc-optparse-applicative-dev \
  libghc-resourcet-dev libghc-rio-dev libghc-unliftio-dev
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
git init -q
git fetch --depth=1 https://github.com/lukelex/kmonad.git "$commit"
git checkout --detach "$commit"
printf 'import Distribution.Simple\nmain = defaultMain\n' > Build.hs
runghc Build.hs configure --prefix=/usr
runghc Build.hs build -j2
strip -o "$out/kmonad" dist/build/kmonad/kmonad
cp LICENSE "$out/LICENSE"
"$out/kmonad" --version
