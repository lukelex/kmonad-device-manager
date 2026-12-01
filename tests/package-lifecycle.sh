#!/usr/bin/env bash
# Run only inside a disposable distribution container.
set -euo pipefail
name=kmonad-device-manager
version=${1:?expected manager version}
[[ -f /.dockerenv && -d /out && -d /previous ]] || {
  echo 'Run this test in a disposable Docker container with /out and /previous mounted.' >&2
  exit 2
}
useradd -m keyboard-user
if command -v pacman >/dev/null; then
  pacman -Syu --noconfirm
  candidate=(/out/"$name"-*.pkg.tar.zst)
  install_pkg() { pacman -U --noconfirm "$@"; }
  remove_pkg() { pacman -R --noconfirm "$name"; }
  previous=(/previous/*.pkg.tar.zst)
else
  apt-get update
  candidate=(/out/"${name}_"*.deb)
  companion=(/out/"$name"-kmonad_*.deb)
  install_pkg() { apt-get install -y --no-install-recommends "$@"; }
  candidate+=("${companion[@]}")
  remove_pkg() { apt-get purge -y "$name" "$name-kmonad"; }
  if ! compgen -G "/previous/${name}_*.deb" >/dev/null; then
    dpkg-deb -R "${candidate[0]}" /tmp/fixture
    sed -i "s/^Version:.*/Version: $version-0.1/" /tmp/fixture/DEBIAN/control
    dpkg-deb -b /tmp/fixture /previous/
  fi
  previous=(/previous/"${name}_"*.deb)
  if compgen -G "/previous/$name-kmonad_*.deb" >/dev/null; then
    previous+=(/previous/"$name"-kmonad_*.deb)
  else
    previous+=("${companion[@]}")
  fi
fi
install_pkg "${candidate[@]}"
check_install() {
  test "$("$name" --version)" = "$name $version"
  grep -Fxq "ExecStart=/usr/bin/$name" "/usr/lib/systemd/user/$name.service"
  getent group uinput >/dev/null
  for group in $(id -nG keyboard-user); do
    test "$group" != input && test "$group" != uinput || return 1
  done
  test "$(systemctl --global is-enabled "$name.service" || true)" = disabled
  kmonad --dry-run "$HOME/.config/kmonad/example.kbd"
}
mkdir -p "$HOME/.config/kmonad"
config="$HOME/.config/kmonad/example.kbd"
cat > "$config" <<'EOF'
(defcfg input (device-file "/dev/input/example") output (uinput-sink "example"))
(defsrc a)
(deflayer base a)
EOF
digest=$(sha256sum "$config")
check_install
remove_pkg
test ! -e "/usr/bin/$name"
install_pkg "${previous[@]}"
install_pkg "${candidate[@]}"
check_install
remove_pkg
test ! -e "/usr/bin/$name"
test ! -e "/usr/lib/systemd/user/$name.service"
test "$digest" = "$(sha256sum "$config")"
