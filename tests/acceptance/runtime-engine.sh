#!/usr/bin/env bash
# Run only against a temporary uinput keyboard. No physical keyboard or keypresses.
set -euo pipefail
if [[ ${KMONAD_TEST_RUNTIME:-} != 1 || $# != 1 ]]; then
  echo 'Usage: KMONAD_TEST_RUNTIME=1 tests/acceptance/runtime-engine.sh /path/to/pinned/kmonad' >&2
  exit 2
fi
engine=$(realpath "$1")
cd "$(dirname "$0")/../.."
"$engine" --version | grep -F "$(cat packaging/engine.lock)"
work=$(mktemp -d)
manager=$work/manager
service=''
keyboard=''
cleanup() {
  code=$?
  if [[ -n $service ]]; then kill "$service" 2>/dev/null || true; wait "$service" || true; fi
  if [[ -n $keyboard ]]; then kill "$keyboard" 2>/dev/null || true; wait "$keyboard" || true; fi
  if [[ $code != 0 && -f $work/log ]]; then tail -40 "$work/log" >&2; fi
  rm -rf "$work"
}
trap cleanup EXIT
export XDG_RUNTIME_DIR=$work/run STATE_DIRECTORY=$work/state KMONAD_CONFIG_DIR=$work/config
export KMONAD_COMMAND=$engine KMONAD_POLL_INTERVAL=1
unset KDM_ENGINE_SETTINGS KDM_MOUSE_DEVICE KMONAD_LOG_FORMAT
mkdir -m 700 "$XDG_RUNTIME_DIR" "$STATE_DIRECTORY" "$KMONAD_CONFIG_DIR"
cc -Wall -Werror tests/acceptance/virtual-keyboard.c -o "$work/keyboard"
go build -o "$manager" ./cmd/kmonad-device-manager
coproc INPUT { exec "$work/keyboard"; }
keyboard=$INPUT_PID
read -r sysname <&"${INPUT[0]}"
[[ $sysname =~ ^input[0-9]+$ ]]
node=(/sys/devices/virtual/input/"$sysname"/event*)
[[ ${#node[@]} == 1 && -d ${node[0]} ]]
device=/dev/input/${node[0]##*/}
config=$KMONAD_CONFIG_DIR/demo.kbd
digest=$(printf %s "$config" | sha256sum)
id=cfg_${digest:0:32}
export KDM_ENGINE_SETTINGS="{\"$id\":{\"persist\":true,\"statistics\":true}}"
wait_for() {
  for _ in {1..100}; do
    if "$@" 2>/dev/null; then return 0; fi
    sleep 0.1
  done
  echo "Timed out: $*" >&2
  return 1
}
wait_for test -r "$device"
[[ $(cat "/sys/class/input/${device##*/}/device/name") == 'KDM isolated acceptance input' ]]
cat > "$config" <<KBD
(defcfg input (device-file "$device") output (uinput-sink "KDM isolated acceptance output"))
(defsrc a)
(deflayer base a)
(deflayer nav b)
KBD
start() {
  "$manager" >> "$work/log" 2>&1 &
  service=$!
  wait_for streamed
  wait_for ready
}
streamed() { "$manager" snapshot --json | jq -e --arg id "$id" '.runtime[$id].base != null' >/dev/null; }
ready() { "$manager" runtime status "$id" --json | jq -e '.keyLock == "off"' >/dev/null; }
live() { "$manager" snapshot --json | jq -e --arg id "$id" '.runtime[$id].termOffset == -15 and .runtime[$id].base == "nav" and (.typing|length)>0' >/dev/null; }
start
"$manager" runtime base "$id" nav --json | jq -e '.base == "nav"'
"$manager" runtime toggle-lock "$id" base --json | jq -e '.lockedLayers == ["base"]'
"$manager" runtime term "$id" -15 --json | jq -e '.termOffset == -15'
wait_for live
sed -i 's/(deflayer nav b)/(deflayer nav c)/' "$config"
wait_for grep -q 'reloaded validated bindings' "$work/log"
"$manager" runtime status "$id" --json | jq -e '.lockedLayers == ["base"]'
printf '\n(broken\n' >> "$config"
wait_for grep -q 'keeping the last known-good process' "$work/log"
live
sed -i '/^(broken/d' "$config"
kill "$service"
wait "$service"
service=''
start
wait_for live
"$manager" runtime status "$id" --json | jq -e '.lockedLayers == []'
echo 'PASS: pinned engine control, status, statistics, reload, validation and persistence'
