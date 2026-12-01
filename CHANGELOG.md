# Changelog

All notable changes to resecon are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [0.5.2] - 2026-12-01

### Added

- Change the order of the profiles in the connection manager: drag a row (by its ≡ handle or anywhere in it), use **Move Up** / **Move Down** in the toolbar or the right-click menu, or press Cmd+↑ / Cmd+↓. The menu bar and `resecon status` use the same order, which is saved in the config file. Connections are not interrupted.
- Connection manager: a message when there is no profile yet, a banner when the daemon cannot be reached, a hint line about double-click and reordering, and Cmd+Backspace to delete a profile.
- If the daemon runs an older version than the app, the app says so and shows the command that updates it, instead of failing silently.

### Changed

- New profiles start with **Do not verify the certificate** ticked, since SoftEther servers usually have a self-signed certificate. A pinned certificate (`cert_sha256`) is still checked; pinning is recommended, see [Server certificate](https://github.com/Igoatyouu/resecon/blob/main/docs/configuration.md#server-certificate).

## [0.5.1] - 2026-12-01

### Added

- Homebrew packages in [Igoatyouu/homebrew-tap](https://github.com/Igoatyouu/homebrew-tap): `brew install --cask resecon` on macOS, `brew install resecon` on Linux. The release workflow updates them for every release. See the [installation steps](https://github.com/Igoatyouu/resecon#installation).
- Up-to-date screenshots in the documentation.

## [0.5.0] - 2026-12-01

First release of resecon, the fork of [secon](https://github.com/mikuta0407/secon) 0.2.0.

### Added

- RADIUS and NT domain authentication (**RADIUS / NT domain authentication** in the app, `auth = "radius"` in the config file).
- Routes (DHCP options 121 and 249) and DNS domains (options 15 and 119) pushed by the hub are applied in NIC mode.
- In-app updates on macOS: resecon checks this repository's releases at start and once a day, offers the update, and installs it on confirmation after checking its SHA-256 and code signature. Menu items **Check for Updates…** and **Check for Updates Automatically**.
- macOS: the daemon starts on demand when the app or the `resecon` command needs it, and **Quit** disconnects the VPNs and stops it. **Quit (Keep VPNs Connected)** leaves them up.
- Double-click a profile in the connection manager to connect or disconnect it.
- Installing resecon over secon stops the secon daemon, copies its profiles and replaces its Start at Login entry. See [Migrating from secon](https://github.com/Igoatyouu/resecon/blob/main/docs/migrating-from-secon.md).
- Rewritten documentation in English, with separate macOS and Linux instructions.

### Changed

- Renamed to resecon: binaries `resecon` and `resecon-gui`, `resecon.app`, `/etc/resecon`, `/var/run/resecon.sock`, `resecon.service`, bundle id `io.github.igoatyouu.resecon`.
- resecon announces itself as client build 9798 (the official 4.42 client), so hubs that require a recent client build accept it.
- Release archives are zip files. The macOS archive contains only `resecon.app`.
- The app is in English only.

### Security

- The root daemon now runs a copy of `resecon` that only root can write (`/Library/PrivilegedHelperTools` on macOS, `/usr/local/libexec/resecon` on Linux). Before, it ran the binary inside the app or in Homebrew, which any program running as the user could replace to get root.
- DNS domains pushed by DHCP are accepted only if they are plain host names. Before, a crafted domain could add commands to the `scutil` script run as root on macOS.
- Routes pushed by DHCP wider than `/8` are ignored, so a hub, or another client on it answering DHCP, cannot capture all traffic.
- Updated `golang.org/x/image` and `golang.org/x/net` to fix known vulnerabilities.

[0.5.2]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.2
[0.5.1]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.1
[0.5.0]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.0
