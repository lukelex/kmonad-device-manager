# Upgrading from v2 to v3

Linux release packages now run a verified copy of KMonad 0.9.0. They leave
your system KMonad in place and never use it as a fallback. If your layouts
require a custom engine, use a [source build](Installation#linux-build-from-source).
Local API clients can continue using API v1.

## Moving from v3.0 to v3.1

Keep the v3.0 layout directory and restart the service. Direct bundled engines
expose live status. `settings get CONFIGURATION_ID --json` reports available
flags and active features. External system engines require an explicit opt-in
for control. Existing trusted reporters take precedence over built-in sources.
For managed configurations, new typing history files use the stable ID instead
of a revision-specific path. Earlier history remains on disk. See the
[command reference](Command-Reference#settings) for exporting preferences,
restoring service defaults and clearing saved runtime state.

## Keep your existing layouts

Before upgrading, check `~/.config/kmonad-device-manager/env` (under
`$XDG_CONFIG_HOME` if set). Keep any existing `KMONAD_CONFIG_DIR` setting.
If you relied on the old default, add a line pointing to your current
directory, using its absolute path. For example:

```ini
KMONAD_CONFIG_DIR=/home/alex/.config/kmonad
```

Without an explicit directory, bundled installs look in
`~/.config/kmonad-device-manager/configs`. You can leave your files in
place when you set the directory explicitly.

## Upgrade and verify

Follow [Installation](Installation) for your installation method. Debian
users only need the manager package. Arch users can keep system KMonad
for other uses. If you use the archive installer, it preserves your
directory setting unless you pass `--config-dir`.

For an existing Linux user service, run:

```sh
systemctl --user daemon-reload
systemctl --user restart kmonad-device-manager.service
kmonad-device-manager --doctor --json
kmonad-device-manager snapshot --json
```

Check the engine source and confirm your keyboards have their expected
mappings. If mappings are missing, check the directory first. If engine
verification fails, reinstall the complete package or archive.
