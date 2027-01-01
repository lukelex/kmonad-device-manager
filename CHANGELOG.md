# Changelog

All notable changes to KMonad Device Manager are documented here.

## [Unreleased]

### Added

- Inspect Linux keyboard state, switch base layers, toggle locks and adjust tapping-term offsets with `runtime` or `runtime.control`.
- Opt into per-configuration base layer and tapping-term persistence with `persist` in `KDM_ENGINE_SETTINGS`.
- Use `settings` or `runtime.settings` to save automatic layer mappings, statistics and persistence preferences for one Linux keyboard.
- Probe engine control, status and persistence flags at startup; recover failed control pipes through the keyboard watchdog.

- Restore previous preferences after failed live settings activation and remove saved engine state with deleted managed configurations.

- Stream layers, locks, recording and tapping-term changes through snapshots, watch and configuration runtime events.

- Show live layer, lock and recording indicators and offer runtime controls in the desktop tray.

- Include native Sway/i3 focus and relative mouse reporting on Linux.

- Report runtime control, reporter and persistence failures and the last reload outcome in `--doctor`.

- Support runtime control, streaming, statistics and persistence in direct macOS and Windows desktop kits. Privileged macOS broker launches remain snapshot-only.

- Set mouse overlay timeout and match window title patterns with the built-in Linux reporter. Focus and mouse sources recover independently.

- List declared layers and request specific lock states with `runtime layers`, `runtime lock` and `runtime unlock`.

- Inspect detected and active features per keyboard, export or import preferences and clear saved state independently of the settings override.

- Edit per-keyboard preferences and choose lock or unlock directly from the tray.

### Changed

- Reload compatible managed revisions without changing the keyboard process or the prior immutable revision.
- Reload compatible external binding edits in place on controlled Linux engines. Invalid edits retain the last good bindings; incompatible edits restart from the validated snapshot.

### Fixed

- Check live settings activation and rollback without waiting for engine replies on the reconciliation loop. Reject stalled controls and unavailable statistics.

- Fall back to ordinary supervision when engine capabilities cannot be verified. Keep managed typing history across revisions and restart on changed preferences.

- Recover a failed keyboard from its validated snapshot during a rejected edit. Clear stale reload errors when the original layout returns.
- Coalesced engine samples no longer advance event cursors when the visible state is unchanged.

## [3.0.0] - 2027-01-01

### Breaking changes

