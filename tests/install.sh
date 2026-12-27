#!/usr/bin/env bash

set -Eeuo pipefail

repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
tmp_dir="$(mktemp -d)"
trap 'chmod -R u+w "$tmp_dir" 2>/dev/null || true; rm -rf "$tmp_dir"' EXIT

if [ "${EUID}" -eq 0 ]; then
  printf '%s\n' 'SKIP: installer integration test requires an unprivileged user'
  exit 0
fi

work_dir="$tmp_dir/repository"
home_dir="$tmp_dir/home"
bin_dir="$tmp_dir/bin"
mkdir -p "$home_dir" "$bin_dir"
mkdir "$work_dir"
if [ "$#" -gt 0 ]; then
  tar -xf "$1" -C "$work_dir"
else
  cp -a "$repo_dir/." "$work_dir"
fi

for command in getent id kmonad sudo systemctl modprobe udevadm; do
  cat > "$bin_dir/$command" <<'EOF'
#!/usr/bin/env bash
case "$(basename "$0")" in
  sudo) [[ $1 != usermod ]] || exit 1 ;;
  systemctl) [[ $* != *enable* && $* != *start* ]] || exit 1 ;;
  getent|modprobe|udevadm) exit 0 ;;
  id) printf '%s\n' 'input uinput' ;;
  kmonad) touch "$HOME/system-engine-used"; exit 1 ;;
esac
EOF
  chmod +x "$bin_dir/$command"
done
if [ "$#" -gt 0 ]; then
  printf '#!/bin/sh\nexit 1\n' > "$bin_dir/go"
  chmod +x "$bin_dir/go"
fi

HOME="$home_dir" \
XDG_CONFIG_HOME="$home_dir/.config" \
XDG_DATA_HOME="$home_dir/.local/share" \
GOMODCACHE="$tmp_dir/modcache" \
GOCACHE="$tmp_dir/gocache" \
GOFLAGS=-buildvcs=false \
KMONAD_DEVICE_MANAGER_VERSION=9.9.9 \
PATH="$bin_dir:$PATH" \
"$work_dir/install.sh"

manager="$home_dir/.local/bin/kmonad-device-manager"
[ -x "$manager" ] || { printf '%s\n' 'FAIL: installer did not create the manager binary' >&2; exit 1; }
[ "$("$manager" --version)" = "kmonad-device-manager ${2:-9.9.9}" ] \
  || { printf '%s\n' 'FAIL: installer did not inject the requested version' >&2; exit 1; }
mv "$work_dir" "$tmp_dir/discarded"
for asset in .config/systemd/user/kmonad-device-manager.service \
  .local/share/bash-completion/completions/kmonad-device-manager \
  .local/share/zsh/site-functions/_kmonad-device-manager \
  .config/fish/completions/kmonad-device-manager.fish \
  .local/share/man/man1/kmonad-device-manager.1; do
  test -s "$home_dir/$asset" || { echo "FAIL: missing installed $asset" >&2; exit 1; }
done
grep -Fxq 'ExecStart=/usr/bin/env %h/.local/bin/kmonad-device-manager' \
  "$home_dir/.config/systemd/user/kmonad-device-manager.service"
printf '%s\n' 'PASS: manager installation survives removal of its source directory'

if [ "$#" -gt 0 ]; then
  export HOME="$home_dir" XDG_CONFIG_HOME="$home_dir/.config" PATH="$bin_dir:$PATH"
  unset KMONAD_COMMAND KMONAD_CONFIG_DIR
  private=("$HOME"/.local/lib/kmonad-device-manager/engines/*/kmonad)
  test -x "${private[0]}"
  mkdir -p "$HOME/.config/kmonad"
  echo preserved > "$HOME/.config/kmonad/keep.kbd"
  "$manager" --doctor --json > "$tmp_dir/report" || true
  grep -Fq 'System KMonad: found on PATH, not selected' "$tmp_dir/report"
  grep -Fq 'KMonad: available (bundled)' "$tmp_dir/report"
  grep -Fq 'kmonad-device-manager/configs' "$HOME/.config/kmonad-device-manager/env"
  printf '#!/bin/sh\nexit 0\n' > "$tmp_dir/damaged"
  chmod +x "$tmp_dir/damaged"
  mv "$tmp_dir/damaged" "${private[0]}"
  for state in damaged missing; do
    if [[ $state == missing ]]; then rm "${private[0]}"; fi
    result=0
    timeout 5 "$manager" --json > "$tmp_dir/error" 2>&1 || result=$?
    test "$result" = 127
    grep -q engine_unavailable "$tmp_dir/error"
  done
  "$tmp_dir/discarded/uninstall.sh"
  test ! -e "$HOME/system-engine-used"
  test -x "$bin_dir/kmonad"
  test "$(cat "$HOME/.config/kmonad/keep.kbd")" = preserved
fi
