# macOS and Windows setup (experimental)

Desktop kits include a private KMonad engine. Source builds need KMonad and Go 1.27+. Start with **one** external
`.kbd` in the directory below. The manager does not convert Linux mappings.
The manager validates each file with the selected engine. Stop overlapping mappings before
starting the manager. A dry run does not test capture or output.

| | macOS | Windows |
| --- | --- | --- |
| Configuration directory | `~/Library/Application Support/kmonad-device-manager/configs` | `%APPDATA%\kmonad-device-manager\configs` |
| Input in `defcfg` | `input (iokit-name "Product")` or `input (iokit-name)` | `input (low-level-hook)` |
| Output in `defcfg` | `output (kext)` | `output (send-event-sink)` |
| Start at login | `./install-macos.sh` | `.\install-windows.ps1` in PowerShell |
| Remove login registration and manager | `./install-macos.sh uninstall` | `.\install-windows.ps1 -Uninstall` |

Source builds use the `kmonad` directory under the same configuration home.
Run the scripts from this checkout or the extracted desktop kit as the user who will remap keyboards.
Re-run to upgrade. Removal preserves configuration and state. For an executable
outside `PATH`, set `KMONAD_COMMAND` before the macOS install or pass
`-KMonad 'C:\path\to\kmonad.exe'` to the Windows script.

## Development packages

The desktop CI job produces unsigned, unnotarized kits for each native
runner. Download the artifact for your OS and CPU, verify the inner archive
against its `.sha256` file, and extract the entire directory. Keep `bin/` and `lib/`
next to the installer. Drivers are separate. The
privileged macOS broker requires a separate source installation. To create a
kit locally, run `python3 packaging/desktop.py dist dev PATH_TO_ENGINE` at the repository
root (use `python` on Windows). Build the revision in `packaging/desktop-engine.lock`
and place its `LICENSE` beside the engine executable.

For a foreground macOS build via Homebrew, from the checkout:

```sh
brew tap-new local/kdm
cp packaging/homebrew/Formula/kmonad-device-manager.rb "$(brew --repository local/kdm)/Formula/"
brew install --HEAD local/kdm/kmonad-device-manager
brew test local/kdm/kmonad-device-manager
```

This development formula follows the desktop CI branch. It installs the CLI
and man page without registering a login task. Use `brew uninstall
local/kdm/kmonad-device-manager` to remove it. Choose one installation
method to avoid multiple copies on `PATH`.

macOS uses a LaunchAgent and writes errors to
`~/Library/Logs/kmonad-device-manager.log`. Follow the
[KMonad setup instructions](https://github.com/kmonad/kmonad/blob/master/doc/installation.md)
for Input Monitoring and the matching virtual HID driver and daemon. A KMonad
build that requires root needs the broker below. Keep the manager running
as your login user. A product name can match multiple keyboards.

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

## macOS: KMonad builds requiring root

Upstream documents privileged capture. The experimental broker runs a fixed
copy of KMonad as root, only for approved file contents and the installing
console user. Treat the checkout, KMonad binary and its linked libraries, and
every approved mapping as **root code**. Use a trusted self-contained build.
Review the entire mapping, including command execution and external references.
Do not approve user-writable dependencies. This is a source install, not a
signed/notarized distribution.

```sh
KMONAD_COMMAND=/absolute/path/to/kmonad ./install-macos-broker.sh install
file="$HOME/Library/Application Support/kmonad/shared.kbd"
shasum -a 256 "$file"
# Substitute the SHA-256 of the reviewed bytes:
./install-macos-broker.sh approve "$file" REVIEWED_SHA256
export KMONAD_COMMAND=/private/var/db/kdm-launch/kdm-launch
./install-macos.sh
kmonad-device-manager --doctor --json
```

Grant Input Monitoring to the capture executable as required by macOS.
Doctor checks the invoking process's permission, not another executable's
grant. Check `/private/var/log/kdm-launch.log` for broker sessions. The public
API never runs in the daemon. The adapter requests a digest, never a path or
command. The daemon verifies the peer, console owner and private copy, then
dry-runs that copy before launching it. A disconnect releases the lease.
Upgrade the adapter and daemon with the manager. The manager waits for the
adapter to acknowledge the approved executable and snapshot before reporting
a healthy process. This confirms launch, not physical keyboard capture.
The daemon allows five seconds for its own validation and two seconds to
verify the executable. Managed activation and rollback each allow up to
ten seconds including transport. A failed acknowledgement triggers rollback.
The daemon handles one lease at a time. Use direct, permitted KMonad
processes for simultaneous serial lab mappings.

Every edit needs a new approval. For managed mappings the digest covers
the exact rendered `.kbd`, including `defcfg` and trailing newlines, not the
JSON model. Prefer an external file when using the broker. Revoke old approvals
with `./install-macos-broker.sh revoke SHA256` (restarts the daemon). To remove
the installation run `./install-macos.sh uninstall` followed by
`./install-macos-broker.sh uninstall`. The latter deletes broker copies and
approvals. The original files stay in place.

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

For native verification, follow the [two-keyboard acceptance run](../tests/acceptance/desktop.md).

## Live controls

Direct desktop launches with the bundled engine support `runtime status`,
`runtime base`, `runtime toggle-lock`, `runtime term` and live tray updates.
Use `config list` to find the ID. For a compatible external engine opt in with
`kmonad-device-manager settings set CONFIGURATION_ID '{"control":true}'`.
Persistence and typing counters are optional. Sway/i3 and mouse overlays are
Linux-only. The privileged macOS broker accepts approved snapshots only;
it does not expose runtime commands. Windows capture remains session-wide.
