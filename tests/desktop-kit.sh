#!/bin/bash
set -euo pipefail
[[ $(uname -s) == Darwin ]]
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
export HOME="$root/home with spaces" KMONAD_COMMAND=/usr/bin/true
mkdir -p "$HOME/Library/Application Support/kmonad" "$root/stubs"
config="$HOME/Library/Application Support/kmonad/keep.kbd"
echo preserved > "$config"
# Exercise the actual installer, plist and installed executable without
# registering a service in the hosted runner's GUI domain.
cat > "$root/stubs/launchctl" <<'EOF'
#!/bin/bash
set -eu
case "$1" in
  print) test -e "$HOME/registered" ;;
  bootout) rm "$HOME/registered" ;;
  bootstrap)
    test ! -e "$HOME/registered"
    test "$(plutil -extract ProgramArguments.0 raw "$3")" = "$HOME/.local/bin/kmonad-device-manager"
    if [[ -n ${KMONAD_COMMAND:-} ]]; then
      test "$(plutil -extract EnvironmentVariables.KMONAD_COMMAND raw "$3")" = "$KMONAD_COMMAND"
    elif plutil -extract EnvironmentVariables.KMONAD_COMMAND raw "$3"; then
      exit 1
    fi
    touch "$HOME/registered" ;;
  *) exit 2 ;;
esac
EOF
chmod +x "$root/stubs/launchctl"
export PATH="$root/stubs:$PATH"
bin="$HOME/.local/bin/kmonad-device-manager"
for version in previous "$1"; do
  (cd kits && shasum -a 256 -c *-"$version"-*.sha256)
  tar -xf kits/*-"$version"-*.tar.gz -C "$root"
  installer=("$root"/*-"$version"-*/install-macos.sh)
  if [[ $version != previous ]]; then unset KMONAD_COMMAND; fi
  "${installer[0]}"
  private=("$HOME"/.local/lib/kmonad-device-manager/engines/*/kmonad)
  "${private[0]}" --version
  test -e "$HOME/registered"
  test "$("$bin" --version --json | plutil -extract version raw -)" = "$version"
done
"${installer[0]}" uninstall
"${installer[0]}" uninstall
test ! -e "$HOME/registered"
test ! -e "$bin"
test ! -e "${private[0]}"
test ! -e "$HOME/Library/LaunchAgents/io.github.lukelex.kmonad-device-manager.plist"
test "$(cat "$config")" = preserved
