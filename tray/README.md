# KMonad Tray

Install the manager first. Download the ZIP for your OS from the **Desktop
tray** Actions run and extract it to a permanent directory. Run
`bin/kmonad-tray` (Linux), `bin/kmonad-tray.exe` (Windows) or the macOS
app bundle. Linux requires Qt 6.4+ Widgets and a desktop tray host (on
GNOME, enable an AppIndicator extension). Desktop packages are unsigned.

The app looks for `kmonad-device-manager` in the desktop installer's
per-user bin directory and then on PATH. Set `KMONAD_MANAGER_BIN` to an
absolute path in your desktop session to override this. The tray uses
the same runtime environment and permissions as the CLI.

Click to inspect keyboards. Expand a row for details. Right-click for
diagnostics, refresh, the configuration folder, and mapping controls.
Linux menus also show status for panels that combine clicks. Confirming
a mapping change updates the saved revision immediately. External files
are read-only. Shared supervision on macOS and Windows is experimental.

Amber indicates a problem, gray means the service is unavailable. Alerts
wait ten seconds. Failures starting within two seconds of each other
share a notification once each has lasted ten seconds. Recovery
notifications follow reported incidents.
Offline inventory comes from local discovery. The tray reconnects on
its own. Notification delivery depends on desktop permissions.

**Start at login** is optional. Turn it off before moving or removing the
app. **Quit tray** leaves the manager running.

## Build

Use CMake 3.21+, a C++17 compiler and Qt 6 Widgets and Test (Qt 6.5+ on
macOS and Windows for deployment).

```sh
cmake -S tray -B build -DCMAKE_BUILD_TYPE=Release
cmake --build build --config Release
ctest --test-dir build -C Release --output-on-failure
cpack --config build/CPackConfig.cmake -C Release
```

When the manager reports live keyboard state, the tray shows the active layer,
locks and macro recording (`REC`). Expand a keyboard for its base, layer stack
and tapping-term offset. Under **Mappings**, enter a layer name to set the base
or lock or unlock a layer, or enter a millisecond offset (0 resets). Persistence applies
to base and offset only when enabled in the manager.

Use **Mappings → Engine preferences** to edit a running keyboard's settings.
Saving replaces the override and restarts that keyboard. The automatic layers
field accepts the JSON fields `apps`, `mouse_layer`, `mouse_timeout_ms` and
`titles` described in [automatic layers](../docs/typing.md).
