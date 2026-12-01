#!/usr/bin/env bash
# Install vendor files into a package root without modifying the host.
set -euo pipefail
: "${DESTDIR:?set DESTDIR to the package root}"
binary=${1:?pass the built manager executable}
cd "$(dirname "$0")/.."
name=kmonad-device-manager
root=$DESTDIR/usr
install -Dm755 "$binary" "$root/bin/$name"
install -Dm644 "systemd/$name.service" "$root/lib/systemd/user/$name.service"
sed -i 's|^ExecStart=.*|ExecStart=/usr/bin/kmonad-device-manager|' "$root/lib/systemd/user/$name.service"
install -Dm644 "system/$name.sysusers" "$root/lib/sysusers.d/$name.conf"
install -Dm644 system/70-kmonad-uinput.rules "$root/lib/udev/rules.d/70-kmonad-uinput.rules"
install -Dm644 system/uinput.conf "$root/lib/modules-load.d/uinput.conf"
install -Dm644 "completions/$name.bash" "$root/share/bash-completion/completions/$name"
install -Dm644 "completions/_$name" "$root/share/zsh/site-functions/_$name"
install -Dm644 "completions/$name.fish" "$root/share/fish/vendor_completions.d/$name.fish"
install -Dm644 "docs/$name.1" "$root/share/man/man1/$name.1"
install -Dm644 LICENSE "$root/share/licenses/$name/LICENSE"
