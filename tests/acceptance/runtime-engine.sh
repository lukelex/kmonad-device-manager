#!/usr/bin/env bash
# Run only against a temporary uinput keyboard. Optional F24 activity stays on the grabbed virtual device.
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
second=''
subscriber=''
cleanup() {
  code=$?
  if [[ -n $subscriber ]]; then kill "$subscriber" 2>/dev/null || true; wait "$subscriber" || true; fi
  if [[ -n $service ]]; then kill "$service" 2>/dev/null || true; wait "$service" || true; fi
  if [[ -n $second ]]; then kill "$second" 2>/dev/null || true; wait "$second" || true; fi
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
other=$KMONAD_CONFIG_DIR/second.kbd
second_digest=$(printf %s "$other" | sha256sum)
second_id=cfg_${second_digest:0:32}
export KDM_ENGINE_SETTINGS="{\"$id\":{\"persist\":true,\"statistics\":true},\"$second_id\":{\"control\":true}}"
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
(defsrc a f24)
(deflayer base a (layer-toggle held))
(deflayer nav b (layer-toggle held))
(deflayer held _ _)
KBD
# Keep the second virtual input alive with a private FIFO. Only select the
# node returned by UI_GET_SYSNAME, even if event numbers change on reconnect.
mkfifo "$work/lifetime"
exec 7<>"$work/lifetime"
connect_second() {
  : > "$work/sysname"
  "$work/keyboard" <&7 > "$work/sysname" &
  second=$!
  wait_for test -s "$work/sysname"
  local name path
  read -r name < "$work/sysname"
  [[ $name =~ ^input[0-9]+$ && $name != "$sysname" ]]
  local nodes=(/sys/devices/virtual/input/"$name"/event*)
  [[ ${#nodes[@]} == 1 && -d ${nodes[0]} ]]
  path=/dev/input/${nodes[0]##*/}
  wait_for test -r "$path"
  [[ $(cat "/sys/class/input/${path##*/}/device/name") == 'KDM isolated acceptance input' ]]
  sed -e "s|$device|$path|" -e 's/isolated acceptance output/second output/' "$config" > "$work/second"
  mv "$work/second" "$other"
}
second_ready() { "$manager" runtime status "$second_id" --json | jq -e '.termOffset == 0' >/dev/null; }
second_gone() { ! "$manager" runtime status "$second_id" --json >/dev/null; }
start() {
  "$manager" >> "$work/log" 2>&1 &
  service=$!
  wait_for streamed
  wait_for ready
}
streamed() { "$manager" snapshot --json | jq -e --arg id "$id" '.runtime[$id].base != null' >/dev/null; }
ready() { "$manager" runtime status "$id" --json | jq -e '.keyLock == "off"' >/dev/null; }
live() { "$manager" snapshot --json | jq -e --arg id "$id" '.runtime[$id].termOffset == -15 and .runtime[$id].base == "nav" and (.typing|length)>0' >/dev/null; }
connect_second
start
wait_for second_ready
"$manager" runtime layers "$id" --json | jq -e '.available_layers == ["base","nav","held"]'
for action in lock lock unlock unlock; do
  "$manager" runtime "$action" "$id" nav --json | jq -e --arg action "$action" '(.lockedLayers | index("nav") != null) == ($action == "lock")'
done
"$manager" runtime base "$id" nav --json | jq -e '.base == "nav"'
"$manager" runtime toggle-lock "$id" base --json | jq -e '.lockedLayers == ["base"]'
"$manager" runtime term "$id" -15 --json | jq -e '.termOffset == -15'
wait_for live
cursor=$("$manager" snapshot --json | jq -r .event_cursor.cursor)
"$manager" events subscribe --cursor "$cursor" --json > "$work/events" &
subscriber=$!
held() { "$manager" snapshot --json | jq -e --arg id "$id" '.runtime[$id].layers[0]=="held" and (.typing["demo.kbd"].daily_presses | add) >= 1' >/dev/null; }
released() { "$manager" snapshot --json | jq -e --arg id "$id" '(.runtime[$id].layers | index("held")) == null' >/dev/null; }
if [[ ${KMONAD_TEST_HELD:-} == 1 ]]; then
  printf '+ %s\n' "${device##*/}" >&"${INPUT[1]}"
  wait_for held
fi
# Disconnect one keyboard during a burst of edits to its peer.
kill "$second"
wait "$second" || true
second=''
for binding in c d e f g; do
  sed -i "s/(deflayer nav . /(deflayer nav $binding /" "$config"
done
wait_for second_gone
wait_for grep -q '"runtime":null' "$work/events"
kill "$subscriber"
wait "$subscriber" || true
subscriber=''
live
connect_second
wait_for second_ready
wait_for grep -q 'reloaded validated bindings' "$work/log"
if [[ ${KMONAD_TEST_HELD:-} == 1 ]]; then
  held
  printf -- '- %s\n' "${device##*/}" >&"${INPUT[1]}"
  wait_for released
fi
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
second_ready
"$manager" settings get "$id" --json | jq -e '.control_active and .persistence_active and .streaming and .statistics_active'
"$manager" settings export "$id" --json > "$work/preferences.json"
"$manager" settings import "$id" "$work/preferences.json" --json | jq -e '.override and .settings.persist'
"$manager" settings reset-state "$id" --json | jq -e '.settings.persist and .control_active'
"$manager" runtime status "$id" --json | jq -e '.base == "base" and .termOffset == 0'
second_ready
echo 'PASS: two virtual keyboards, hotplug, pinned engine control, status, statistics, reload, validation and persistence'
