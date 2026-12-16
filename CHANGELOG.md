# Changelog

All notable changes to resecon are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [0.6.2] - 2026-12-16

### Security

- Add [managed system services](https://github.com/Igoatyouu/resecon/blob/v0.6.2/docs/managed.md) with locked profiles, mandatory certificate pins and password prompts, restricted local listeners, and explicit network policy.
- Validate service settings before replacement, tighten socket access on failed group changes and revoke old control connections.
- **Migration** — Enable `nic.dns` explicitly and set `dns_domains` if internal names relied on DHCP split DNS. New GUI profiles prompt for the VPN password.
- Exclude diagnostics from production builds, protect terminal input and require pinned certificates for diagnostic RADIUS authentication.
- Require signed updates, bound zip extraction and verify release archives before publication and Homebrew updates. Preserve macOS quarantine.

## [0.6.1] - 2026-12-15

### Security

- If you use `resecon ssh-config`, run it again after updating. Until then, the config of 0.6.0 keeps working as in 0.6.0, and `ssh` prints a line asking to write it again.
- SSH host keys per VPN: a host that resecon cannot place in one VPN (two profiles hold its address, another route wins, a jump host, the daemon not running) is now checked against the usual `known_hosts` only. 0.6.0 also accepted a key from any profile's file there, so a machine of one VPN could pass for one of another VPN with the same address. A line on the terminal now says when a host in a connected profile's networks gets no profile, and why. Through a jump host, only an IP address is checked: a host name is not sent to this computer's DNS.
- SSH host keys per VPN: a profile's `known_hosts` file is now bound to its server and hub, not only its name. A profile deleted and created again with the same name for another VPN, or moved to another server or hub, no longer inherits the keys learned through the old one. `resecon ssh-config` lists the files no profile uses any more. The files of 0.6.0 are among them: the first connection to each machine asks for its key again, or see [Coming from 0.6.0](docs/ssh.md#coming-from-060) to keep them.
- The warning `resecon route` prints at each SSH connection replaces control, format and separator characters, so a profile name cannot send escape sequences to the terminal or reorder the line.
- `golang.org/x/net` 0.65.0, and built with Go 1.27.5 (GO-2026-7037, GO-2026-7038, GO-2026-7039, GO-2026-7049, GO-2026-7051, GO-2026-7052).

### Fixed

- The networks a `nic` profile lists in its status (and that `resecon route` uses) are now only the routes resecon added: a route that already existed, which resecon leaves as it is, was listed too although its traffic may go elsewhere. Those are now listed apart, under **Routed elsewhere**.

## [0.6.0] - 2026-12-15

### Added

- SSH host keys per VPN: `resecon ssh-config` writes `~/.ssh/resecon/config`, to include at the top of `~/.ssh/config`. Each profile in `nic` mode then has its own `known_hosts` file: a host reached through its VPN (a private address in its networks, not through a jump host) is checked against that file and the usual `known_hosts`, never against another VPN's, so that machines of two VPNs with the same address no longer stop SSH with "REMOTE HOST IDENTIFICATION HAS CHANGED". SSH still checks every key; other hosts are checked against the usual `known_hosts` and every profile's file. Needs OpenSSH 9.6 or later (or the fix of CVE-2023-51385, which `ssh-config` checks). See [SSH host keys per VPN](docs/ssh.md), which also shows the old lines of `known_hosts` to remove once.
- `resecon route <host>` shows which connected profile reaches a host, or why none does.
- `resecon status <profile>` and the app show the networks a `nic` profile routes through the VPN besides its subnet: its `nic.routes` and the routes pushed by the hub that were applied.

## [0.5.5] - 2026-12-07

### Security

- `nic` mode with `default_gateway`: if IPv6 cannot be blocked, or the VPN's DNS servers cannot be set, the connection now fails and undoes its routes. Before, resecon logged the error and showed the profile as connected while IPv6 traffic or DNS lookups could leave through the usual network. A computer without IPv6 is not an error. With `dns` on, a hub that gives no DNS server (and no `nic.static.dns`) also stops the connection. An IPv6 route to `::/1` or `8000::/1` that is already there (another VPN) stops it too, like the IPv4 ones.
- RADIUS profiles (`auth = "radius"`) send their password to the server as it is, inside TLS: they now connect only to a pinned certificate (`cert_sha256`). A certificate the system trusts, or the check turned off (`insecure_skip_verify`), is no longer enough: the first connection stops and shows the fingerprint, to pin with **Trust and Connect** or `resecon trust <profile>`, as for a self-signed certificate. A saved password is asked for again at that point. When the server's certificate is renewed, the connection stops again until the new one is pinned.
- New profile setting **Ask for the password at each connection** (`ask_password = true`): the password is not saved in the config file; the app and `resecon connect` ask for it, and the daemon keeps it in memory until the profile is disconnected. A password the server refuses is not tried again. Such a profile cannot connect automatically. For RADIUS accounts, whose password is often the company account's.
- The config file no longer holds the VPN password of profiles that use the SoftEther password authentication, only `password_hash`: the hash the SoftEther login is computed from (`SHA0(password + USER)`, as the official client saves it). It still lets anyone who reads it connect to that VPN, but no longer gives the password, which may be used elsewhere. The SOCKS5 password is saved as a PBKDF2-SHA256 hash. The daemon converts the passwords of an existing file when it starts or reloads it (the file is rewritten, without its comments). Earlier versions cannot read `password_hash`: to go back to one later, keep a copy of the config file from before the update. RADIUS and HTTP proxy passwords stay in the file as they are, since they are sent as they are; for RADIUS, see **Ask for the password at each connection**.
- Without `default_gateway`, VPN DNS servers that cannot be set are shown as a warning in the profile's status (app, menu and `resecon status`), instead of only in the log.

### Changed

- The Homebrew cask, the formula and the README present the two daemons: the system daemon first (every program reaches the VPN with no setting), then the user daemon for those who do not want a daemon running as root, which offers only a SOCKS5 proxy that each program must be configured to use. [Daemon](docs/daemon.md#system-or-user-daemon) shows how to set up SSH, Firefox, curl and git for it.

## [0.5.4] - 2026-12-02

### Security

- `nic` mode: the subnet assigned by the hub's DHCP server is checked like the routes it pushes. A mask wider than `/8` (such as `128.0.0.0`, or a mask that is not a run of ones) is refused, and so is a subnet of public addresses unless `nic.accept_public_routes` or `default_gateway` is set. Before, the hub, or another client on it answering DHCP first, could send part of the Internet's traffic (`8.8.8.8`, for example) through the hub, although `default_gateway` was off.
- A route pushed by the hub, or the subnet it assigns, may no longer take over the router or a DNS server of a network the computer is on (the local network, another VPN): a `/32` to the router, or a `/25` inside the local `/24` that holds it, is ignored (refused, for the subnet). On Linux, where a VPN route of the same size wins, the same `/24` is refused too. Other hosts of a local network may still be reached through the VPN, so a hub can use part of a wide network such as a `10.0.0.0/8` guest Wi-Fi or a Docker bridge. Special ranges (`127.0.0.0/8`, `169.254.0.0/16`, multicast) are refused.
- New `lock_profiles` setting in the `[api]` section of the config file: the daemon then refuses every change to the profiles through its socket (adding, editing, deleting, trusting a certificate), so a program running under an account allowed to use the socket can only connect and disconnect the profiles of the file. For companies that deploy the profiles.
- macOS: the `group` of the `[api]` section now also applies to the system daemon's socket (run `sudo resecon service install` after changing it). It was always `admin`. On Linux, `resecon reload` applies a new group, and closes the connections opened before, such as the app's.
- The `[api]` settings apply even when a profile has an error, and a config file that cannot be read leaves the socket to root only, instead of the default group, which could be wider than the one it names.
- A config file readable by other users is made readable by its owner only when the daemon loads it.
- Through the daemon's socket, a profile can no longer start listening on a port below 1024 (the daemon runs as root); such ports are set in the config file. Listen addresses take a port number, not a service name such as `http`.
- macOS: the daemon runs `ifconfig`, `route`, `scutil` and `launchctl` by their full path.
- As root, the daemon reads its config file only if the file and its folders belong to root and only root can write them, and `service install` checks the same. The daemon now writes the file through a new temporary file with a random name: before, a config file placed in a folder a user could write let that user have root overwrite another file.
- Server and proxy host names must be an IP address or a plain host name (letters, digits, `-`, `_`, `.`), with a port from 1 to 65535: a line break in the server name could add headers to the request sent to the HTTP proxy.
- macOS updates: the new app is prepared in the administrator's own folder and moved into place, so nothing is written as administrator in the app's folder, which the user may be able to change; a link left in place of the app is replaced, not followed.
- Linux: the system service runs with only the capabilities it needs (network settings, the socket's group, ports below 1024), a read-only system apart from its config folder and `/run`, and the other usual systemd protections. Run `sudo resecon service install` again to get them.
- Releases carry GitHub build provenance, made by the job that builds each archive, and the release key signs a release only after checking that the release workflow built each archive from the released tag on a GitHub-hosted runner.

### Fixed

- macOS: updating the app while the user daemon (`service install --user`) is installed and the app belongs to the administrator failed after replacing the app. The user daemon is now registered again by the app, as the user.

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

[0.6.2]: https://github.com/Igoatyouu/resecon/releases/tag/v0.6.2
[0.6.1]: https://github.com/Igoatyouu/resecon/releases/tag/v0.6.1
[0.6.0]: https://github.com/Igoatyouu/resecon/releases/tag/v0.6.0
[0.5.5]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.5
[0.5.4]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.4
[0.5.3]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.3
[0.5.2]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.2
[0.5.1]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.1
[0.5.0]: https://github.com/Igoatyouu/resecon/releases/tag/v0.5.0
