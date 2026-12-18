# Cross-OS discovery

Next steps: [upstream KMonad work items](kmonad-platform-gaps.md) and
[manager implementation plan](manager-platform-plan.md).

## Upstream KMonad constraints

Source review at [KMonad `30b9705`](https://github.com/kmonad/kmonad/tree/30b9705fb56059483969624d58cad077d5c62300). Only Linux exposes a device path. The manager should treat the **capture scope** as the unit of supervision:

| OS | Input and isolation | Output |
| --- | --- | --- |
| [Linux](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/keymap/tutorial.kbd#L133-L155) | `(device-file "path")` selects one event device. Upstream recommends `/dev/input/by-id` for replug stability. Since 0.4.5, `:ignore-missing true` waits across disconnects; otherwise absence prevents startup and unplug ends the process. A live child may therefore be waiting. | `(uinput-sink "name")` creates a virtual device; requires kernel `uinput` support. |
| [macOS](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/keymap/tutorial.kbd#L186-L200) | `(iokit-name)` captures all keyboards; `(iokit-name "product")` captures matching devices. Identical product names cannot be isolated. Treat an all-keyboard mapping as overlapping every named mapping. | `(kext)` is the configuration spelling even for a DriverKit build; [the parser exposes no `dext` sink](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/src/KMonad/Args/Parser.hs#L340-L359). |
| [Windows](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/keymap/tutorial.kbd#L157-L183) | `(low-level-hook)` captures all non-injected keyboard events, with no physical selector. Offer one mapping per interactive session. | `(send-event-sink)` injects events; KMonad handles repeat with optional delay and rate arguments. |

### Validation and installation

Run [`kmonad --dry-run <snapshot>`](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/src/KMonad/Args/Cmd.hs#L100-L110) with the target executable. [Backend selection rejects foreign OS inputs and outputs](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/src/KMonad/Args/Joiner.hs#L289-L338). [Dry-run loads configuration but skips opening the sink and source](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/src/KMonad/App/Main.hs#L59-L85). Success cannot establish device presence, permissions or driver readiness.

- **Linux and Windows:** Upstream documents [64-bit Linux and Windows downloads with uneven release availability](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/doc/installation.md#L30-L36) and a [Windows source build](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/doc/installation.md#L301-L338). Linux also needs input and uinput access; [upstream’s NixOS example grants both via groups](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/doc/installation.md#L149-L175).
- **macOS:** Match the [Karabiner virtual HID extension](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/doc/installation.md#L339-L357) to the KMonad build. The [DriverKit instructions](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/doc/installation.md#L413-L480) require activation and separate daemon startup from dext 4.0.0 onward. Upstream [requires root for KMonad and Input Monitoring approval for the launching app on Catalina and later](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/doc/installation.md#L481-L492). A user-session launcher alone is insufficient.

## Manager audit (2026-12-18, before porting)

This section records the starting point. For current support see the
[README](../README.md#os-support) and [implementation status](manager-platform-plan.md#implementation-status).

**Linux is the only working runtime.** On macOS and Windows, help, version and
completion bypass the platform gate. Doctor reports the unsupported host.
Service startup and operational commands return `unsupported_platform` (exit 2).
Both descriptors embed the same unavailable implementation.
See [dispatch](../internal/manager/entrypoint.go), [doctor](../internal/manager/doctor.go),
[Darwin](../internal/platform/darwin.go), [Windows](../internal/platform/windows.go)
and [shared stubs](../internal/platform/unsupported_common.go).

### What has to change

Keep [platform.System](../internal/platform/platform.go) as the boundary for
native operations. Implementing its stubs alone would leave these gaps:

| Area | Current dependency | Required outcome |
| --- | --- | --- |
| External and managed configurations | [Extraction](../internal/manager/state.go) and [adoption](../internal/manager/adopt.go) recognize `device-file`; [behavior checks](../internal/manager/render.go) name Linux forms. | Parse and render a native target, distinguish one device from global capture, detect overlapping bindings, and reject ambiguous adoption. Keep native exports distinct from portable behavior. |
| Identify and input scan | [Key codes](../internal/platform/keycodes.go) and [scan vocabulary](../internal/manager/inputscan.go) use evdev values. | Translate native events and capabilities to the existing token vocabulary. Verify physical origin, including modifiers, and exclude synthesized output. |
| Supervision | [Service startup](../internal/manager/service_runtime.go) uses systemd readiness/watchdog; [launch](../internal/manager/supervisor.go) calls cgroup setup even with no configured root. | Provide single-instance locking, child ownership, termination, restart and orphan recovery. Make containment policy explicit; absent Linux facilities must not turn every launch into a retry. |
| State and IPC | [Settings](../internal/manager/settings.go) use XDG conventions; [managed storage](../internal/manager/managed_store.go) relies on Unix modes, rename and directory sync; [API](../wiki/Manager-API-v1.md) requires same-user access. | Choose native private directories and verify crash-safe replacement and access controls. Test peer-authenticated Unix sockets on macOS and user-restricted named pipes on Windows. API failure must leave supervision running. |
| CLI and API reporting | [Capabilities](../internal/manager/manager_info.go) share one Linux-only predicate; doctor checks groups and uinput. | Report each backend feature independently, distinguish missing permissions from unavailable features, and provide actionable native diagnostics in text and JSON. |
| Distribution | [Installer](../install.sh), [units](../systemd/) and [CI](../.github/workflows/ci.yml) target Linux runtime behavior. | Prototype a macOS LaunchAgent with a narrowly privileged launch helper and Windows interactive logon task. Exercise install, upgrade, login, restart and uninstall on native runners. Keep Linux systemd and udev coverage. |

### Acceptance order

1. **Prove isolation before porting the service.** On each target, connect two
   keyboards of the same model. Map the same key differently, use both at once,
   unplug one and reconnect it on another port. Require correct attribution,
   no leaked or duplicate keystrokes and no interruption to the other keyboard.
   Record OS, KMonad build, permissions and driver versions. A global mapping
   does not pass this test. If selection fails, scope upstream backend work first.
2. **Run one complete lifecycle per OS.** Start an external `.kbd` without an API
   client, dry-run it, launch the validated snapshot, reject a bad reload, recover
   after a child crash and stop without orphans. Repeat with API startup blocked.
3. **Exercise the full command surface.** Compare text, JSON, exit statuses and
   API events for discovery, tree, identify, scan, validation, apply, configuration
   lifecycle, status and diagnostics against the [command reference](../wiki/Command-Reference.md).
   Verify rollback after interrupted writes, denied cross-user access and
   recovery after logout/login. Run fake-child tests in native CI and retain
   physical keyboard tests as a separate release gate.

### Evidence collected

On Linux amd64 with Go 1.27.4, `go test ./...` passed. With `CGO_ENABLED=0`,
`go build ./...` passed for darwin/amd64 and windows/amd64, and `go test -c`
compiled the test packages for darwin/arm64 and windows/amd64. These checks
did not execute foreign binaries or exercise real hardware.
