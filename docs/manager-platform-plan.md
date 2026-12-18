# Manager platform plan: Linux, macOS and Windows

Goal: the same observable keyboard, supervision, CLI and local API behavior on
all three systems. Linux is the reference. Native configuration syntax,
permissions and installation may differ. See the [audit](cross-os-discovery.md)
and [upstream dependencies](kmonad-platform-gaps.md).

## Implementation status

- **Available for native testing:** `devices [--json]` queries IORegistry on
  macOS and SetupAPI on Windows. This is a present-only inventory. It bypasses
  configuration claims and persistence. Neither identity is a capture selector.
- **Implemented behind the service gate:** instance locking, runtime locations,
  snapshot directory protection, authenticated Unix sockets and Windows pipes.
  [Native CI at 2e90089](https://github.com/lukelex/kmonad-device-manager/actions/runs/50276455916)
  passed the initial portable contracts on macOS and Windows. That run predates
  inventory, key translation and native state replacement.
- **Shared changes:** adapter feature and readiness reports, exact vs shared
  input forms, optional process resource policy, readiness and watchdog hooks,
  HID and scan code translation, child signaling and native state replacement.
  Portable fake-child tests cover validation, source edits, detach and cleanup.
- **Remaining:** native key observation, child ownership and recovery,
  crash testing of managed state, login integration, installation, native acceptance
  and full lifecycle coverage. Exact mapping also requires KM-MAC and KM-WIN.

## Phase A — Improve the abstraction on Linux

Land each step as a reviewable change. Keep `platform.System` as the manager's
only OS dependency. Put native implementations behind build tags in
`internal/platform`. Move behavior with its callers and delete replaced
low-level methods. Do not introduce a second OS switch in the manager.

| Step | Change and starting points | Exit check |
| --- | --- | --- |
| A1. Capture the contract | Turn the existing fake-KMonad scenarios in `tests/run.sh` into a shared set of behavioral cases. Add a portable Go fake child and harness for cases that depend on shell utilities. Retain Linux-specific integration coverage. | Test external and managed configs, hotplug, failed reload, rollback, child crash, clean shutdown and an unavailable API. Prove one keyboard's failure leaves another running. |
| A2. Describe readiness | Replace the Linux predicate in `manager_info.go` and group/module checks in `doctor.go` with backend feature descriptions and structured readiness checks. Distinguish unsupported, missing dependency, access denied and temporarily disconnected. Keep `Supported()` false on unfinished hosts. | A fake backend can support discovery without scanning. Doctor, JSON and `manager.get` agree on reasons; one unavailable device does not disable the manager. |
| A3. Model device ownership | Replace path-as-identity in `platform.go`, `state.go`, `adopt.go` and `render.go` with a binding containing scope, identity stability and a private native selector. Keep lexical parsing shared; let the adapter interpret native forms, detect overlap and render `defcfg`. Preserve source bytes and revision checks. | Round-trip Linux fixtures; test exact, group, global, ambiguous and disconnected fixtures. Reject overlapping mappings before launch and never silently retarget. Export native artifacts without leaking selectors into public inventory. |
| A4. Normalize input | Move evdev translation from `inputscan.go` and `platform/keycodes.go` into the Linux adapter. Return canonical physical-key identifiers, optional capability sets and cancellable observations tied to a binding. Keep versioned token spelling in the manager. | Equivalent simulated HID, Windows and evdev events produce the same tokens. Unknown keys stay unknown. Cancel, unplug and timeout release observers; synthesized output cannot identify a physical keyboard. |
| A5. Own the child lifecycle | In `supervisor.go` and `runtime.go`, replace PID inspection, group signals and cgroup choreography with an owned child interface for start, wait, bounded stop, cleanup and verified recovery. Pass optional resource policy at launch. Keep validation, snapshot selection, retry and rollback in the manager. | Test partial startup, denied requested limits, PID reuse, orphan cleanup and forced stop. Never kill an unrelated process. Linux cgroup behavior remains covered. |
| A6. Own private state and transport | Move location selection, locking, private writes, durable replacement and same-user listen/dial into the adapter. Start with `settings.go`, `managed_store.go`, `state.go` and `idempotency.go`. Keep framing, revisions and transaction policy shared. | Reject a second manager and foreign peers. Interrupt writes and reopen to a complete old or new revision. API bind failure cannot prevent external supervision. |
| A7. Own session integration | Replace systemd message strings and signal assumptions in `service_runtime.go` and `runtime.go` with readiness, progress and shutdown semantics. Keep Linux watchdog notifications tied to actual reconciliation progress. | Verify graceful stop, stalled-loop detection and restart with the Linux unit. A host without watchdog support does not simulate health. |

**Phase A gate:** run the [repository checks](../AGENTS.md#verification),
including race, vet, static build, coverage, fake-KMonad and installer tests.
Cross-compile all targets. Keep native smoke tests separate from compilation.
No upstream changes are needed for this phase.

## Phase B — Fill the native OS gaps

After Phase A, run the two ports independently in the order below. Start
native CI immediately for each port. Exercise unfinished adapters through
tests while public startup remains gated. Use fake children until the relevant
upstream task passes; a global remap is not per-device acceptance.

| Milestone | macOS (`darwin.go`) | Windows (`windows.go`) |
| --- | --- | --- |
| B1. Private runtime | User-owned state and runtime locations, exclusive lock, peer-checked Unix socket and durable private writes. | Per-user application storage, ACL-protected state, exclusive lock, authenticated local named pipe and crash-tested file replacement. |
| B2. Supervision | Prove a user LaunchAgent can coordinate with a narrowly privileged launcher under actual Input Monitoring rules. Restrict executable and snapshot access; do not run the public API as root. Verify ownership across helper restarts. | Start in the interactive user's session at logon. Use process handles and Job Objects for child ownership. Test logoff, fast user switching, forced stop and restart. |
| B3. Device workflows | Implement HID discovery, topology, observation, permission checks and Karabiner output readiness. Integrate **KM-MAC** selectors for rendering, adoption and reconnect. | Implement device inventory, topology and native key translation. Integrate **KM-WIN** routing and selectors; ensure discovery and capture agree on physical identity. |
| B4. Delivery | Package installation, extension prerequisites, permission guidance, login registration, upgrade and removal. | Package installation, session registration, any approved input prerequisites, upgrade and removal. |

For each milestone, run the matching A-series checks on native runners.
At B2 prove the manager can supervise an external validated snapshot with the
API disabled. At B3 test real hardware, including the two-keyboard cases in
the upstream tasks, through the manager. If an upstream task is blocked,
record the exact failing scenario and keep the port gated.

## Release gate per OS

- Run the [command reference](../wiki/Command-Reference.md) scenarios in text
  and JSON, including errors and exit codes. Compare API capabilities, event
  ordering, cancellation, revisions and rollback with Linux.
- Test fresh install, upgrade with existing state, login, sleep/wake, unplug,
  manager crash, denied permissions, recovery and uninstall. Confirm no
  orphan process, stale capture or loss of user configurations.
- Record OS, architecture, KMonad and driver versions and physical test results.
  Require native CI plus hardware evidence before enabling `Supported()`.
  Repeat Linux regression checks for shared changes.
- Update platform diagnostics, installation instructions, API documentation
  and changelog. For CLI changes update help, wiki, man page, completions and
  documentation tests together.
