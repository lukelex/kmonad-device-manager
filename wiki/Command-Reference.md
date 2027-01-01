# Command reference

`kmonad-device-manager` is both a long-running per-user service and a set of
one-shot inspection commands. The systemd user unit uses service mode; the
other commands are safe clients for diagnostics, status, completions, version
metadata, and help.

Every public invocation accepts `--json`. The option may appear before or after
the command selector. One-shot commands emit one JSON document. Service mode
emits JSON Lines to standard error so log consumers can process each event as
it occurs. Errors requested as JSON are objects with `error.code` and
`error.message` fields.

## Command index

| Command | Invocation | Purpose |
|---|---|---|
| [service](#service) | `kmonad-device-manager [--json]` | Run the foreground manager service. |
| [doctor](#doctor) | `kmonad-device-manager --doctor [--json]` | Check whether the system is ready to run configured keyboards. |
| [status](#status) | `kmonad-device-manager --status [--json]` | Show the authoritative runtime snapshot published by the manager. |
| [ps](#ps) | `kmonad-device-manager ps [--json]` | Show manager status using a process-list-style alias. |
| [devices](#devices) | `kmonad-device-manager devices [--tree] [--json]` | List known physical keyboard interfaces. |
| [manager](#manager) | `kmonad-device-manager manager get [--json]` | Read public manager metadata, limits, and capabilities. |
| [settings](#settings) | `kmonad-device-manager settings ACTION CONFIGURATION_ID [JSON\|FILE] [--json]` | Manage per-keyboard engine preferences. |
| [runtime](#runtime) | `kmonad-device-manager runtime ACTION CONFIGURATION_ID [VALUE] [--json]` | Inspect or control a running keyboard. |
| [snapshot](#snapshot) | `kmonad-device-manager snapshot [--json]` | Read one authoritative public manager-state snapshot. |
| [events](#events) | `kmonad-device-manager events subscribe [--after EVENT_ID --server SERVER_ID] [--json]` | Stream ordered public manager state-transition events. |
| [identify](#identify) | `kmonad-device-manager identify { start DEVICE_ID [--timeout SECONDS] \| status OPERATION_ID \| cancel OPERATION_ID } [--json]` | Run, inspect, or cancel a keyboard keypress identification session. |
| [inputscan](#inputscan) | `kmonad-device-manager inputscan { get DEVICE_ID \| probe DEVICE_ID TOKEN [--timeout SECONDS] \| status OPERATION_ID \| cancel OPERATION_ID } [--json]` | Scan a device's key capabilities or probe one named key. |
| [validate](#validate) | `kmonad-device-manager validate { model MODEL_FILE \| file KBD_FILE } [--json]` | Preview a manager-owned model or KMonad candidate without applying it. |
| [apply](#apply) | `kmonad-device-manager apply MODEL_FILE [--name NAME] [--id CONFIGURATION_ID --revision REVISION] [--idempotency-key KEY] [--json]` | Transactionally persist and activate a managed configuration model. |
| [config](#config) | `kmonad-device-manager config { list \| read EXTERNAL_CONFIGURATION_ID CONTENT_REVISION \| export CONFIGURATION_ID manager_rendered_kbd \| create MODEL_FILE --name NAME \| update CONFIGURATION_ID REVISION MODEL_FILE [--name NAME] \| enable CONFIGURATION_ID REVISION \| disable CONFIGURATION_ID REVISION \| delete CONFIGURATION_ID REVISION \| adopt EXTERNAL_CONFIGURATION_ID CONTENT_REVISION [--name NAME] } [--idempotency-key KEY] [--json]` | List or manage configurations while preserving external files as read-only. |
| [completion](#completion) | `kmonad-device-manager --completion SHELL [--json]` | Print an embedded shell-completion definition. |
| [version](#version) | `kmonad-device-manager --version [--json]` | Show the installed manager version. |
| [help](#help) | `kmonad-device-manager {-h\|--help} [--json]` | Show the complete command index and option reference. |
| [contextual help](#contextual-help) | `kmonad-device-manager help COMMAND [ACTION] [--json]` | Show focused help |
| [doctor alias](#doctor-alias) | `kmonad-device-manager doctor [--json]` | Check whether the system is ready to run configured keyboards. |
| [status alias](#status-alias) | `kmonad-device-manager status [--json]` | Show the authoritative runtime snapshot published by the manager. |
| [version alias](#version-alias) | `kmonad-device-manager version [--json]` | Show the installed manager version. |
| [completion alias](#completion-alias) | `kmonad-device-manager completion SHELL [--json]` | Print an embedded shell-completion definition. |
| [device list](#device-list) | `kmonad-device-manager device list [--tree] [--json]` | List known physical keyboard interfaces. |
| [device identify](#device-identify) | `kmonad-device-manager device identify DEVICE_ID [--timeout SECONDS] [--wait] [--json]` | Run, inspect, or cancel a keyboard keypress identification session. |
| [device scan](#device-scan) | `kmonad-device-manager device scan DEVICE_ID [--json]` | Scan a device's key capabilities or probe one named key. |
| [device probe](#device-probe) | `kmonad-device-manager device probe DEVICE_ID TOKEN [--timeout SECONDS] [--wait] [--json]` | Scan a device's key capabilities or probe one named key. |
| [config validate](#config-validate) | `kmonad-device-manager config validate { model MODEL_FILE \| file KBD_FILE } [--json]` | Preview a manager-owned model or KMonad candidate without applying it. |
| [config update](#config-update) | `kmonad-device-manager config update CONFIGURATION_ID MODEL_FILE --revision REVISION [--name NAME] [--idempotency-key KEY] [--json]` | Use a named revision for config update |
| [config enable](#config-enable) | `kmonad-device-manager config enable CONFIGURATION_ID --revision REVISION [--idempotency-key KEY] [--json]` | Use a named revision for config enable |
| [config disable](#config-disable) | `kmonad-device-manager config disable CONFIGURATION_ID --revision REVISION [--idempotency-key KEY] [--json]` | Use a named revision for config disable |
| [config delete](#config-delete) | `kmonad-device-manager config delete CONFIGURATION_ID --revision REVISION [--idempotency-key KEY] [--json]` | Use a named revision for config delete |
| [config read](#config-read) | `kmonad-device-manager config read CONFIGURATION_ID --revision REVISION [--json]` | Use a named revision for config read |
| [config adopt](#config-adopt) | `kmonad-device-manager config adopt CONFIGURATION_ID --revision REVISION [--name NAME] [--idempotency-key KEY] [--json]` | Use a named revision for config adopt |
| [events subscribe](#events-subscribe) | `kmonad-device-manager events subscribe --cursor CURSOR [--json]` | Resume after the snapshot or event cursor instead of supplying --after and --server |
| [config history](#config-history) | `kmonad-device-manager config history CONFIGURATION_ID [--json]` | Inspect the current model and up to 32 previous committed models, newest first |
| [config rollback](#config-rollback) | `kmonad-device-manager config rollback CONFIGURATION_ID --to TARGET --revision REVISION [--idempotency-key KEY] [--json]` | Restore a prior managed model as a new revision, preserving name and enablement |
| [operation list](#operation-list) | `kmonad-device-manager operation list [--json]` | List retained operations in update order. |
| [operation get](#operation-get) | `kmonad-device-manager operation get OPERATION_ID [--json]` | Inspect a retained operation. |
| [operation cancel](#operation-cancel) | `kmonad-device-manager operation cancel OPERATION_ID [--json]` | Cancel an active identification or input probe |
| [operation wait](#operation-wait) | `kmonad-device-manager operation wait OPERATION_ID [--timeout SECONDS] [--json]` | Wait for a terminal result without cancelling on timeout |
| [device get](#device-get) | `kmonad-device-manager device get DEVICE_ID [--json]` | Inspect one keyboard through the running manager. |
| [config get](#config-get) | `kmonad-device-manager config get CONFIGURATION_ID [--json]` | Inspect one external or managed configuration. |
| [config model](#config-model) | `kmonad-device-manager config model CONFIGURATION_ID [--json]` | Read the editable managed model |
| [config diff](#config-diff) | `kmonad-device-manager config diff CONFIGURATION_ID MODEL_FILE [--json]` | Compare the submitted device and behavior with an intact managed model without applying or validating |
| [watch](#watch) | `kmonad-device-manager watch [--json]` | Follow manager state until interrupted |

## Global output option

Use - for MODEL_FILE or KBD_FILE to read bounded standard input, e.g. kmonad-device-manager validate model - --json.

| Option | Description |
|---|---|
| `--json` | Emit machine-readable JSON. In service mode this selects one JSON log object per line. Every one-shot command emits one JSON document; JSON errors are written to standard error. |

Specifying `--json` more than once is a usage error.

## Service

```text
kmonad-device-manager [--json]
```

Service mode is selected when no one-shot command is present. It continuously
discovers `.kbd` files in the configured directory, waits for their input
devices, validates each configuration, and supervises one KMonad process per
available keyboard. It watches configuration and device directories while
retaining polling as a fallback. The process runs until `SIGINT` or `SIGTERM`;
this is the invocation used by the supplied systemd user unit.

On macOS and Windows, experimental shared supervision runs **one external or managed mapping**. Use `input (iokit-name)` or `input (iokit-name "Product")` on macOS,
`input (low-level-hook)` on Windows. Privileged macOS capture requires the
approved-snapshot broker. Multiple files conflict; an already running mapping
keeps its claim. `ps`, `manager get`, `snapshot`, `events`, `config list` and
`config read` work with shared capture. Other unsupported platforms exit 2.

### Options

| Option | Description |
|---|---|
| `--json` | Write operational logs as JSON Lines to standard error. Each object contains `time`, `event`, `message`, and event-specific fields. KMonad output is wrapped as `kmonad_stdout` or `kmonad_stderr` with an `output` field so raw child text cannot corrupt the stream. This is equivalent to setting `KMONAD_LOG_FORMAT=json` for the invocation. |

### Examples

```sh
kmonad-device-manager
kmonad-device-manager --json
```

## Doctor

```text
kmonad-device-manager --doctor [--json]
```

Doctor checks the active backend, KMonad availability, manager settings, on Linux membership in the
`input` and `uinput` groups, the `uinput` kernel module and device access,
configuration-directory security, configured input availability, KMonad
dry-run parsing, and user-service state. A disconnected configured
keyboard is a waiting condition rather than a required setup failure. The exit
status is the number of failed required checks, capped at 255. On an unsupported
platform backend, it emits one `platform_unsupported` diagnostic with the
detected platform/backend pair without attempting Linux-specific checks.

### Options

| Option | Description |
|---|---|
| `--json` | Return `command`, `config_dir`, `healthy`, `failures`, `waiting`, and `checks`. Each check is a Diagnostic with stable `id`, `severity` (`ok`, `temporary`, `warning`, or `error`), `reason_code`, `summary`, `remediation`, and optional `resource`. JSON never contains ANSI color escapes. |

### Examples

```sh
kmonad-device-manager --doctor
kmonad-device-manager --doctor --json
```

## Status

```text
kmonad-device-manager --status [--json]
```

Status reads the manager's atomically published runtime snapshot and verifies
that its PID and process start time identify the currently running manager. It
reports every known configuration with state, detailed device availability and
reason codes, process health, process identity, retry timing, and failure
context. Availability is `connected`, `disconnected`, `inaccessible`,
`unsupported`, or `conflicting`. Exit status 3 means that the manager is not
running; stale status data is never presented as live state.

### Options

| Option | Description |
|---|---|
| `--json` | Return the complete status document with manager identity, update time, configuration directory, and configuration records. Each record includes `availability`, `availability_reason_code`, and `reason_code`. Errors are JSON objects on standard error. |

### Examples

```sh
kmonad-device-manager --status
kmonad-device-manager --status --json
```

## Ps

```text
kmonad-device-manager ps [--json]
```

`ps` is a process-list-style alias for `--status`. It reads and verifies the
same snapshot and has identical fields, output behavior, and exit statuses.

### Options

| Option | Description |
|---|---|
| `--json` | Emit the same status document as `--status --json`; errors are JSON objects on standard error. |

### Examples

```sh
kmonad-device-manager ps
kmonad-device-manager ps --json
```

## Devices

```text
kmonad-device-manager devices [--tree] [--json]
```

List keyboard interfaces. On macOS and Windows, experimental read-only
inventory lists present interfaces only. Connected interfaces can be used for
observation, not individual mapping. IDs may change after reconnect. `--tree` lists standalone leaves when USB ancestry is unknown.
On Linux, the list includes known disconnected devices. The command does not
require the manager service to be running. It reports opaque manager device IDs,
display name, vendor, product, serial when available, availability, identity
stability, and a reason code; it never prints platform input paths. Availability
is `connected`, `disconnected`, `inaccessible`, `unsupported`, or `conflicting`.

### Options

| Option | Description |
|---|---|
| `--json` | Return a `devices` array. Each item has an opaque `id`, display metadata, `availability`, `identity_stability`, `configured_by`, `runtime_conflict`, and `reason_code`. Errors are JSON objects on standard error. |
| `--tree` | Group keyboards by USB parent. Linux also includes active USB interfaces without keyboard inputs. Inputs without known USB ancestry stand alone. With `--json`, return a `parents` array with nested `interfaces` and `keyboards`. Use the leaf ID for observation or Linux mapping. |

### Examples

```sh
kmonad-device-manager devices
kmonad-device-manager devices --json
kmonad-device-manager devices --tree --json
```

Exit status: `0` on success, `1` on discovery or output failure, `2` for invalid usage or unsupported platform.

## Manager

```text
kmonad-device-manager manager get [--json]
```

Read public metadata from the running manager without refreshing device
inventory or altering configuration state. The response identifies the API and
manager versions, KMonad version/compatibility, platform/backend versions, manager instance, current revision and
event cursor, public request/retention limits, capability availability, and
operational health. It never includes filesystem paths, device nodes, process
identifiers, or cgroup details.

### Options

| Option | Description |
|---|---|
| `--json` | Return `api_versions`, `manager_version`, `server_id`, `platform`, `platform_version`, `backend`, `backend_version`, `kmonad`, `state_revision`, `event_cursor`, `limits`, `capabilities`, `limitations`, and `health`. `capabilities` reports per-device mapping and the supported `device_file` input target; `limitations` lists stable feature boundaries. `kmonad.source` identifies the selected engine (`bundled`, `system` or `override`). `kmonad` reports bounded startup version detection and current executable availability, without exposing its path. Errors are JSON objects on standard error. |

### Examples

```sh
kmonad-device-manager manager get
kmonad-device-manager manager get --json
```

The command exits 0 after a successful manager response, 1 if the manager is
unavailable or rejects the request, and 2 for invalid arguments.

## Snapshot

```text
kmonad-device-manager snapshot [--json]
```

Read one coherent public-state view from the running manager. The snapshot
contains connected and known-disconnected devices, managed and read-only
external configurations, retained operations, public diagnostics, manager health, a monotonic
state revision, and a resumable event cursor. It does not expose process IDs, filesystem paths, or device
nodes, and API/CLI failure does not affect reconciliation.

With `KDM_ENGINE_SETTINGS` statistics enabled, `watch -n 1 kmonad-device-manager snapshot`
shows a rolling speedometer, best WPM, daily activity and layer use. JSON
includes the optional `typing` object keyed by configuration name.

### Options

| Option | Description |
|---|---|
| `--json` | Return `state_revision`, `event_cursor`, `devices`, `configurations`, `operations`, `diagnostics`, and `health`. `event_cursor` identifies the manager instance and latest event for safe event resumption. Each Diagnostic has stable ID, severity, reason code, summary, remediation, and optional resource. `health` includes stable reason data, last progress time when available, counters, and metrics/status availability. Errors are JSON objects on standard error. |

### Examples

```sh
kmonad-device-manager snapshot
kmonad-device-manager snapshot --json
```

The command exits 0 after a successful manager response, 1 if the manager is
unavailable or rejects the request, and 2 for invalid arguments.

## Events

```text
kmonad-device-manager events subscribe [--after EVENT_ID --server SERVER_ID] [--json]
```

Stream ordered public state-transition events from the running manager.
Supply both cursor options to resume or omit both for live events only. With
`--after`, retained events newer than `EVENT_ID` are replayed before live
events. Pair a resumed cursor with the snapshot `event_cursor.server_id` using
`--server`; a manager restart, expired/future cursor, or slow client produces
`manager.resync_required` and ends the stream. Fetch `snapshot` and subscribe
again. The stream cannot block or control reconciliation.

### Arguments

| Argument | Description |
|---|---|
| `EVENT_ID` | Optional non-negative event sequence from a prior stream; used with `--after`. |
| `SERVER_ID` | Server ID from `snapshot` `event_cursor`; used with `--server` when resuming. |

### Options

| Option | Description |
|---|---|
| `--after EVENT_ID` | Replay retained events with IDs greater than this value before following live events. |
| `--server SERVER_ID` | Require this snapshot `event_cursor.server_id` when resuming with `--after`. |
| `--json` | Write one public Event JSON object per line until the stream ends or a resynchronization event arrives. Errors are JSON objects on standard error. |

### Examples

```sh
kmonad-device-manager events subscribe --json
kmonad-device-manager events subscribe --after 42 --server srv_0123 --json
```

The command exits 0 after a normal stream close or `manager.resync_required`,
1 if the manager is unavailable or rejects the request, and 2 for invalid
arguments.

## Identify

On desktop shared backends, identify and inputscan probe temporarily pause the
shared mapping. Only one interactive observation may run at once. macOS needs
an IOKit-enabled build and Input Monitoring. Windows requires a Raw Input
interface. Scans need a readable HID descriptor; missing capabilities return
an error rather than a guessed layout.


```text
kmonad-device-manager identify { start DEVICE_ID [--timeout SECONDS] | status OPERATION_ID | cancel OPERATION_ID } [--json]
kmonad-device-manager identify start DEVICE_ID [--timeout SECONDS] [--json]
kmonad-device-manager identify status OPERATION_ID [--json]
kmonad-device-manager identify cancel OPERATION_ID [--json]
```

Ask the running manager to wait for a keypress from an opaque `DEVICE_ID`
reported by `devices`. To account for KMonad's input grab, the manager pauses
the selected per-device mapping or the entire shared mapping, even if it
targets another product. It restores the mapping after success, timeout,
cancellation, or hotplug.
Only one identification session may run at once.

### Arguments

| Argument | Description |
|---|---|
| `DEVICE_ID` | Opaque device ID from `devices`; required by `start`. |
| `OPERATION_ID` | Opaque operation ID returned by `start`; required by `status` and `cancel`. |

### Options

| Option | Description |
|---|---|
| `--timeout SECONDS` | `start` only. Wait from 1 through 30 seconds; default: 15 seconds. |
| `--json` | Return an `operation` object with ID, state, resource, timestamps, `reason_code`, and `reason`. Errors are JSON objects on standard error. |

### Examples

```sh
kmonad-device-manager identify start dev_0123 --timeout 10
kmonad-device-manager identify status op_0123 --json
kmonad-device-manager identify cancel op_0123
```

`start`, `status`, and `cancel` exit 0 after a successful manager API response,
even if a returned operation has a terminal `failed`, `cancelled`, or `succeeded`
state. They exit 1 when the manager is unavailable or rejects the request, and
2 for invalid command arguments.

## Inputscan

```text
kmonad-device-manager inputscan { get DEVICE_ID | probe DEVICE_ID TOKEN [--timeout SECONDS] | status OPERATION_ID | cancel OPERATION_ID } [--json]
kmonad-device-manager inputscan get DEVICE_ID [--json]
kmonad-device-manager inputscan probe DEVICE_ID TOKEN [--timeout SECONDS] [--json]
kmonad-device-manager inputscan status OPERATION_ID [--json]
kmonad-device-manager inputscan cancel OPERATION_ID [--json]
```

Read-only, capability-gated evidence about what one connected input device can
emit. `get` asks the running manager to read the device node's key capability
array (`EVIOCGBIT(EV_KEY)`) and return the versioned KMonad token set those
codes translate to under `token_namespace` `kmonad-v1`. This records facts only:
it never infers a layout, product, or geometry, and it never changes a mapping.
The node is opened read-only; no input event is consumed or intercepted, and no
idempotency key or configuration revision applies to this read.

`probe` starts a bounded single-key observation session like `identify start`:
the manager pauses the selected per-device mapping or the entire shared
mapping, even if it targets another product. It waits for
one keypress of the named `kmonad-v1` `TOKEN` (for example `102nd`), and
restores the configuration after success, timeout, cancellation, or hotplug.
Only one probe session may run at once.
`TOKEN` values that are not in the `kmonad-v1` vocabulary are rejected with
`invalid_request`.

Each scan reports a per-device `generation` that starts at 1 and is bumped when
the device is seen again under a different resolved node identity (for example
after a re-plug); `digest` is a deterministic `sha256:` fingerprint of the
sorted token set within `kmonad-v1`, and `observed_at` is always fresh. The
generation counter lives in manager memory and resets when the manager
restarts.

### Arguments

| Argument | Description |
|---|---|
| `DEVICE_ID` | Opaque device ID from `devices`; required by `get` and `probe`. |
| `TOKEN` | `kmonad-v1` key token to probe, for example `102nd`; required by `probe`. |
| `OPERATION_ID` | Opaque operation ID returned by `probe`; required by `status` and `cancel`. |

### Options

| Option | Description |
|---|---|
| `--timeout SECONDS` | `probe` only. Wait from 1 through 30 seconds; default: 15 seconds. |
| `--json` | `get` returns an input scan object with `device_id`, `token_namespace`, sorted `keys`, `unmapped_count`, `generation`, `digest`, and `observed_at`. `probe`, `status`, and `cancel` return an `operation` object with ID, kind, state, resource, timestamps, `reason_code`, and `reason`, like `identify`. Errors are JSON objects on standard error. |

### Examples

```sh
kmonad-device-manager inputscan get dev_0123 --json
kmonad-device-manager inputscan probe dev_0123 102nd --timeout 10
kmonad-device-manager inputscan status op_0123 --json
kmonad-device-manager inputscan cancel op_0123
```

`get`, `probe`, `status`, and `cancel` exit 0 after a successful manager API
response, even if a returned operation has a terminal `failed`, `cancelled`, or
`succeeded` state. They exit 1 when the manager is unavailable or rejects the
request, and 2 for invalid command arguments.

## Validate

For validate, apply and config on macOS and Windows, device_id must explicitly
select scope:all (every keyboard) or, on macOS, scope:product:NAME (every
keyboard with the exact product name). A physical ID cannot select a shared
mapping. Adoption requires the same native input and default output with
no extra defcfg settings. Example model:

```json
{"device_id":"scope:all","behavior":"(defsrc a b) (deflayer base b a)"}
```

```text
kmonad-device-manager validate { model MODEL_FILE | file KBD_FILE } [--json]
kmonad-device-manager validate model MODEL_FILE [--json]
kmonad-device-manager validate file KBD_FILE [--json]
```

Ask the running manager to validate one candidate without applying it. `model`
reads a JSON object containing `device_id` and `behavior`; the manager renders
the native input target and the platform-owned output. `behavior` must
contain only KMonad behavior: it cannot declare `defcfg`, `device-file`, or an
output sink. `file` reads KMonad candidate text directly.
The manager checks size, device availability and conflicts, validates an
immutable snapshot in its runtime directory with `kmonad --dry-run`, then
removes the snapshot. It never writes the watched configuration directory or
changes a running mapping.

### Arguments

| Argument | Description |
|---|---|
| `MODEL_FILE` | JSON model containing `device_id` and `behavior`; required by `model`. |
| `KBD_FILE` | KMonad candidate text; required by `file`. |

### Options

| Option | Description |
|---|---|
| `--json` | Return a `validation` object with `outcome`, `reason_code`, `reason`, and structured `diagnostics`. Model results also include a `candidate_digest` for the exact submitted behavior. A rejected diagnostic may contain an optional `submitted_behavior` location with 1-based, half-open coordinates in that behavior; absent or unknown locations are unmapped. Errors are JSON objects on standard error. |

### Examples

```sh
kmonad-device-manager validate model candidate.json --json
kmonad-device-manager validate file candidate.kbd
```

Exit 0 on success, 1 on blocked or rejected validation, unsuccessful mutation (including rollback), or runtime error, and 2 on invalid arguments. Completed results remain on stdout.

## Apply
Apply is shorthand for config create or config update. Retry with the original command to preserve the idempotency key binding.

```text
kmonad-device-manager apply MODEL_FILE [--name NAME] [--id CONFIGURATION_ID --revision REVISION] [--idempotency-key KEY] [--json]
```

Read a JSON managed model containing `device_id` and `behavior`, then ask the
running manager to resolve the private input and platform-owned output,
revalidate it, and write an immutable revision under its
manager-owned state directory, and activate only that mapping. The command
never writes the external watched configuration directory. A new configuration
requires `--name`; an update requires both `--id` and its current `--revision`
so a concurrent edit cannot be overwritten. Activation is confirmed only after
KMonad starts, joins its cgroup, and passes the manager ownership and health
check. If an update fails activation, the manager stops the unconfirmed
replacement, restores the prior immutable revision, and reports `rolled_back`
only when that known-good mapping passes its health check again. A failed new
configuration create removes its metadata rather than leaving an unconfirmed
mapping.

### Arguments

| Argument | Description |
|---|---|
| `MODEL_FILE` | JSON managed model containing `device_id` and `behavior`. |
| `NAME` | Display name required for a new configuration. |
| `CONFIGURATION_ID` | Opaque managed configuration ID to update. |
| `REVISION` | Current positive revision required for an update. |

### Options

| Option | Description |
|---|---|
| `--name NAME` | Set a new configuration's display name, or rename an existing configuration. |
| `--id CONFIGURATION_ID` | Select the existing managed configuration to update. |
| `--revision REVISION` | Require the current revision for an update; a stale revision is rejected. |
| `--idempotency-key KEY` | Reuse an opaque key of 1–128 bytes to recover the same operation after a lost response or manager restart; a different request with the same key fails. When omitted, the CLI generates a fresh key. |
| `--json` | Return an `operation` with state, reason code, reason, resource, `configuration_revision` for the next update, and final validation result. Errors are JSON objects on standard error. |

### Examples

```sh
kmonad-device-manager apply laptop.json --name 'Laptop keyboard' --json
kmonad-device-manager apply laptop.json --id cfg_0123 --revision 1 --json
kmonad-device-manager apply laptop.json --name 'Laptop keyboard' --idempotency-key create-laptop-1 --json
```

Exit 0 on success, 1 on blocked or rejected validation, unsuccessful mutation (including rollback), or runtime error, and 2 on invalid arguments. Completed results remain on stdout.

## Config

```text
kmonad-device-manager config { list | read EXTERNAL_CONFIGURATION_ID CONTENT_REVISION | export CONFIGURATION_ID manager_rendered_kbd | create MODEL_FILE --name NAME | update CONFIGURATION_ID REVISION MODEL_FILE [--name NAME] | enable CONFIGURATION_ID REVISION | disable CONFIGURATION_ID REVISION | delete CONFIGURATION_ID REVISION | adopt EXTERNAL_CONFIGURATION_ID CONTENT_REVISION [--name NAME] } [--idempotency-key KEY] [--json]
```

`list` inventories manager-owned and external configurations without exposing
platform paths. Text output from config list includes enabled state, desired and active revisions, and the external content revision when available.
`read` retrieves external UTF-8 source only after matching its
content revision; it does not adopt, import, or grant edit permission. `export`
returns only the stored manager-rendered managed `.kbd` artifact, bound to this
manager's keyboard input and output rather than a portable profile. Both
are same-user API reads; without `--json` they print content to standard output.
The inventory reports the durable desired revision separately from the
last health-confirmed active revision, the current runtime/retry state, and the
most recent retained operation. External `.kbd` files are read-only unless `adopt` can
losslessly represent one canonical native `defcfg` input and output. Adoption rejects a stale content revision and
never rewrites the source file, requires unchanged source bytes through managed
activation, and hands supervision to the new managed configuration only after
validation and activation confirmation. `create` and `update` use the same transactional validation,
activation confirmation, and rollback behavior as `apply`. `enable` preserves
the configuration's desired state so it starts or recovers automatically when
the selected keyboard reconnects. `disable` stops only that configuration while
retaining its immutable revision. `delete` stops that configuration and removes
its manager-owned revisions. Each mutation requires the current revision
returned as `configuration_revision` by the prior operation, preventing
concurrent overwrites. A manager-owned revision changed outside the manager is
listed as failed and cannot be silently overwritten.

### Arguments

| Argument | Description |
|---|---|
| `MODEL_FILE` | JSON managed model containing `device_id` and `behavior`; required by `create` and `update`. |
| `NAME` | Display name required by `create` and optional for `update`. |
| `CONFIGURATION_ID` | Opaque ID returned by `create`; required by `update`, `enable`, `disable`, and `delete`. |
| `EXTERNAL_CONFIGURATION_ID` | Opaque external ID returned by `list`; required by `adopt`. |
| `CONTENT_REVISION` | Positive, content-derived external revision from `list` required by `read` and `adopt`; not a sequence number. |
| `manager_rendered_kbd` | Explicit managed export format. Other formats are unsupported. |
| `REVISION` | Current positive configuration revision required by `update`, `enable`, `disable`, and `delete`. |

### Options

| Option | Description |
|---|---|
| `--name NAME` | Required by `create` and optional on `update` or `adopt`; sets the managed display name. |
| `--idempotency-key KEY` | For mutations only, supply a 1–128-byte opaque key to recover the original operation after a lost response; a different method or payload returns `idempotency_conflict`. Omission generates a fresh key. |
| `--json` | `list` returns `configurations` with external `content_revision`, ownership, desired and active revisions, runtime state, and `last_operation`. `read` returns `configuration_id`, `ownership`, `content_revision`, SHA-256 `digest`, and `content`; `export` returns `configuration_id`, `revision`, `format`, `digest`, and `content`. Mutations return an `operation` with state, reason code, reason, resource, and `configuration_revision`. Errors are JSON objects on standard error. |

### Examples

```sh
kmonad-device-manager config list --json
kmonad-device-manager config read cfg_external 12345 --json
kmonad-device-manager config export cfg_managed manager_rendered_kbd --json
kmonad-device-manager config adopt cfg_0123 12345 --name 'Imported keyboard' --json
kmonad-device-manager config create laptop.json --name 'Laptop keyboard' --json
kmonad-device-manager config create laptop.json --name 'Laptop keyboard' --idempotency-key create-laptop-1 --json
kmonad-device-manager config update cfg_0123 1 laptop.json --json
kmonad-device-manager config enable cfg_0123 2 --json
kmonad-device-manager config disable cfg_0123 3 --json
kmonad-device-manager config delete cfg_0123 4 --json
```

Exit 0 on success, 1 on blocked or rejected validation, unsuccessful mutation (including rollback), or runtime error, and 2 on invalid arguments. Completed results remain on stdout.

## Completion

```text
kmonad-device-manager --completion SHELL [--json]
```

Completion prints the definition embedded in the installed executable. This
keeps generated completions aligned with the exact installed version without
requiring access to the source tree.

### Arguments

| Argument | Description |
|---|---|
| `SHELL` | Required target shell. Supported values are `bash`, `zsh`, and `fish`. Any other value is a usage error. |

### Options

| Option | Description |
|---|---|
| `--json` | Return `shell` and `completion`. `completion` contains the complete definition as a JSON string rather than printing executable shell syntax directly. |

### Examples

```sh
source <(kmonad-device-manager --completion bash)
kmonad-device-manager --completion zsh > ~/.zfunc/_kmonad-device-manager
kmonad-device-manager --completion fish --json
```

## Version

```text
kmonad-device-manager --version [--json]
```

Version prints the value injected at build time. Release binaries report their
release version; development builds without an injected version report `dev`.

### Options

| Option | Description |
|---|---|
| `--json` | Return `program` and `version` fields. |

### Examples

```sh
kmonad-device-manager --version
kmonad-device-manager --version --json
```

## Help

```text
kmonad-device-manager {-h|--help} [--json]
```

Help prints the complete in-program command index. It includes every public
invocation, argument, option, output contract, example, and exit status. It is
designed to carry the same command information as this Wiki page and the man
page.

### Options

| Option | Description |
|---|---|
| `-h`, `--help` | Select the help command. The two spellings are equivalent. |
| `--json` | Return structured help metadata with `program`, `summary`, `usage`, `commands`, `exit_status`, and `further_help`. Each command contains its arguments, options, JSON contract, and examples. |

### Examples

```sh
kmonad-device-manager --help
kmonad-device-manager --help --json
```

<!-- Generated commands -->
## Settings

`kmonad-device-manager settings ACTION CONFIGURATION_ID [JSON|FILE] [--json]`

Changes to a running keyboard require a validated restart; failed activation restores previous preferences. Stopped keyboards use saved settings on next start. Built-in Linux focus tracking uses SWAYSOCK or I3SOCK; mouse movement requires KDM_MOUSE_DEVICE in the service environment. A trusted reporter in KDM_ENGINE_SETTINGS takes precedence. Exit 0 for a successful read or save, 1 on request failure, 2 for invalid arguments.

- `ACTION`: get reads preferences, set replaces them, reset restores service defaults, reset-state clears saved base and offset (restarts an active persistent mapping), export prints preferences as JSON, import replaces them from FILE.
- `CONFIGURATION_ID`: Opaque ID from config list.
- `FILE`: Local JSON preferences file for import, up to 16 KiB plus a trailing newline. Paths stay on the client.
- `JSON`: Required only for set. JSON object with optional booleans control (request a compatible control pipe), persist (remember base and tapping-term offset), statistics (collect typing activity), apps (app ID or title alias to layer object) mouse_layer (movement layer name), mouse_timeout_ms (1–60000, 0 uses 800 ms) and titles (ordered app, pattern, alias objects; first matching title glob selects an apps alias). Timeout and title options require the built-in reporter. Omitted values are false or empty; bundled control is always available.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns settings, override, reporter_configured, detected engine_features and active control, stream, persistence, statistics and reporter flags. Export returns only the portable settings object. JSON errors go to stderr.

```sh
kmonad-device-manager settings get cfg_0123 --json
kmonad-device-manager settings set cfg_0123 '{"statistics":true,"persist":true}'
kmonad-device-manager settings set cfg_0123 '{"apps":{"firefox":"browser"},"mouse_layer":"pointer"}'
kmonad-device-manager settings set cfg_0123 '{"apps":{"docs":"reading"},"titles":[{"app":"firefox","pattern":"*Docs*","alias":"docs"}],"mouse_layer":"pointer","mouse_timeout_ms":1200}'
kmonad-device-manager settings reset cfg_0123
kmonad-device-manager settings reset-state cfg_0123 --json
kmonad-device-manager settings export cfg_0123 --json > preferences.json
kmonad-device-manager settings import cfg_0123 preferences.json
```

## Runtime

`kmonad-device-manager runtime ACTION CONFIGURATION_ID [VALUE] [--json]`

Bundled direct Linux, macOS and Windows engines support runtime control. The privileged macOS broker does not expose control. For compatible system engines set control:true in KDM_ENGINE_SETTINGS for the layout. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments. Check status before retrying a timed-out toggle.

- `ACTION`: status reads state; layers lists top-level deflayer names from the validated snapshot; base sets the fallback layer; lock and unlock check and conditionally toggle a layer lock; toggle-lock inverts it; term sets a tapping-term offset.
- `CONFIGURATION_ID`: Opaque ID from config list.
- `VALUE`: Omit for status or layers. Layer name for base, lock, unlock or toggle-lock; integer milliseconds from -60000 to 60000 for term (0 resets).
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns base, layers, lockedLayers, keyLock, recording and termOffset. The layers action also returns available_layers; unsupported snapshot syntax returns an error. JSON errors go to stderr.

```sh
kmonad-device-manager runtime status cfg_0123 --json
kmonad-device-manager runtime layers cfg_0123 --json
kmonad-device-manager runtime lock cfg_0123 nav
kmonad-device-manager runtime unlock cfg_0123 nav
kmonad-device-manager runtime base cfg_0123 gaming
kmonad-device-manager runtime toggle-lock cfg_0123 nav
kmonad-device-manager runtime term cfg_0123 -15
```

## Contextual help

`kmonad-device-manager help COMMAND [ACTION] [--json]`

Show focused help. COMMAND [ACTION] --help is equivalent. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `COMMAND`: Command or resource name.
- `ACTION`: Optional action within the resource.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns the matching command metadata and exit statuses. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager help config update --json
```

## Doctor alias

`kmonad-device-manager doctor [--json]`

Check the active backend, KMonad availability, manager settings, Linux input/uinput permissions and groups where applicable, configuration security, configured device availability, KMonad dry-run parsing, and user-service state. Unsupported platform backends produce a platform_unsupported diagnostic that identifies the detected platform and backend. Disconnected configured keyboards are waiting conditions; required setup failures produce a nonzero exit status.

- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns command, config_dir, healthy, failures, waiting, and checks. Every check is a Diagnostic with stable ID, severity, reason_code, summary, remediation, and an optional affected resource.

```sh
kmonad-device-manager doctor
kmonad-device-manager doctor --json
```

## Status alias

`kmonad-device-manager status [--json]`

Verify that the status file belongs to the currently running manager, then report every known configuration with connection, health, process, retry, and failure details. Exit status 3 means the manager is not running.

- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns the complete status document, including manager identity, update time, configuration directory, and configuration records. Errors are emitted as JSON error objects on standard error.

```sh
kmonad-device-manager status
kmonad-device-manager status --json
```

## Version alias

`kmonad-device-manager version [--json]`

Print the version injected at build time. Development builds that did not receive a release version report dev.

- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns program and version fields.

```sh
kmonad-device-manager version
kmonad-device-manager version --json
```

## Completion alias

`kmonad-device-manager completion SHELL [--json]`

Return the completion definition embedded in this exact executable, allowing completions to match the installed version without locating repository files.

- `SHELL`: Required completion target: bash, zsh, or fish.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns shell and completion fields. The completion field contains the full definition as a JSON string.

```sh
kmonad-device-manager completion fish --json
```

## Device list

`kmonad-device-manager device list [--tree] [--json]`

List keyboard interfaces without a running service. Linux includes known disconnected devices. On macOS and Windows, experimental read-only inventory lists present interfaces only. Connected means observable, not individually mappable. IDs may change after reconnect. --tree lists standalone keyboards when USB ancestry is unknown. Device IDs are opaque; platform paths are never displayed. Exit 0 on success, 1 on discovery or output failure, 2 on invalid usage or unsupported platform.

- `--tree`: Show present keyboards grouped by physical USB parent, including USB interfaces with no keyboard input. Inputs without a known USB parent stand alone.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns a devices array. Each device contains an opaque ID, display name, vendor, product, serial when available, availability, identity stability, configuration claim data, and a stable reason code. With --tree, returns parents with nested interfaces and keyboard IDs. Use the leaf keyboard ID for observation or Linux mapping.

```sh
kmonad-device-manager device list
kmonad-device-manager device list --json
kmonad-device-manager device list --tree --json
```

## Device identify

`kmonad-device-manager device identify DEVICE_ID [--timeout SECONDS] [--wait] [--json]`

Ask the running manager to wait for a keypress from one connected opaque device ID. Identification pauses the selected per-device mapping or the entire shared mapping, even if it targets another product. It restores the mapping after success, timeout, cancellation, or hotplug. Only one identification session may run at a time.

- `DEVICE_ID`: Opaque ID returned by devices; required by start.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.
- `--timeout SECONDS`: Start only. Wait from 1 through 30 seconds; the default is 15 seconds.
- `--wait`: Wait up to 35 seconds for completion; unsuccessful completion exits 1. Put this option last before --json.

Returns an operation object with opaque ID, state, target device resource, timestamps, reason_code, and reason. Errors are JSON objects on standard error.

```sh
kmonad-device-manager device identify dev_0123 --timeout 10
kmonad-device-manager device identify dev_0123 --timeout 10 --wait --json
```

## Device scan

`kmonad-device-manager device scan DEVICE_ID [--json]`

Read the versioned token set a connected keyboard's input node can emit (device.inputscan.get) or probe one named kmonad-v1 token by waiting for its keypress (probe). Scans are facts only: they never infer a layout, product, or geometry and never change a mapping. Scans need a readable HID descriptor on macOS and Windows. A probe pauses the selected per-device mapping or the entire shared mapping, even if it targets another product. It restores the mapping after success, timeout, cancellation, or hotplug. Only one probe session may run at a time.

- `DEVICE_ID`: Opaque ID returned by devices; required by get and probe.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

get returns an input scan object with opaque device ID, token namespace, sorted key token set, unmapped count, evidence generation, deterministic digest, and observed timestamp. probe, status, and cancel return an operation object like identify. Errors are JSON objects on standard error.

```sh
kmonad-device-manager device scan dev_0123 --json
```

## Device probe

`kmonad-device-manager device probe DEVICE_ID TOKEN [--timeout SECONDS] [--wait] [--json]`

Read the versioned token set a connected keyboard's input node can emit (device.inputscan.get) or probe one named kmonad-v1 token by waiting for its keypress (probe). Scans are facts only: they never infer a layout, product, or geometry and never change a mapping. Scans need a readable HID descriptor on macOS and Windows. A probe pauses the selected per-device mapping or the entire shared mapping, even if it targets another product. It restores the mapping after success, timeout, cancellation, or hotplug. Only one probe session may run at a time.

- `DEVICE_ID`: Opaque ID returned by devices; required by get and probe.
- `TOKEN`: kmonad-v1 token to probe, for example 102nd; required by probe.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.
- `--timeout SECONDS`: Probe only. Wait from 1 through 30 seconds; the default is 15 seconds.
- `--wait`: Wait up to 35 seconds for completion; unsuccessful completion exits 1. Put this option last before --json.

get returns an input scan object with opaque device ID, token namespace, sorted key token set, unmapped count, evidence generation, deterministic digest, and observed timestamp. probe, status, and cancel return an operation object like identify. Errors are JSON objects on standard error.

```sh
kmonad-device-manager device probe dev_0123 102nd --timeout 10
kmonad-device-manager device probe dev_0123 102nd --timeout 10 --wait --json
```

## Config validate

`kmonad-device-manager config validate { model MODEL_FILE | file KBD_FILE } [--json]`

Exit 0 on success, 1 on blocked or rejected validation, unsuccessful mutation (including rollback), or runtime error, and 2 on invalid arguments. Completed results remain on stdout. On macOS and Windows, device_id must explicitly select scope:all or (macOS only) scope:product:NAME. Send one candidate to the running manager for bounded, side-effect-free validation. model reads a JSON managed configuration model with device_id and behavior only; file reads KMonad candidate text. The manager resolves the input device and platform-owned output, rejects model behavior that supplies defcfg or device/output forms, validates a private runtime snapshot with KMonad, and never writes the watched configuration directory or changes a running mapping.

- `MODEL_FILE`: Use - for standard input. JSON file containing device_id and behavior; used by model.
- `KBD_FILE`: Use - for standard input. KMonad candidate text file; used by file.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns a validation object with outcome, reason_code, reason, and structured diagnostics. Errors are JSON objects on standard error.

```sh
kmonad-device-manager config validate model candidate.json --json
kmonad-device-manager config validate file candidate.kbd
```

## Config update

`kmonad-device-manager config update CONFIGURATION_ID MODEL_FILE --revision REVISION [--name NAME] [--idempotency-key KEY] [--json]`

Use a named revision for config update. The positional revision remains accepted. Stale revisions fail without overwriting changes. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `CONFIGURATION_ID`: Opaque configuration ID from config list.
- `MODEL_FILE`: Managed JSON model or - for standard input.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.
- `--revision REVISION`: Current positive desired revision from config list.
- `--name NAME`: Optional managed display name.
- `--idempotency-key KEY`: Stable retry key of 1–128 bytes.

Returns operation including state and configuration_revision. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager config update cfg_123 model.json --revision 3 --json
```

## Config enable

`kmonad-device-manager config enable CONFIGURATION_ID --revision REVISION [--idempotency-key KEY] [--json]`

Use a named revision for config enable. The positional revision remains accepted. Stale revisions fail without overwriting changes. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `CONFIGURATION_ID`: Opaque configuration ID from config list.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.
- `--revision REVISION`: Current positive desired revision from config list.
- `--idempotency-key KEY`: Stable retry key of 1–128 bytes.

Returns operation including state and configuration_revision. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager config enable cfg_123 --revision 3 --json
```

## Config disable

`kmonad-device-manager config disable CONFIGURATION_ID --revision REVISION [--idempotency-key KEY] [--json]`

Use a named revision for config disable. The positional revision remains accepted. Stale revisions fail without overwriting changes. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `CONFIGURATION_ID`: Opaque configuration ID from config list.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.
- `--revision REVISION`: Current positive desired revision from config list.
- `--idempotency-key KEY`: Stable retry key of 1–128 bytes.

Returns operation including state and configuration_revision. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager config disable cfg_123 --revision 3 --json
```

## Config delete

`kmonad-device-manager config delete CONFIGURATION_ID --revision REVISION [--idempotency-key KEY] [--json]`

Use a named revision for config delete. The positional revision remains accepted. Stale revisions fail without overwriting changes. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `CONFIGURATION_ID`: Opaque configuration ID from config list.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.
- `--revision REVISION`: Current positive desired revision from config list.
- `--idempotency-key KEY`: Stable retry key of 1–128 bytes.

Returns operation including state and configuration_revision. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager config delete cfg_123 --revision 3 --json
```

## Config read

`kmonad-device-manager config read CONFIGURATION_ID --revision REVISION [--json]`

Use a named revision for config read. The positional revision remains accepted. Stale revisions fail without overwriting changes. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `CONFIGURATION_ID`: Opaque configuration ID from config list.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.
- `--revision REVISION`: Positive external content revision from config list.

Returns external content, digest and content_revision. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager config read cfg_123 --revision 3 --json
```

## Config adopt

`kmonad-device-manager config adopt CONFIGURATION_ID --revision REVISION [--name NAME] [--idempotency-key KEY] [--json]`

Use a named revision for config adopt. The positional revision remains accepted. Stale revisions fail without overwriting changes. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `CONFIGURATION_ID`: Opaque configuration ID from config list.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.
- `--revision REVISION`: Positive external content revision from config list.
- `--name NAME`: Optional managed display name.
- `--idempotency-key KEY`: Stable retry key of 1–128 bytes.

Returns operation including state and configuration_revision. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager config adopt cfg_123 --revision 3 --json
```

## Events subscribe

`kmonad-device-manager events subscribe --cursor CURSOR [--json]`

Resume after the snapshot or event cursor instead of supplying --after and --server. On manager.resync_required fetch a fresh snapshot. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.
- `--cursor CURSOR`: Opaque snapshot event_cursor.cursor or event cursor; cannot be combined with other cursor options.

Emits one JSON event per line with cursor. Resynchronization exits 0. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager events subscribe --cursor AQAAAAAAAAAqc3J2XzAxMjM --json
```

## Config history

`kmonad-device-manager config history CONFIGURATION_ID [--json]`

Inspect the current model and up to 32 previous committed models, newest first. Activated indicates health confirmation. Lifecycle-only changes do not create models. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `CONFIGURATION_ID`: Managed ID from config list.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns the current desired revision and revisions with revision, activated and model_digest. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager config history cfg_123 --json
```

## Config rollback

`kmonad-device-manager config rollback CONFIGURATION_ID --to TARGET --revision REVISION [--idempotency-key KEY] [--json]`

Restore a prior managed model as a new revision, preserving name and enablement. Revalidate it and confirm activation when enabled. Rejection or automatic rollback exits 1. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `CONFIGURATION_ID`: Managed ID from config list.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.
- `--to TARGET`: Positive prior model revision from history.
- `--revision REVISION`: Current desired revision.
- `--idempotency-key KEY`: Stable retry key of 1–128 bytes.

Returns operation with state, validation and configuration_revision. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager config rollback cfg_123 --to 1 --revision 4 --json
```

## Operation list

`kmonad-device-manager operation list [--json]`

List retained operations in update order. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns operations. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager operation list --json
```

## Operation get

`kmonad-device-manager operation get OPERATION_ID [--json]`

Inspect a retained operation. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `OPERATION_ID`: ID from a start response or operation list.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns operation with state and reason. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager operation get op_123 --json
```

## Operation cancel

`kmonad-device-manager operation cancel OPERATION_ID [--json]`

Cancel an active identification or input probe. Durable mutations cannot be cancelled. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `OPERATION_ID`: ID of an active observation.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns the cancelled operation. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager operation cancel op_123 --json
```

## Operation wait

`kmonad-device-manager operation wait OPERATION_ID [--timeout SECONDS] [--json]`

Wait for a terminal result without cancelling on timeout. Failed, rejected, cancelled, rolled back or timed out waits exit 1. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `OPERATION_ID`: Retained operation ID.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.
- `--timeout SECONDS`: Wait 1–3600 seconds (default 30).

Returns the terminal operation on stdout. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager operation wait op_123 --timeout 15 --json
```

## Device get

`kmonad-device-manager device get DEVICE_ID [--json]`

Inspect one keyboard through the running manager. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `DEVICE_ID`: Opaque ID from device list.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns device with identity, availability and mappings. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager device get dev_123 --json
```

## Config get

`kmonad-device-manager config get CONFIGURATION_ID [--json]`

Inspect one external or managed configuration. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `CONFIGURATION_ID`: Opaque ID from config list.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns configuration with runtime and revisions. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager config get cfg_123 --json
```

## Config model

`kmonad-device-manager config model CONFIGURATION_ID [--json]`

Read the editable managed model. Without --json the output is directly usable as MODEL_FILE. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `CONFIGURATION_ID`: Managed ID from config list.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns configuration_id, revision and model containing device_id and behavior. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager config model cfg_123 --json
```

## Config diff

`kmonad-device-manager config diff CONFIGURATION_ID MODEL_FILE [--json]`

Compare the submitted device and behavior with an intact managed model without applying or validating. An empty change list means identical models. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `CONFIGURATION_ID`: Managed ID from config list.
- `MODEL_FILE`: JSON model file or - for standard input.
- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

Returns revision and changes, each with field, before and after. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager config diff cfg_123 edited.json --json
```

## Watch

`kmonad-device-manager watch [--json]`

Follow manager state until interrupted. Start with an authoritative snapshot and replace it after gaps or reconnects. Connection failures retry with bounded backoff. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.

- `--json`: Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.

JSON Lines: each record contains either snapshot or event. Replace local state on snapshot. Interrupt exits 0. Errors use a JSON error object on stderr.

```sh
kmonad-device-manager watch --json
```

## Exit statuses

| Status | Meaning |
|---|---|
| `0` | The command succeeded; for doctor, no required check failed. |
| `1` | A runtime, dependency, setup, lock, or status-reading operation failed. |
| `2` | Command-line arguments or manager settings are invalid, or the platform backend is unsupported. |
| `3` | A status or `ps` query found that the manager is not running. |
| `127` | Service mode could not find the configured KMonad executable. |

For configuration, environment variables, status-state meanings, security,
installation, and service details, see `man kmonad-device-manager`.
