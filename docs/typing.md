# Automatic layers and typing activity (Linux)

Find the configuration ID with `kmonad-device-manager config list`. With the
bundled Linux engine you can use statistics and persistence immediately:

```sh
kmonad-device-manager settings set cfg_0123 '{"statistics":true,"persist":true}'
kmonad-device-manager settings get cfg_0123 --json
kmonad-device-manager runtime status cfg_0123 --json
```

`settings set` replaces the override and checks activation after restarting a running
keyboard. Failed activation restores the previous settings. `settings reset cfg_0123` restores the service defaults.
For a compatible system engine, `{"control":true}` enables runtime commands
without statistics. When editing an external layout, compatible binding
changes reload in place. Invalid edits leave the current bindings active.
Incompatible edits or a slow reload trigger a validated restart.

## Built-in Linux reporter

The manager reads Sway or i3 IPC directly. Import `SWAYSOCK` or `I3SOCK`
into the user service environment and restart the service after changing it.
For mouse overlays, set `KDM_MOUSE_DEVICE=/dev/input/by-id/...-event-mouse`
in the service environment file. The manager observes relative X/Y motion
without grabbing the device, clearing the overlay after 800 ms of inactivity.

```sh
kmonad-device-manager settings set cfg_0123 '{"apps":{"firefox":"browser"},"mouse_layer":"pointer"}'
```

Use just `apps` for focus or `mouse_layer` for movement alone. Define the
layers in your layout. A configured external reporter takes precedence.

Set `mouse_timeout_ms` to 1–60000 (default 800). Continuing movement can
restore a dismissed mouse overlay. Each source reconnects independently.
For title matching, supply `titles` in priority order. Each entry selects
an exact `app`, a case-sensitive Go `path.Match` glob `pattern` and an
`alias` defined in `apps`. The first match wins; without a match, the app ID
is used directly. Window titles stay inside the reporter.

```sh
kmonad-device-manager settings set cfg_0123 '{"apps":{"docs":"reading"},"titles":[{"app":"firefox","pattern":"*Docs*","alias":"docs"}],"mouse_layer":"pointer","mouse_timeout_ms":1200}'
```

## Optional trusted external reporter

Use a KMonad build with `--control`, `context`, `mouse` and `stats` support.
Set `KDM_ENGINE_SETTINGS` in the **manager service** environment to a JSON
object keyed by the absolute path of each original configuration. For example,
in a systemd user service drop-in:

```ini
[Service]
Environment='KDM_ENGINE_SETTINGS={"/home/me/.config/kmonad/main.kbd":{"statistics":true,"history_dir":"/home/me/.local/state/kdm","reporter":["/usr/bin/python3","/home/me/kmonad/startup/focus.py","--title","firefox","*Docs*","docs","--mouse","/dev/input/event8","pointer"],"apps":{"firefox":"browser","docs":"reading"}}}'
```

Restart the manager after changing preferences. Use `{"statistics":true}`
alone for in-memory tracking. Omit `statistics` to disable it. Unlisted
layouts use the usual launch path. An older engine without `--control`
can fail to start if opted in.

`reporter` is an optional trusted executable and argument list. Give the
service access to the Sway/i3 session socket and the relative mouse device.
Omit `--mouse` for focus only, or use `--no-focus --mouse DEVICE LAYER`
for mouse only. Define the target layers in the layout. Transparent
positions exit the mouse layer; movement restores it for 800 ms by default.
`apps` maps app IDs and title aliases to layers. The manager accepts only
`focus` and `mouse` lines and clears overlays when the reporter exits.

Once the reporter is configured, change its layer assignments without editing
the service environment:

```sh
kmonad-device-manager settings set cfg_0123 '{"apps":{"firefox":"browser","docs":"reading"},"mouse_layer":"pointer","statistics":true}'
```

With an override, an empty or omitted `mouse_layer` disables the movement
overlay. Reporter arguments, title rules, device paths and `history_dir`
remain service settings. The API cannot supply executables or paths.

```sh
watch -n 1 kmonad-device-manager snapshot
kmonad-device-manager snapshot --json
```

The optional `typing` field of `snapshot.get` also supplies the CLI.
Each keyboard has its own speedometer. WPM estimates five printable
US-layout physical presses per word over the last 60 seconds, including
startup idle time. Shortcuts and remaps can affect this estimate.
`layer_seconds` credits each active one-second interval to the top layer
at sample time. Brief transitions can be missed. The dashboard shows seven
active dates; JSON retains up to 30. Statistics do not advance event cursors.

For persistence, provide an existing private absolute `history_dir`.
The manager saves aggregate summaries once per active minute and on
orderly child exit to `typing-<hash of external path or managed ID>.json` (0600).
An abrupt stop can lose recent activity. Stop the manager and remove those
files to erase history. Disabling collection leaves existing files intact.
Per-key counts cross a private pipe and are discarded after each sample.
Manager API clients can see aggregate activity and layer names. KeyboarDeer
owns live keyboard visualization, highlights and heatmaps.

## Remember the base layer and tapping-term offset

Use the configuration ID from `config list` as the settings key to cover all
managed revisions. ID entries take precedence over path entries. For example:

```ini
[Service]
Environment='KDM_ENGINE_SETTINGS={"cfg_0123":{"persist":true}}'
```

Restart the service to apply environment changes. KMonad writes
`engine/CONFIGURATION_ID.state` under the manager state directory
(`STATE_DIRECTORY` or `$XDG_STATE_HOME/kmonad-device-manager`, default
`~/.local/state/kmonad-device-manager`). Each external path has its own ID.
KMonad checks for changes every 250 ms, so abrupt stops may lose recent edits.
Locks and overlays are temporary. Disabling persistence retains the file.
Remove it with the service stopped to reset preferences or recover from an
invalid state file that prevents that keyboard starting.
