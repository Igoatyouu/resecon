# Changelog

All notable changes to resecon are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [0.5.3] - 2026-12-02

### Security

- New profiles check the server certificate again. The first connection to a server with a self-signed certificate stops before anything is sent and shows the certificate's SHA-256 fingerprint; once you confirm it (**Trust and Connect** in the app, `resecon trust` on the command line, with the profile's password if one is saved), it is pinned. A certificate that differs from the pinned one stops the connection. For profiles that have the check off, such as those created by 0.5.2, the app offers to turn it on.
- Ticking **Do not verify the certificate** asks for confirmation first.
- A saved password is no longer reused when the server, hub, user, authentication, proxy or certificate check of a profile changes: type it again. Before, a program that could reach the daemon's socket could send it to a server of its choice.
- The daemon no longer returns the HTTP proxy password. The app has a separate **Proxy password** field.
- SOCKS5 and port forwards listen only on this computer, unless the profile sets `allow_remote = true` (a SOCKS5 server open to the network also needs a user name and password).
- DNS domains pushed by the hub that are public suffixes (`com`, `co.uk`, …) are ignored; names outside the public DNS (`corp`, `lan`, `home.arpa`) still work. Routes pushed to public addresses are applied only with `nic.accept_public_routes = true`.
- Host names of servers and proxies must be ASCII (internationalized names in their `xn--` form), so that a look-alike name cannot pass for the saved one.
- macOS: resecon no longer changes or deletes routes it did not add, such as those of another VPN or of the local network. With `default_gateway`, a route of another VPN that takes all traffic stops the connection instead of being taken over.
- With `default_gateway`, IPv6 traffic outside the local networks is blocked, since resecon carries only IPv4, and the server is reached over IPv4. The routes that stay after a daemon is killed (the route to the server, the IPv6 block) are removed when it starts again.
- macOS updates: the installer checks the download again as administrator, on a copy only the administrator can write, installs from that copy and registers the daemon from it. The app in `/Applications` then belongs to the administrator.
- From this version on, the app installs only updates signed with the resecon release key, which is kept off GitHub: someone who took over the GitHub account or the repository could not publish an update the app installs. See [Signed releases](https://github.com/Igoatyouu/resecon/blob/main/docs/updates.md#signed-releases).
- Messages from the server during the connection are limited to 8 MB.
- Releases are built with the latest patch release of Go 1.27 and scanned with govulncheck; the workflows use actions pinned to a commit.

### Added

- `resecon trust <profile> [sha256]`.
- The connection info shows how the server certificate is checked, and the fingerprint of a refused one.
- Builds can turn in-app updates off: `-ldflags "-X github.com/Igoatyouu/resecon/internal/update.Repo="`.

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

[0.5.3]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.3
[0.5.2]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.2
[0.5.1]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.1
[0.5.0]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.0
