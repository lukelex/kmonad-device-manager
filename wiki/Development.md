# Development

All development commands in this guide run in Docker. Install Docker with
Compose support, clone the repository, and run commands from its root.

## Run tests locally

Run the complete containerized validation suite with:

```sh
docker compose run --rm test
```

CI enforces a minimum Go statement coverage threshold and publishes the full
coverage report as a workflow artifact.

The integration suite uses a fake KMonad process and temporary device files to
cover configuration parsing, concurrent devices, duplicate-device failover,
symlink target replacement, disconnect cleanup, configuration removal, crash
recovery, missing-KMonad errors, locking, completions, and service syntax.

To run only the Go tests in Docker:

```sh
docker compose run --rm dev go test ./...
```

To exercise cgroup behavior against a real delegated cgroup v2 subtree, pass
`KMONAD_TEST_CGROUP_ROOT` into the container:

```sh
docker compose run --rm \
  -e KMONAD_TEST_CGROUP_ROOT=/path/in/container dev \
  go test ./...
```

The cgroup test is skipped when that environment variable is not configured.

The complete container suite does not test a host user-systemd lifecycle. The
repository's systemd lifecycle test requires a logged-in host user session and
is therefore not available inside the development container.

Likewise, real keyboard discovery requires host input hardware and permissions;
the normal Docker tests use an injectable sysfs/evdev fixture instead.

## Build manually

Build the executable in the Docker development image:

```sh
docker compose run --rm dev \
  go build -buildvcs=false -trimpath -ldflags='-s -w' \
  -o kmonad-device-manager ./cmd/kmonad-device-manager
```

The output is written to the repository directory through the Compose volume.

## Release packages

Before tagging `vMAJOR.MINOR.PATCH`, set `pkgver` in `packaging/arch/PKGBUILD`,
date the corresponding changelog entry, and add `docs/releases/vMAJOR.MINOR.PATCH.md`.
The tag workflow tests the archives on amd64 and arm64 and the native packages
on x86-64 Arch and Debian stable before publishing.

`packaging/engine.lock` pins [KMonad 0.9.0](https://github.com/lukelex/kmonad/releases/tag/0.9.0) by commit. Linux
release jobs run `packaging/build-engine.sh` in Debian stable on each native
architecture. The archive, Debian and Arch packages share the same binaries.
Desktop CI builds `packaging/desktop-engine.lock` with Cabal from the post-0.9.0 merge `0988b0a` to retain macOS
device selection and Windows hook fixes absent from 0.9.0. Both kinds of
package install their chosen revision as `engine.lock`. The manager embeds the SHA-256
of its engine at link time and resolves `../lib/kmonad-device-manager/engines/<sha256>/`
relative to its own executable. Never strip or sign the engine after hashing it.
To roll back, reinstall the previous complete package and restart the service.

## Pinned Linux runtime acceptance

Run `KMONAD_TEST_RUNTIME=1 tests/acceptance/runtime-engine.sh /absolute/path/to/kmonad`
with the Linux executable from the release kit. The script checks its commit
against `packaging/engine.lock`. It requires Go, a C compiler, Linux uinput
headers, `jq`, access to `/dev/uinput`, and read permission for new evdev nodes.

The test launches an isolated manager with two temporary virtual keyboards.
It checks hotplug during a burst of changes, cursor replay, runtime commands,
statistics, compatible reload, invalid edits, preference round-trips and state
reset. By default it sends no keypresses. Set `KMONAD_TEST_HELD=1` as well
to hold F24 across edits. The helper checks that its virtual input is grabbed
before sending F24. Both tested bindings use F24 only to hold a temporary
layer. The test checks the press count and layer release, and never targets a
physical keyboard.

## Interactive Docker environment

Build the development image and open an interactive shell:

```sh
docker compose run --rm dev bash
```

Run the complete containerized validation suite:

```sh
docker compose run --rm test
```

The Compose environment is intended for building and testing the manager. It
does not expose host keyboard devices or run the systemd user service.
