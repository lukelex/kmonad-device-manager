# Upgrading from v1 to v2

If you use the Linux systemd service to run existing `.kbd` files, **keep your
files and service configuration**. You don't need to adopt files or run an API
client. The manager still validates each mapping before launch and supervises
each keyboard independently.

If you maintain scripts, monitoring or an API client, review the changes below
before upgrading from v1.3.2.

## Upgrade and check your keyboards

1. Update the manager using your [installation method](Installation).
2. On Linux, restart the running service with `systemctl --user restart kmonad-device-manager.service`. Remapping pauses briefly.
3. Run `kmonad-device-manager version` to check the installed CLI and
   `kmonad-device-manager manager get --json` to check the running manager's `manager_version`.
4. Run `kmonad-device-manager status` and check your mappings. Use
   `kmonad-device-manager doctor` to investigate problems.

## Changes for scripts and API clients

**Manager v2 still negotiates API v1.** The protocol number alone won't tell
you which request rules apply. Check `manager_version` during negotiation and
use the advertised capabilities for optional features.

### Adopting a file requires its revision

In v1, `config adopt ID` could adopt a file that changed after you inspected it.
In v2, use the external ID and `content_revision` from the same listing.
Replace the example values below with yours:

```sh
kmonad-device-manager config list --json
kmonad-device-manager config read cfg_0123 12345
kmonad-device-manager config adopt cfg_0123 12345 --name 'Imported keyboard'
```

For `configuration.adopt`, pass `content_revision` as `expected_revision`.
If you get `stale_revision`, list and inspect the changed file before retrying
with a new idempotency key. For clients supporting both versions, use the old
adoption request only with a v1 manager.

### Resuming events requires a complete cursor

`events subscribe --after 42` alone no longer works. Choose one form:

```sh
# Live events only
kmonad-device-manager events subscribe --json
# Resume on either version with IDs from the same snapshot
kmonad-device-manager events subscribe --after 42 --server srv_0123 --json
# Resume on v2 with the token from a snapshot or event
kmonad-device-manager events subscribe --cursor "$CURSOR" --json
```

For `events.subscribe`, send `{}`, both `after_event_id` and `after_server_id`,
or just `cursor`. Save the opaque token from `event_cursor.cursor` in a snapshot
or `cursor` in an event. On `manager.resync_required`, fetch a fresh snapshot.
Use `watch --json` if you want the CLI to handle reconnects and resyncs.

### Other automation changes

| If you use… | What to change |
| --- | --- |
| `validate`, `apply` or configuration mutations | An unsuccessful outcome now exits **1**. Handle that status explicitly, especially under `set -e`. Read structured results from stdout even on failure; check stderr for request errors. |
| `configuration.set_enabled` | Always send `enabled: true` or `enabled: false`. Missing or null values are rejected. |
| Text from `config list` | New columns show enabled state and revisions. Use `--json` instead of parsing column positions. |
| Log alerts | Replace `cgroup_attach_failed` and `cgroup_cleanup_failed` with `resource_attach_failed` and `resource_cleanup_failed`. |
| Custom installations | Local clients verify the server user. Check ownership of private state and snapshot directories and replace symlinks there with real files or directories. |

## What's new

- **Managed configurations:** `config model` retrieves an editable model,
  `config diff` previews edits, `config history` lists committed revisions and
  `config rollback` validates a retained model before restoring it. History
  starts with the first update after upgrading. It doesn't reconstruct v1 edits.
- **Devices and operations:** Inspect one device with `device get`, identify
  a keyboard, scan capabilities or probe a key. Use `operation list`, `get`,
  `wait` and `cancel` to track work. Virtual outputs named by external files
  no longer appear as extra input keyboards.
- **CLI and API:** Try `help COMMAND ACTION` for focused help. Candidate models
  and KMonad text can come from stdin using `-`. JSON errors include retry and
  conflict details. A published JSON Schema describes API v1 messages.
- **macOS and Windows:** Experimental desktop builds offer inventory,
  identification, probes and one shared mapping. Selecting a physical keyboard
  doesn't isolate its input. Check the platform limits before enabling capture.

See the [command reference](Command-Reference), [API v1 contract](Manager-API-v1)
and [full changelog](https://github.com/lukelex/kmonad-device-manager/blob/v2.0.0/CHANGELOG.md).
