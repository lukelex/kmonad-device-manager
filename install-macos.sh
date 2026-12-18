#!/bin/bash
set -euo pipefail

[[ $(uname -s) == Darwin && $EUID != 0 ]] || { echo 'Run as your logged-in macOS user.' >&2; exit 1; }
umask 077
label=io.github.lukelex.kmonad-device-manager
domain="gui/$UID"
agent="$HOME/Library/LaunchAgents/$label.plist"
bin="$HOME/.local/bin/kmonad-device-manager"
case "${1:-install}" in
  uninstall)
    if launchctl print "$domain/$label" >/dev/null 2>&1; then
      launchctl bootout "$domain/$label"
    fi
    rm -f "$agent" "$bin"
    exit 0
    ;;
  install) ;;
  *) echo "Usage: $0 [install|uninstall]" >&2; exit 2 ;;
esac

cd "$(dirname "$0")"
kmonad=$(command -v "${KMONAD_COMMAND:-kmonad}")
[[ $kmonad == /* && -x $kmonad ]] || { echo 'KMonad must be an executable at an absolute path.' >&2; exit 1; }
mkdir -p "${agent%/*}" "${bin%/*}" "$HOME/Library/Application Support/kmonad" "$HOME/Library/Logs"
tmp=$(mktemp -d "${bin%/*}/.kdm.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
if [[ -f go.mod ]]; then
  CGO_ENABLED=1 go build -trimpath -ldflags='-s -w' -o "$tmp/manager" ./cmd/kmonad-device-manager
else
  install -m 700 ./bin/kmonad-device-manager "$tmp/manager"
fi
"$tmp/manager" --version --json >/dev/null
plist="$tmp/agent.plist"
plutil -create xml1 "$plist"
plutil -insert Label -string "$label" "$plist"
plutil -insert ProgramArguments -json '[]' "$plist"
plutil -insert ProgramArguments.0 -string "$bin" "$plist"
plutil -insert EnvironmentVariables -json '{}' "$plist"
plutil -insert EnvironmentVariables.KMONAD_COMMAND -string "$kmonad" "$plist"
plutil -insert RunAtLoad -bool true "$plist"
plutil -insert KeepAlive -bool true "$plist"
plutil -insert ThrottleInterval -integer 10 "$plist"
plutil -insert StandardErrorPath -string "$HOME/Library/Logs/kmonad-device-manager.log" "$plist"
plutil -lint "$plist"
if launchctl print "$domain/$label" >/dev/null 2>&1; then
  launchctl bootout "$domain/$label"
fi
mv -f "$tmp/manager" "$bin"
mv -f "$plist" "$agent"
launchctl bootstrap "$domain" "$agent"
echo "Installed $bin. Check with: $bin --doctor"
