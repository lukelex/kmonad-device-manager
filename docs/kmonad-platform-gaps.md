# Upstream KMonad: per-keyboard isolation work items

Each task below is a standalone prompt for an agent working in **the KMonad
repository**, not `kmonad-device-manager`. Baseline: [upstream source and
installation findings](cross-os-discovery.md#upstream-kmonad-constraints).
The two tasks are independent. Neither requires porting the manager.

## KM-MAC — Select one physical keyboard among identical products

**Goal.** In `kmonad/kmonad`, allow two concurrent KMonad processes to remap
two keyboards with the same product name independently. At
[30b9705](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/keymap/tutorial.kbd#L186-L200),
`(iokit-name)` captures all keyboards and `(iokit-name "product")` matches by
name. Neither expresses which of two identical units owns a mapping.

**Work:**

1. Check current HEAD for an existing solution first. Trace `iokit-name` from
   `src/KMonad/Args/Parser.hs` through `Args/Joiner.hs` into the macOS HID
   matching, open and removal callbacks. Record where exclusive capture occurs.
2. With two same-model devices, compare the identifiers exposed before and
   after replug, port change and reboot. Distinguish a hardware identity from a
   connection location and a transient handle. Account for multiple HID
   interfaces on one keyboard. Document which guarantees are actually possible.
3. Add an opt-in exact selector and a documented way for callers to obtain its
   value. Keep both existing forms. Match before capture, exclude virtual
   output and release acquired resources on partial failure. Never fall back
   to name or all keyboards. Reject ambiguous matches; if no persistent ID
   exists, expose the weaker scope explicitly and require rebinding when lost.
4. Make `--dry-run` validate syntax without opening hardware. Give distinct,
   actionable runtime errors for missing, ambiguous, busy and denied devices.
   On disconnect, exit cleanly or wait only for the original identity;
   document the lifecycle so a supervisor can recover safely.

**Acceptance and handoff:** Add parser and matcher tests with duplicate names,
missing serials, duplicate IDs and virtual devices. On macOS with the required
Karabiner extension and permissions, map the same key to different outputs on
two identical keyboards. Hold a modifier while unplugging one; verify no stuck
keys, swapped mappings or interruption to the other. Repeat after reconnect.
Deliver changes, tutorial examples, tested OS/extension versions, selector
format and stability, exact commands and results. Mark unrun hardware tests
explicitly; report any unsolved identity limit instead of claiming parity.

## KM-WIN — Capture and suppress input from one physical keyboard

**Goal.** In `kmonad/kmonad`, let two identical keyboards run independent
mappings in one interactive Windows session. At
[30b9705](https://github.com/kmonad/kmonad/blob/30b9705fb56059483969624d58cad077d5c62300/keymap/tutorial.kbd#L157-L183),
`(low-level-hook)` has no device selector. Starting multiple global hooks
does not establish physical ownership.

**Work:**

1. Check current HEAD. Trace `low-level-hook` and `send-event-sink` from
   `src/KMonad/Args/Parser.hs` and `Args/Joiner.hs` to the native event path.
   Identify where source identity, suppression and injected-event filtering
   are available. Evaluate [Raw Input](https://learn.microsoft.com/en-us/windows/win32/inputdev/about-raw-input)
   and [low-level hooks](https://learn.microsoft.com/en-us/windows/win32/winmsg/lowlevelkeyboardproc)
   against those requirements.
2. **Feasibility gate:** demonstrate that a selected physical event can be
   identified and suppressed while an identical simultaneous key from an
   unselected device reaches applications exactly once. Observation alone or
   matching two streams by timestamp is insufficient. If this requires a
   driver or shared broker, stop before implementation and deliver a design
   comparing ownership, crash recovery, signing, installation, removal and
   compatibility costs. Explain the smallest change needed to proceed.
3. Once proven, implement opt-in exact selection while preserving global mode.
   Document enumeration, escaping, identity lifetime and conflict handling.
   Reject missing, ambiguous or already-owned targets without widening capture.
   Keep dry-run hardware-free. Prevent synthesized events from feeding back
   into any instance. Release ownership and held keys on detach and shutdown.
4. Add deterministic tests for selector parsing, concurrent routing, repeated
   keys, modifiers, injected input, cancellation and device removal. Update
   the tutorial and installation instructions for any new prerequisites.

**Acceptance and handoff:** On Windows, use two same-model keyboards. Test one
mapped and one untouched, then two different mappings. Exercise simultaneous
presses, unplug/replug, child termination and session lock/unlock. Verify no
leakage, duplicate output, stuck modifiers or reassignment. Deliver the tested
Windows build, commands, results, selector examples, disconnect behavior and
remaining limitations. Separate simulated evidence from hardware results.
