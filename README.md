# resecon

[![Latest release](https://img.shields.io/github/v/release/Igoatyouu/resecon)](https://github.com/Igoatyouu/resecon/releases/latest)
[![License](https://img.shields.io/github/license/Igoatyouu/resecon)](LICENSE)

A SoftEther VPN client for macOS and Linux, written in Go.

resecon connects to a SoftEther VPN Server (4.x and 5.x) either as a **virtual network interface**, so every app on your machine reaches the VPN, or as a **local SOCKS5 proxy** that needs no root and leaves your system routes alone. It comes with a menu bar app on macOS and a command-line tool on both systems.

![Connection manager](docs/images/en/manager.png)

## Features

- **Two connection modes**: a virtual network interface (`nic`: TAP on Linux, utun on macOS) or a userspace TCP/IP stack exposed as a SOCKS5 proxy (`socks`)
- **Authentication**: password, RADIUS / NT domain, anonymous
- **Routing**: filters hub routes and uses VPN DNS when enabled, adds your own routes, can send all traffic through the VPN
- **Port forwarding** to hosts behind the VPN, in both modes, for apps without SOCKS support such as RDP clients
- **Static addresses** for hubs without a DHCP server
- **HTTP proxy** support to reach the VPN server
- **Certificate pinning** for self-signed servers
- **SSH host keys per VPN**: machines of two VPNs that share an address no longer trigger SSH's "host identification has changed" warning ([how](docs/ssh.md))
- **Automatic reconnection**, and profiles that connect at startup
- **In-app updates** on macOS, from this repository's releases only

## Installation

**Company deployment** — Use the [managed configuration and rollout checklist](docs/managed.md) with resecon 0.6.2 or later.

For manual installation, download `SHA256SUMS` and `SHA256SUMS.sig` alongside the zip. [Verify the signature and the archive](docs/updates.md#verifying-a-download) before extracting or using `sudo`. Stop if anything is missing or fails verification.

### macOS

Requires macOS 12 or later on Apple Silicon.

#### With Homebrew

```sh
brew tap igoatyouu/tap
brew trust igoatyouu/tap
brew install --cask resecon
sudo "$(brew --prefix)/bin/resecon" service install
```

The last command registers the VPN daemon and asks for your password. It registers the system daemon, which runs as root so that every program reaches the VPN with no setting. If you do not want a daemon running as root, `resecon service install --user` registers a user daemon instead: SOCKS5 proxy only, and each program that must reach the VPN (SSH, Firefox, curl...) has to be configured by hand. See [System or user daemon](docs/daemon.md#system-or-user-daemon). `brew trust` is needed once: Homebrew does not load third-party taps you have not approved.

#### From the release

1. Download `resecon-<version>-macos-arm64.zip` from the [latest release](https://github.com/Igoatyouu/resecon/releases/latest).
2. Verify the archive as described above, extract it and move `resecon.app` to `/Applications`.
3. The app is signed ad hoc and lacks Apple notarization. If Gatekeeper blocks it, keep the protection enabled and use a build approved by your IT team.
4. Register the VPN daemon. It asks for your password:

   ```sh
   sudo /Applications/resecon.app/Contents/MacOS/resecon service install
   ```

   It registers the system daemon, which runs as root so that every program reaches the VPN with no setting. If you do not want a daemon running as root, `resecon service install --user` registers a user daemon instead: SOCKS5 proxy only, and each program that must reach the VPN (SSH, Firefox, curl...) has to be configured by hand. See [System or user daemon](docs/daemon.md#system-or-user-daemon).

5. Optional: to type `resecon` in a terminal, link the command into your `PATH`:

   ```sh
   sudo mkdir -p /usr/local/bin
   sudo ln -sf /Applications/resecon.app/Contents/MacOS/resecon /usr/local/bin/resecon
   ```

### Linux

Requires `amd64` or `arm64`, systemd, and systemd-resolved (`resolvectl`) for VPN DNS.

#### With Homebrew

```sh
brew tap igoatyouu/tap
brew trust igoatyouu/tap
brew install resecon
sudo "$(brew --prefix)/bin/resecon" service install
```

#### From the release

1. Download the archive for your CPU from the [latest release](https://github.com/Igoatyouu/resecon/releases/latest). Verify it as described above. In a new private directory, use the actual version and CPU for your download.

   ```sh
   VERSION=vX.Y.Z ARCH=amd64
   unzip "resecon-$VERSION-linux-$ARCH.zip" resecon
   sudo install -m 755 resecon /usr/local/bin/resecon
   ```

2. Register the VPN daemon:

   ```sh
   sudo resecon service install
   ```

   It registers the system daemon, which runs as root so that every program reaches the VPN with no setting. If you do not want a daemon running as root, `resecon service install --user` registers a user daemon instead: SOCKS5 proxy only, and each program that must reach the VPN (SSH, Firefox, curl...) has to be configured by hand. See [System or user daemon](docs/daemon.md#system-or-user-daemon).

The tray app is not part of the Linux release. [Build it from source](docs/development.md#building) if you want it.

## Getting started

### macOS

1. Open **resecon** from Launchpad. The connection manager opens.
2. Click **New**. Fill in the server (`host:port`), the virtual hub, and your user name. New profiles prompt for the password at connection time. Tick **RADIUS / NT domain authentication** if your account uses it.
3. Choose the mode: **NIC** to reach the VPN from every app, **SOCKS** for a local proxy only. Click **Save**.
4. Double-click the profile to connect. The menu bar icon turns green while a profile is connected.

### Linux

1. Add a profile to `/etc/resecon/config.toml`. The file was created with commented examples:

   ```sh
   sudoedit /etc/resecon/config.toml
   ```

   ```toml
   [[profile]]
   name = "office"
   server = "vpn.example.com:443"
   hub = "VPN"
   user = "alice"
   ask_password = true
   mode = "nic"
   ```

2. Load it and connect:

   ```sh
   resecon reload
   resecon connect office
   resecon status office
   ```

   If you get `permission denied`, see [Permissions](docs/daemon.md#permissions).

## Updating

### macOS

resecon checks this repository for a new release when it starts and once a day. When there is one, it offers it in the connection manager: click **Install and Restart**. Nothing is downloaded or installed without your confirmation. [Updates](docs/updates.md) explains what is checked and how to turn it off.

This is the same with Homebrew: the app updates itself, so `brew upgrade` leaves it alone, as it does for other apps that update themselves.

### Linux

With Homebrew:

```sh
brew upgrade resecon
sudo "$(brew --prefix)/bin/resecon" service install
```

From the release: install the new binary as in [Installation](#linux), then run `sudo resecon service install`.

`service install` makes the daemon run the new version. See [Daemon](docs/daemon.md#why-the-daemon-runs-its-own-copy-of-resecon) for why it is needed.

## Uninstalling

### macOS

With Homebrew (`--zap` also deletes your profiles and settings):

```sh
brew uninstall --cask --zap resecon
```

From the release:

```sh
sudo /Applications/resecon.app/Contents/MacOS/resecon service uninstall
rm -rf /Applications/resecon.app ~/Library/LaunchAgents/io.github.igoatyouu.resecon-gui.plist
sudo rm -rf /etc/resecon /usr/local/bin/resecon
```

### Linux

```sh
sudo resecon service uninstall
brew uninstall resecon               # with Homebrew
sudo rm -f /usr/local/bin/resecon    # from the release
sudo rm -rf /etc/resecon
```

`/etc/resecon` holds your profiles and passwords: keep it if you plan to reinstall.

## Documentation

| Page | Covers |
|---|---|
| [Configuration](docs/configuration.md) | Profiles, modes, routes, DNS, static addresses, certificates, proxies, port forwards |
| [App](docs/app.md) | Menu bar app, connection manager, profile editor |
| [Command line](docs/cli.md) | Every `resecon` command |
| [SSH host keys per VPN](docs/ssh.md) | Separate `known_hosts` files for machines of two VPNs with the same address |
| [Daemon](docs/daemon.md) | System and user daemons, permissions, files, logs |
| [Updates](docs/updates.md) | How in-app updates work and what they trust |
| [Troubleshooting](docs/troubleshooting.md) | Common errors and how to fix them |
| [Migrating from secon](docs/migrating-from-secon.md) | Moving an existing secon install to resecon |
| [Development](docs/development.md) | Building, testing, releasing |
| [Architecture](docs/architecture.md) | How resecon is put together |
| [Protocol](docs/protocol.md) | Notes on the SoftEther client protocol |

Changes between versions are listed in the [changelog](CHANGELOG.md). To report a security issue, see [SECURITY.md](SECURITY.md).

## Limitations

- No certificate authentication yet
- One TCP connection per session, no UDP acceleration
- IPv4 only. With `default_gateway`, IPv6 traffic outside your local networks is blocked so that it cannot go around the VPN
- Tested against SoftEther VPN Server 4.42 and 5.01

## Credits and license

resecon is a fork of [secon](https://github.com/mikuta0407/secon) by mikuta0407, licensed under the [Apache License 2.0](LICENSE) like the original. See [NOTICE](NOTICE).

resecon is an independent implementation of the SoftEther VPN protocol and contains no SoftEther VPN source code. It is not affiliated with the SoftEther VPN Project.
