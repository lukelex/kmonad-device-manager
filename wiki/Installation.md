# Installation

KMonad Device Manager is a Linux **systemd user service**. Every installation
method installs the manager on the host; Docker is only an optional way to
produce the binary. You must also have KMonad installed and have one or
more `.kbd` files containing an `input (device-file "...")` declaration.

## Choose an installation method

| Method | Best for | Go required? |
| --- | --- | --- |
| Arch or Debian release package | Current Arch or Debian stable, x86-64 | No |
| Release archive | Most users on other distributions | No |
| Source installer | Users who want to build locally | Yes |
| Docker-assisted source build | Reproducible builds without local Go | Docker only |

All methods install the same static manager executable. The installer also
configures the `input` and `uinput` groups, the udev rule, the `uinput` kernel
module, the systemd user service, shell completions, and the man page.

## Prerequisites

Before installing, install [KMonad](https://github.com/kmonad/kmonad) with your
distribution's package manager or its upstream instructions. The installer
checks that `kmonad` is available. On Arch Linux, the source and archive
installers can install it automatically with `--install-kmonad`.

The host also needs a user systemd session, `sudo`, and the usual Linux tools
provided by `util-linux`, `shadow`, and `systemd`. The installer must be run as
your regular user, not as root.

## Native packages: Arch and Debian

Download the packages for your distribution from [GitHub Releases](https://github.com/lukelex/kmonad-device-manager/releases).
In a directory containing only the selected release's files, verify the downloads
with `sha256sum --ignore-missing -c SHA256SUMS` and optionally
`gh attestation verify FILE --repo lukelex/kmonad-device-manager`.

On Arch x86-64, pacman installs KMonad from Extra as a dependency:

```sh
sudo pacman -U ./kmonad-device-manager-*-x86_64.pkg.tar.zst
```

On Debian stable amd64, download **both** `.deb` files:

```sh
sudo apt install ./kmonad-device-manager_*.deb ./kmonad-device-manager-kmonad_*.deb
```

The second package builds upstream KMonad from verified source and provides
`kmonad`. Omit it if a compatible package already provides KMonad. A manually
copied executable does not satisfy apt. To upgrade either distribution, repeat
the install command with the new downloads and restart your user service.

### Device access and first start (all methods)

```sh
sudo usermod -aG input,uinput "$USER"
sudo modprobe uinput
sudo udevadm control --reload-rules
sudo udevadm trigger --action=add --subsystem-match=misc --sysname-match=uinput
```

Log out and back in. Stop any standalone KMonad processes, then run:

```sh
systemctl --user enable --now kmonad-device-manager.service
```

### Migrating a script installation to a package

Run `./uninstall.sh` from the **new** release archive or checkout. It disables
the old user unit and preserves `~/.config/kmonad-device-manager/env` even if
the original extraction directory is gone. Install the package and run `systemctl --user daemon-reload`
before enabling the vendor unit. Remove the old `/etc/udev/rules.d/70-kmonad-uinput.rules`
and `/etc/modules-load.d/uinput.conf` only if they are unmodified installer copies;
otherwise they override the package defaults.

## Linux: release archive

1. Download the archive for your architecture from the project's [GitHub
   Releases](https://github.com/lukelex/kmonad-device-manager/releases). Use
   `amd64` for x86-64 systems and `arm64` for 64-bit ARM systems.
2. Verify the archive. Release files include SHA-256 checksums, an SPDX SBOM,
   and GitHub artifact attestations. From the directory containing the release
   files, run:

   ```sh
   sed 's#dist/##' kmonad-device-manager-VERSION-linux-ARCH.sha256 \
     | sha256sum -c -
   ```

   Replace `VERSION` and `ARCH` with the names in the downloaded file. If you
   downloaded the combined `SHA256SUMS` file, verify all downloaded archives
   with `sha256sum --ignore-missing -c SHA256SUMS`.
3. Extract and run the installer:

   ```sh
   mkdir kmonad-device-manager-release
   tar -xzf kmonad-device-manager-VERSION-linux-ARCH.tar.gz \
     -C kmonad-device-manager-release
   cd kmonad-device-manager-release
   ./install.sh --binary ./kmonad-device-manager
   ```

   You can now delete the extraction directory. On Arch Linux,
   add `--install-kmonad` if it is not installed:

   ```sh
   ./install.sh --binary ./kmonad-device-manager --install-kmonad
   ```

   To verify release provenance, use `gh attestation verify <archive>
   --owner lukelex`.

Choose a different configuration directory with, for example,
`--config-dir "$HOME/dotfiles/kmonad"`.

Re-running the installer updates only the managed `KMONAD_CONFIG_DIR` setting
and preserves other settings. Use `--force` to replace a previous installation's
symlinks or changed service/completion files. Follow the first-start steps above.

The default configuration directory is `~/.config/kmonad`; existing files are
never changed.

## Linux: build from source

Install Go 1.27 or newer, clone the repository, and run the installer:

```sh
git clone https://github.com/lukelex/kmonad-device-manager.git
cd kmonad-device-manager
git checkout vVERSION  # replace with the release tag you want
./install.sh
```

The installer builds with `CGO_ENABLED=0`, installs the resulting binary as
`~/.local/bin/kmonad-device-manager`, and configures the host integration. To
build manually instead:

```sh
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' \
  -o kmonad-device-manager ./cmd/kmonad-device-manager
./install.sh --binary ./kmonad-device-manager
```

Do not run the manager inside the source tree as a substitute for installation:
the service needs host access to input devices, `uinput`, and the user systemd
session.

## Docker-assisted source build

The repository includes a Dockerfile that produces the same static release
binary used by CI. Docker builds the artifact, but the resulting manager must
be installed and run on the host.

From a repository checkout, build the release stage and copy out the binary:

```sh
docker build --target release -t kmonad-device-manager-build .
container_id="$(docker create kmonad-device-manager-build)"
docker cp "$container_id:/kmonad-device-manager" ./kmonad-device-manager
docker rm "$container_id"
chmod +x ./kmonad-device-manager
```

Install the extracted binary on the host:

```sh
./install.sh --binary ./kmonad-device-manager
```

For a versioned build, pass the version used by the executable:

```sh
docker build --target release --build-arg VERSION=1.2.3 \
  -t kmonad-device-manager-build .
```

Docker does **not** provide the host's input devices, `uinput`, udev, groups,
or user systemd service. Do not run the manager as a Docker container.

## Configuration and first start

Place `.kbd` files in `~/.config/kmonad`, or pass `--config-dir PATH` to the
installer. On a new installation, log out and back in so the new group
membership reaches the user session. Then check the setup:

```sh
kmonad-device-manager --doctor
kmonad-device-manager --status
```

For keyboard configuration files and runtime settings, see the [keyboard
configuration guide](https://github.com/lukelex/kmonad-device-manager/wiki/Keyboard-Configuration).

The full local manual is available after installation with:

```sh
man kmonad-device-manager
```

## Uninstall

For native packages, disable the service with `systemctl --user disable --now
kmonad-device-manager.service`, then use `sudo pacman -R kmonad-device-manager`
or `sudo apt remove kmonad-device-manager`. The Debian companion can be removed
separately. For source or archive installs, run:

```sh
./uninstall.sh
```

This removes only the user service, manager binary, completion files, and
man page. It leaves the environment file, KMonad, keyboard configs, group membership,
and system udev settings intact.

## AppImage

An AppImage is not provided. It is a poor fit for this project because it only
bundles the manager executable; it cannot replace the separately installed
KMonad dependency or configure host input permissions, udev, `uinput`, and the
systemd user service. Release archives and the installer provide the same
single-binary convenience while handling those host requirements correctly.