See the [v2 to v3 migration guide](https://github.com/lukelex/kmonad-device-manager/wiki/Upgrading-to-v3). The local protocol remains API v1.

- Release packages use a private, verified KMonad engine and never fall back to a system engine. Bundled installs default to a separate configuration directory.
- Debian now needs only the manager package. Arch release packages no longer depend on system KMonad.

### Added

- Optional desktop tray for Linux, macOS and Windows with keyboard status, mapping controls, diagnostics and failure notifications.
- Linux reports a busy keyboard when the bundled engine reports an exclusive grab conflict and retries the affected mapping.
- On Linux, opt into automatic focus and mouse layers and a typing speedometer
  with per-layout history in `snapshot`. See `docs/typing.md`.

### Changed

- Linux packages bundle [KMonad 0.9.0](https://github.com/lukelex/kmonad/releases/tag/0.9.0). Experimental macOS and Windows kits retain the device-isolation revision.
- Reduce Linux reconciliation work by sharing device and process observations with status reporting, reading small sysfs attributes with smaller buffers, and filtering unrelated configuration-directory events.
- Allocate API input buffers on demand and avoid full reconciliations on event subscription and disconnection.
- `manager get` and `--doctor` report the engine source.

### Fixed

- Restore directory watches after watcher failure or automatic watch removal, including when a directory is replaced between polls.

## [2.0.0] - 2026-12-19

### Breaking changes

See the [v1 to v2 migration guide](https://github.com/lukelex/kmonad-device-manager/wiki/Upgrading-to-v2). The local protocol remains API v1.

- `config adopt ID CONTENT_REVISION` and `configuration.adopt` now require the external revision from inventory to prevent adopting unseen edits.
- When not using a token, resuming events requires both `--after` and `--server` (API: `after_event_id` and `after_server_id`). Omit both to follow live events.
- `validate`, `apply`, and configuration mutations now exit 1 for unsuccessful outcomes while preserving structured results on stdout.
- `configuration.set_enabled` rejects missing or null `enabled` instead of disabling the mapping.
- Process isolation failures now use `resource_attach_failed` and `resource_cleanup_failed` log events instead of the `cgroup_` equivalents.

### Added

- Published a generated JSON Schema for v1 request, response and event frames and method-specific parameters and results.

- Wait for terminal outcomes with `operation wait` or `--wait` on device identification and probes.

- `watch` emits authoritative snapshots and live events and reconnects after disconnects or replay gaps.

- Resume event streams with a single opaque `--cursor` from a snapshot or event.

- Restore retained managed models through validated `config rollback` and `configuration.rollback`.

- `config history` and `configuration.history` report committed model revisions and health confirmations. History begins with the first update after upgrade.

- `config diff ID MODEL_FILE` compares editable model fields without mutation.

- Retrieve an editable model with `config model ID` or `configuration.model.get`.

- Inspect one device or configuration with `device get` or `config get` and corresponding API methods.

- `operation list`, `operation get` and `operation cancel` manage retained operations across identification and input probes.

- API and CLI JSON failures expose retry guidance and revision conflict details.

- `config` accepts `--revision REVISION` after the ID (after the model file for update).

- Read candidate models and KMonad text from bounded standard input with `-`.

- Resource-first commands include `device list`, `device identify`, `device scan`, `device probe`, `config validate`, `doctor`, `status`, `completion`, and `version`.

- Use `help COMMAND [ACTION]` or append `--help` for contextual text or JSON help.

- Unsigned desktop archives include a native manager and per-user installer.
  A development Homebrew formula builds the macOS command from source.

- macOS hardware-test builds (`kdm_serial_lab`) can supervise distinct
  unique-serial mappings with the KMonad fork. Standard builds retain the
  single shared mapping limit. A duplicate seen in inventory permanently
  disqualifies that serial tuple from automatic rebinding in the same state.

- Desktop identification and single-key probes use macOS IOKit or Windows Raw Input. Capability scans require a readable HID descriptor.
- Experimental read-only `devices` inventory on macOS and Windows, including
  `--json` and `--tree`. The tree groups keyboard interfaces by USB ancestry
  from IOService or Windows Configuration Manager when available.
- Experimental shared-input supervision on macOS and Windows for one external
  or managed mapping. Models must explicitly select `scope:all` or, on macOS,
  `scope:product:NAME`. Physical device IDs never imply shared capture.
- Per-user macOS LaunchAgent and Windows interactive task installers.
- Optional macOS LaunchDaemon for KMonad builds requiring root. Only the
  installing console user can request administrator-approved snapshot digests.
- Windows revision recovery can reuse a read-only snapshot number left by
  an interrupted update without deleting the last committed mapping.
- Windows status readers allow the service to publish a new status file
  while they finish reading the previous one.

### Fixed

- Recognize virtual outputs named by external `.kbd` files so they and their previous disconnected instances no longer appear as extra input keyboards.

- Bound CLI connection and response waits, keeping established event streams open.

- CLI requests and event subscriptions verify the negotiated version and response ID.

- A rejected serial edit no longer blocks another keyboard's crash recovery
  or reconnect. Desktop claim checks respect the configuration count limit.
- Serial lab builds reject zero vendor or product IDs in external selectors,
  matching the requirements for inventory and managed mappings.
- macOS capture processes stop on controller death even before status is
  written. Broker activation requires acknowledgement of the approved launch.

### Changed

- `apply` shares configuration create and update parsing and output, retaining the original retry method.

- Text output from config list includes enabled state, desired and active revisions, and the external content revision when available.

### Security

- Local API clients now verify the server's user identity before sending requests.
- State writes use unique staging files. The manager rejects symlinks and
  directories owned by another user when opening private state or snapshots.

## [1.3.2] - 2026-12-02

### Added

- Release downloads for x86-64 Arch Linux and Debian stable, including a
  separately versioned Debian package for the KMonad runtime.

### Changed

- Source and archive installations now leave group enrollment and user
  service activation to the user. Uninstall preserves manager settings.

### Fixed

- External keyboard configs now work in read-only directories, including symlinked dotfiles under the user service sandbox.
- Installed units, completions, and manuals remain usable after removing the
  source or release directory.

## [1.3.1] - 2026-12-01

### Fixed

- Reconnecting a USB keyboard such as the Smurve80 reuses its interface IDs
  instead of adding disconnected duplicates.

## [1.3.0] - 2026-12-01

### Added

- `devices --tree` shows each present keyboard's USB parent and sibling
  interfaces, with nested machine-readable output via `--json`.

## [1.2.1] - 2026-10-02

### Changed

- Raise the minimum Go statement coverage required by CI and release checks
  to 65%, also used by default by the coverage checker.

### Fixed

- `state_revision` now advances only when a public state transition is
  published. Previously every reconcile cycle, poll tick, and snapshot read
  advanced it, so clients could not use equal revisions to tell that nothing
  had changed. Configuration name and external content-revision changes now
  publish configuration events, and `session.hello` returns the current revision.

## [1.2.0] - 2026-09-24

### Added

- Add the read-only, capability-gated `device.inputscan.get` key-capability
  scan and the bounded `device.inputscan.probe` single-key observation session,
  exposed as `kmonad-device-manager inputscan {get,probe,status,cancel}`.
  Scans translate a device's evdev `EV_KEY` capability array into the versioned
  `kmonad-v1` KMonad token vocabulary with a deterministic digest and a
  per-device evidence generation; probes wait for one named token's keypress
  and record only whether it arrived. Both respect per-keyboard isolation,
  never infer a layout or geometry, and never change a mapping.
- Add JSON Lines contract fixtures and replay tests for `device.inputscan.get`
  covering exact, superset, subset, and partial key sets, vendor keys counted
  as unmapped, stale generation and digest after hotplug, a manager that does
  not advertise `device_input_scan`, and the `unsupported_capability` error.
- Add the opt-in `tests/acceptance/inputscan-test04.sh` real-device acceptance
  run and its checklist, covering board agreement, scan/identify agreement,
  the ISO/ANSI probe split, and hotplug invalidation.
- Add the macOS backend scope, including the KMonad per-device isolation and
  privileged-broker prerequisites for a future supported release.

### Changed

- Split non-Linux platform descriptors so macOS and Windows are identified
  explicitly while remaining unavailable until their complete native backends
  are implemented.
- Permit API compatibility breaks during development while preserving the
  existing systemd service supervision behavior.

## [1.1.0] - 2026-09-24

### Added

- Add `candidate_digest` to model validation previews and conservative
  `submitted_behavior` diagnostic locations for rejected KMonad assignments.
- Add durable idempotency keys for managed create, update, apply, lifecycle,
  delete, and external-adoption mutations, including replay after client
  disconnect or manager restart.
- Add bounded same-user reads of external `.kbd` text at a content-derived
  revision, plus integrity-checked `manager_rendered_kbd` export of managed
  immutable revisions, without exposing manager paths.
- Add JSON Lines integration fixtures for diagnostic locations, idempotent
  replay/restart, external content reads, and managed exports.
- Run the installer source-build integration test as an unprivileged Docker
  user and cover additional Linux process-launch error paths.

### Changed

- Document implemented Linux API v1 resource methods, CLI equivalents, and
  runtime capability checks.
- Gate tag-triggered release publication on complete container verification and
  enforce tag, Arch package, changelog, release-note, and binary-version
  consistency before building release artifacts.

### Fixed

- Stabilize managed activation and rollback confirmation across child-process
  exec scheduling and short-lived `/proc` observation gaps.

## [1.0.0] - 2026-09-24

### Added

- Add a versioned same-user local API v1, JSON-capable CLI clients, authoritative
  snapshots, ordered event streaming, and structured diagnostics.
- Add Linux keyboard discovery, stable identity handling, retained disconnected
  device records, manager-output device roles, and bounded keypress
  identification sessions.
- Add transactional managed configuration create, update, enable, disable,
  delete, validation, activation confirmation, rollback, and safe adoption of
  external `.kbd` configurations.
- Add immutable validation and launch snapshots, known-good update recovery,
  per-configuration runtime state, and configuration revision reporting.
- Add `manager get`, capability/limitation reporting, KMonad compatibility
  checks, public manager health, Prometheus transition metrics, and public
  diagnostics through the API and `--doctor --json`.
- Add bounded command, request, event, configuration, and process lifecycle
  controls, with complete CLI-to-manager integration coverage.
- Move KMonad child-process construction and setup behind the platform backend.

### Changed

- Keep the Linux systemd service as the independent owner of external `.kbd`
  supervision, reconciliation, recovery, and per-keyboard isolation even when
  API clients are absent or fail.
- Serialize API mutations through a bounded reconciliation-owned command
  mailbox, preventing control-plane clients from mutating supervision state
  concurrently.
- Include vendor and product with serial-backed Linux device identity, falling
  back to topology when duplicate serial identities are discovered.
- Reject management operations that select manager-created virtual output
  devices, while preserving their classification across disconnection.
- Replace the legacy `--status=json` spelling with `--status --json` and expand
  the CLI help, man page, and completions with complete JSON-aware command
  documentation.
- Isolate Linux device, process, cgroup, systemd, runtime-lock, and user-group
  primitives behind the platform boundary.

### Fixed

- Render complete Linux manager-owned KMonad `defcfg` headers, including the
  stable uinput output, before dry-run validation and apply.

### Security

- Reject unsafe configuration paths and untrusted manager-created virtual
  outputs before identification, validation, apply, or lifecycle actions.
- Preserve immutable validated launch snapshots and prevent silent overwrite of
  externally modified manager-owned revisions.

## [0.6.0] - 2026-09-21

### Added

- Launch validated KMonad configurations from immutable snapshots.
- Add bounded manager lifecycle soak testing to the integration harness.

### Fixed

- Ensure validation and launch use the same configuration contents.
- Prevent dry-run processes from outliving the manager.

## [0.5.0] - 2026-09-21

### Added

- Add durable status persistence and manager health metrics.
- Add bounded retry backoff jitter and shared stop deadlines.
- Add process identity checks, pidfd signaling, and descendant cleanup.
- Add cgroup lifecycle cleanup and configuration capacity limits.
- Add recovery coverage for filesystem watches, status, cgroups, and process
  signaling.

### Changed

- Update the Go toolchain to 1.27 and refresh local and CI dependencies.
- Tie the systemd watchdog to manager reconciliation progress.

## [0.4.1] - 2026-09-21

### Changed

- Build and test with Go 1.25.

## [0.4.0] - 2026-09-21

### Added

- Add an opt-in user systemd lifecycle test.
- Add delegated cgroup integration coverage.
- Add end-to-end source installer coverage.
- Attest and verify reproducible release artifacts.

### Changed

- Make development builds clearly report their unversioned status.
- Require explicit opt-in for remote metrics binding.
- Make status output machine-readable and identity-safe.
- Split the manager runtime into focused source files.

## [0.3.6] - 2026-09-21

### Changed

- Format status output as a process table.

## [0.3.5] - 2026-09-21

### Fixed

- Allow the packaged manager to write required runtime state.

## [0.3.4] - 2026-09-21

### Added

- Add configuration rollback and per-process cgroups.

## [0.3.3] - 2026-09-21

### Added

- Add man-page installation, fault-injection coverage, and systemd watchdog
  support.

## [0.3.2] - 2026-09-21

### Added

- Add watchdog ownership persistence and status reporting.
- Expand coverage for status health and process ownership checks.

## [0.3.1] - 2026-09-21

### Added

- Add event watching, observability, resource limits, stale-process recovery,
  reproducible multi-architecture releases, and coverage enforcement.

### Fixed

- Reject insecure configuration paths and parse device declarations safely.

## [0.3.0] - 2026-09-21

### Added

- Rewrite the manager in Go.

## [0.2.0] - 2026-09-21

### Changed

- Harden manager resilience.

## [0.1.0]

Initial release.
