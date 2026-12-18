# macOS and Windows setup (experimental)

Use Go 1.27+ and an installed KMonad executable. Start with **one** external
`.kbd` in the directory below. The manager does not convert Linux mappings.
Test the file with KMonad directly as your logged-in user, then stop that
instance before starting the manager. A dry run does not test capture or output.

| | macOS | Windows |
| --- | --- | --- |
| Configuration directory | `~/Library/Application Support/kmonad` | `%APPDATA%\kmonad` |
| Input in `defcfg` | `input (iokit-name "Product")` or `input (iokit-name)` | `input (low-level-hook)` |
| Output in `defcfg` | `output (kext)` | `output (send-event-sink)` |
| Start at login | `./install-macos.sh` | `.\install-windows.ps1` in PowerShell |
| Remove login registration and manager | `./install-macos.sh uninstall` | `.\install-windows.ps1 -Uninstall` |

Run the scripts from this checkout as the user who will remap keyboards.
Re-run to upgrade. Removal preserves configuration and state. For an executable
outside `PATH`, set `KMONAD_COMMAND` before the macOS install or pass
`-KMonad 'C:\path\to\kmonad.exe'` to the Windows script.

macOS uses a LaunchAgent and writes errors to
`~/Library/Logs/kmonad-device-manager.log`. Follow the
[KMonad setup instructions](https://github.com/kmonad/kmonad/blob/master/doc/installation.md)
for Input Monitoring and the matching virtual HID driver and daemon. A KMonad
build that requires root cannot be launched by this user agent. Do not run the
manager as root. A product name can match multiple keyboards.

Windows uses an interactive, limited-privilege scheduled task in the current
user's account. The global hook applies to keyboards in that session.

The binaries are installed in `~/.local/bin` and
`%LOCALAPPDATA%\kmonad-device-manager\bin`, respectively. Add the matching
directory to your `PATH` or invoke the binary by full path. For foreground
testing without registering a login task, run `go run ./cmd/kmonad-device-manager`
from the checkout. Set `KMONAD_CONFIG_DIR` to override the directory for that run.

Check `kmonad-device-manager --doctor --json`, `ps --json`, `manager get --json`
and `config list --json`. Doctor checks the login registration as well as
foreground prerequisites. Test a bad edit: the valid running snapshot should
remain active. Restore valid content and confirm the replacement in `ps`.
If multiple files exist, resolve the conflict manually. No shared input can
be adopted as a mapping for one physical keyboard.

## Managed mappings

For validate, apply and config on macOS and Windows, device_id must explicitly
select scope:all (every keyboard) or, on macOS, scope:product:NAME (every
keyboard with the exact product name). A physical ID cannot select a shared
mapping. Adoption requires the same native input and default output with
no extra defcfg settings. Example model:

```json
{"device_id":"scope:all","behavior":"(defsrc a b) (deflayer base b a)"}
```

Save this as `shared.json`. With no other active configuration, run
`kmonad-device-manager validate model shared.json --json`, then
`kmonad-device-manager apply shared.json --name Shared --json`. The example
swaps A and B. Use `config list --json` to find its ID and revision.
