# Shared desktop capture acceptance

Run in a disposable login session on a native Mac or Windows host with two
keyboards. Use the [desktop setup](../../docs/desktop-setup.md) for the exact
paths and approval steps. Keep a way to stop the service without typing.
Record the commit, CPU, OS build, KMonad version, virtual HID driver version,
transport (USB or Bluetooth), permission grants and test results. Redact
serials, configuration content, home directories and other private paths.

1. Before installation, run `kmonad-device-manager devices --tree --json`.
   Two same-model keyboards must have different leaf IDs. Composite USB
   interfaces may share a parent. Remove one keyboard; only its interfaces
   should disappear. Rediscover IDs after reconnect.
2. Install with one external `.kbd` mapping A to B. Use the appropriate
   shared input and output from setup. In a blank text editor check both
   keyboards, including an unmapped key. On macOS repeat with a product name
   matching only one keyboard; the other keyboard must be unaffected.
3. Run `kmonad-device-manager --doctor --json`, `manager get --json`,
   `ps --json`, `snapshot --json` and `config list --json` using the installed
   binary. Confirm one healthy child and the expected scope. Per-device
   mapping and independent-keyboard support must be unavailable.
4. Start `identify start DEVICE_ID --timeout 15 --json`. Press a key on the
   other keyboard, then query `identify status OPERATION_ID --json`: the
   operation must still be waiting. Press a key on the selected device and
   confirm success and restoration of the mapping. Repeat with cancellation
   and removal. Verify that only one interactive observation can run.
5. Run `inputscan get DEVICE_ID --json`. Record descriptor availability;
   missing descriptors must not yield a guessed keyboard layout. Run
   `inputscan probe DEVICE_ID a --timeout 15 --json`, press B on the selected
   keyboard, then A on the other. Neither should satisfy the probe. Press A
   on the selected keyboard. Verify `inputscan status OPERATION_ID --json`
   succeeds and the mapping resumes.
6. Save a malformed selector, then an invalid layer. Each must preserve the
   original child PID and behavior. Add a second shared file that sorts
   earlier. Verify the incumbent keeps running and the newcomer conflicts.
   With both files present restart the service: neither should start. Remove
   the conflicting file and restore valid content. On macOS also try an
   unapproved change with the broker: only approved bytes may run.
7. Terminate the child, then force-close the manager. Verify recovery after
   each failure, including a single capture owner and no orphan. Repeat after
   sleep/wake, switching to another user, returning and logging out/in. Check
   that an unrelated process survives and that another user cannot access
   the original user's API or obtain a broker lease.
8. Reinstall, verify configuration and revision retention, then uninstall.
   Confirm that login registration, capture processes and optional broker
   are gone, normal typing is restored and external files are unchanged.

Record failures and skipped steps separately. These checks cover shared
capture only; the [upstream isolation scenarios](../../docs/kmonad-platform-gaps.md)
require a different KMonad selector and two independent mappings.
