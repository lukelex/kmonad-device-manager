#!/bin/bash
set -euo pipefail
[[ $(uname -s) == Darwin && $EUID != 0 ]] || { echo 'Run as your logged-in macOS user.' >&2; exit 1; }
umask 077
root=/private/var/db/kdm-launch
label=io.github.lukelex.kdm-launch
plist="/Library/LaunchDaemons/$label.plist"
approved="$root/approved/$UID/session"
allowed="$root/allowed/$UID"
stop() {
  if launchctl print "system/$label" >/dev/null 2>&1; then
    sudo launchctl bootout "system/$label"
  fi
}
case "${1:-}" in
  install)
    kmonad=$(command -v "${KMONAD_COMMAND:-kmonad}")
    [[ $kmonad == /* && -f $kmonad && -x $kmonad ]] || exit 1
    cd "$(dirname "$0")"
    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    go build -trimpath -o "$tmp/kdm-launch" ./cmd/kdm-launch
    /usr/bin/codesign --verify --strict "$tmp/kdm-launch" || /usr/bin/codesign -s - "$tmp/kdm-launch"
    echo "$UID" > "$tmp/uid"
    plutil -create xml1 "$tmp/job.plist"
    plutil -insert Label -string "$label" "$tmp/job.plist"
    plutil -insert ProgramArguments -json '[]' "$tmp/job.plist"
    plutil -insert ProgramArguments.0 -string "$root/kdm-launch" "$tmp/job.plist"
    plutil -insert KeepAlive -bool true "$tmp/job.plist"
    plutil -insert StandardErrorPath -string /private/var/log/kdm-launch.log "$tmp/job.plist"
    plutil -lint "$tmp/job.plist"
    stop
    sudo install -d -o root -g wheel -m 755 "$root" "$root/allowed"
    sudo install -d -o root -g wheel -m 711 "$allowed"
    sudo install -d -o root -g wheel -m 700 "$root/approved" "$root/approved/$UID" "$approved"
    sudo install -o root -g wheel -m 755 "$tmp/kdm-launch" "$root/kdm-launch"
    sudo install -o root -g wheel -m 755 "$kmonad" "$root/kmonad"
    sudo install -o root -g wheel -m 600 "$tmp/uid" "$root/uid"
    sudo install -o root -g wheel -m 644 "$tmp/job.plist" "$plist"
    sudo launchctl bootstrap system "$plist"
    ;;
  approve)
    [[ -f ${2:-} && ${3:-} =~ ^[a-f0-9]{64}$ ]] || { echo "Usage: $0 approve FILE REVIEWED_SHA256" >&2; exit 2; }
    # Read as the caller. Check the private copy against the reviewed digest.
    staged=$(sudo mktemp "$approved/.stage.XXXXXXXX")
    trap 'sudo rm -f "$staged"' EXIT
    # shellcheck disable=SC2024 # The unprivileged shell must open the input.
    sudo tee "$staged" < "$2" >/dev/null
    actual=$(sudo shasum -a 256 "$staged")
    [[ ${actual%% *} == "$3" ]] || { echo 'Reviewed digest mismatch' >&2; exit 1; }
    sudo chmod 400 "$staged"
    sudo mv -f "$staged" "$approved/$3.kbd"
    sudo touch "$allowed/$3"
    ;;
  revoke)
    [[ ${2:-} =~ ^[a-f0-9]{64}$ ]] || exit 2
    sudo rm -f "$allowed/$2" "$approved/$2.kbd"
    sudo launchctl kickstart -k "system/$label"
    ;;
  uninstall)
    stop
    sudo rm -f "$plist" /private/var/run/kdm-launch.sock
    sudo rm -rf "$root"
    ;;
  *) echo "Usage: $0 install | approve FILE REVIEWED_SHA256 | revoke SHA256 | uninstall" >&2; exit 2 ;;
esac
