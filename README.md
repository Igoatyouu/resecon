# resecon

A SoftEther VPN compatible client for macOS and Linux, written in Go.
Connect as a virtual NIC, or keep everything inside the app and expose it as a SOCKS5 proxy.

resecon is a fork of [secon](https://github.com/mikuta0407/secon) by mikuta0407. It adds RADIUS / NT domain authentication, applies the routes and DNS domains pushed by the hub, announces a recent client build, and on macOS starts the daemon only while you use it. Releases: [github.com/Igoatyouu/resecon/releases](https://github.com/Igoatyouu/resecon/releases).

![Connection manager](docs/images/en/manager.png)

## Quick start (about 5 minutes)

1. Install (macOS, Apple Silicon): download `resecon-<version>-macos-arm64.zip` from the [releases](https://github.com/Igoatyouu/resecon/releases), unzip it (double-click) and move `resecon.app` to `/Applications`. The app is ad-hoc signed, not notarized: the first time, right-click it and choose **Open** (or run `xattr -dr com.apple.quarantine /Applications/resecon.app`). Linux: unzip the `linux-amd64` / `linux-arm64` archive (`unzip resecon-<version>-linux-amd64.zip`) and put `resecon` in your `PATH`.
2. Register the daemon: `sudo /Applications/resecon.app/Contents/MacOS/resecon service install` (Linux: `sudo resecon service install`)
3. Add a profile: open **resecon** from Launchpad (Linux: run `resecon-gui`), click **New** in the connection manager. For a RADIUS or NT domain account, tick **RADIUS / NT domain authentication**
4. Connect: double-click the profile, click **Connect**, or run `resecon connect <profile>`
5. Check: `resecon status <profile>` shows the IP address, gateway and traffic

On macOS the `resecon` command lives inside the app. To type just `resecon` in a terminal: `sudo mkdir -p /usr/local/bin && sudo ln -sf /Applications/resecon.app/Contents/MacOS/resecon /usr/local/bin/resecon`

Without the GUI, edit `/etc/resecon/config.toml` in step 3 (see [Configuration](#configuration)) and run `resecon reload`.

## Features

| Feature | What it does |
|---|---|
| NIC mode | Creates a virtual NIC (Linux: TAP, macOS: utun). Gets an address by DHCP or uses a static one. Works like a normal L2 VPN (tested with SSH, HTTP, SMB) |
| SOCKS5 mode | No virtual NIC, no root. The TCP/IP stack runs inside resecon and listens as a SOCKS5 proxy |
| Port forwarding | Listens on a local port and forwards to a host behind the VPN. Works in both modes (for apps without SOCKS support, such as RDP clients) |
| Routing | Applies the routes (DHCP options 121 / 249) and DNS domains (options 15 / 119) pushed by the hub, adds your own static routes, and optionally makes the VPN the default gateway |
| HTTP proxy | Connects to the VPN server through an HTTP proxy (`CONNECT`) |

### Which mode should I use?

| Use | Pick |
|---|---|
| Every app should reach the VPN network | `nic` (needs the root daemon) |
| Only browsers or tools that support SOCKS5 | `socks` (no root, no change to OS routes) |
| One app without SOCKS support, such as RDP | either mode + a port forward |

## GUI

`resecon-gui` lives in the menu bar (macOS) or the system tray (Linux). It only talks to the daemon, so start the daemon first (`sudo resecon service install`).

- macOS: `resecon.app` in `/Applications`. Open it from Launchpad or Finder; it opens the connection manager. Opening it again while it runs brings the connection manager back.
- Start at login: tray menu → **Start at Login** (macOS: a LaunchAgent; Linux: `~/.config/autostart`). At login it stays in the tray without opening a window.
- Quit: with the system daemon on macOS, **Quit** (or Cmd+Q) disconnects every VPN and stops the daemon; **Quit (Keep VPNs Connected)** closes only the GUI. Elsewhere, **Quit** closes only the GUI and the tray has **Stop Daemon** / **Start Daemon** and **Quit and Stop Daemon**.
- Linux: build it from source (see [Development](#development)). The tray needs a StatusNotifierItem host (on GNOME: the AppIndicator extension). To list it in the app menu: `install -Dm644 packaging/linux/resecon-gui.desktop ~/.local/share/applications/resecon-gui.desktop` and `install -Dm644 packaging/linux/resecon.png ~/.local/share/icons/hicolor/256x256/apps/resecon.png`.

![Tray menu](docs/images/en/tray.png)

### Updates

On macOS, resecon checks GitHub for a new release when it starts and then once a day. When there is one, it offers it in the connection manager (or with a notification if it was started at login); nothing is downloaded until you click **Install and Restart**. **Later** asks again at the next start, **Skip This Version** stops asking about that version. Tray menu → **Check for Updates…** checks now; untick **Check for Updates Automatically** to stop the checks.

Installing an update:

1. downloads the macOS zip of the latest release from GitHub and checks it against the SHA-256 that GitHub publishes for it
2. checks the new app (bundle id, version, intact code signature)
3. asks for your administrator password, replaces the app, and registers the daemon again so it runs the new version (`resecon service install`). Your VPNs disconnect for a moment; profiles are kept
4. starts the new version

The only server involved is GitHub (`api.github.com` and the release download), which sees your IP address and the app version. Pre-releases (`-rc` tags) are never offered. On Linux, the check only links to the release page.

Updating by hand works too: quit resecon, replace `/Applications/resecon.app` with the new one, run `sudo /Applications/resecon.app/Contents/MacOS/resecon service install`.

### Connect or disconnect

1. Click the tray icon (green = at least one profile connected)
2. Hover a profile
3. Click **Connect** or **Disconnect**

### Connection manager

Tray menu → **Connection Manager…**.

| Area | Shows |
|---|---|
| Toolbar | Connect / Disconnect / New / Properties / Delete for the selected profile. The same actions are in the right-click menu of each row; double-click connects (or disconnects a connected profile) |
| Table | State, mode, server, hub, IP address, received, sent, uptime (refreshed every 2 seconds) |
| Bottom pane | Gateway, DNS, virtual NIC, SOCKS5 address, forwards, session, server build, packet counts |

### Create or edit a profile

1. In the connection manager, click **New**, or select a profile and click **Properties**
2. Fill in server (`host:port`), virtual hub, user name and password (empty password = anonymous; tick "RADIUS / NT domain authentication" for RADIUS or NT domain users)
3. Choose the mode and the IP address source (**DHCP** or **Static**). Only the fields you need are shown
4. Click **Save**. The daemon rewrites the config file and applies it immediately

![Profile properties](docs/images/en/properties.png)

The properties window of an existing profile also has a Connect/Disconnect button and a **Connection info** tab.

## CLI

| Command | What it does |
|---|---|
| `resecon status [profile]` | List profiles, or show details of one (address, gateway, DNS, traffic) |
| `resecon connect <profile>` | Connect and wait until connected (60 s timeout) |
| `resecon disconnect <profile>` | Disconnect |
| `resecon reload` | Re-read the config file (same as `SIGHUP`) |
| `resecon service install` / `uninstall` | Register / remove the daemon (launchd or systemd) |

Other commands: `resecon version`, `resecon daemon` (run in the foreground), `resecon debug dump|socks` (connect without the daemon, for troubleshooting).

```console
$ resecon status
NAME          MODE   STATE         ADDRESS         SERVER
office        nic    connected     10.99.0.137/24  vpn.example.com:443
office-socks  socks  connected     10.99.0.190/24  vpn.example.com:443
datacenter    nic    disconnected  -               vpn.example.com:443
```

### Daemon and permissions

| How you install | Command | Can use |
|---|---|---|
| System daemon (recommended) | `sudo resecon service install` | NIC and SOCKS modes |
| User daemon | `resecon service install --user` | SOCKS mode only |

- The system daemon runs as root, so `service install` copies `resecon` to a root-owned path (macOS: `/Library/PrivilegedHelperTools/io.github.igoatyouu.resecon`, Linux: `/usr/local/libexec/resecon/resecon`) and registers that copy, never the binary in `/Applications` or Homebrew, which your user account can overwrite. The in-app update does this for you; after updating by hand, **re-run `sudo resecon service install`** so the daemon picks up the new version. `service uninstall` removes the copy.
- macOS: the system daemon does not run at boot. launchd listens on its socket and starts it on the first connection (opening the GUI or running a `resecon` command); it stops when you quit the GUI. Re-run `sudo resecon service install` after upgrading from an always-on install.
- macOS: users in the `admin` group can run `resecon` without `sudo`.
- Linux: the first existing group of `resecon`, `sudo`, `wheel`. To use a dedicated group: `sudo groupadd resecon && sudo usermod -aG resecon $USER`, then log in again.
- Logs: `/var/log/resecon.log` (macOS), `journalctl -u resecon` (Linux). User daemon on macOS: `~/Library/Logs/resecon.log`.

### Moving from secon

Install resecon, then run `sudo /Applications/resecon.app/Contents/MacOS/resecon service install` (Linux: `sudo resecon service install`). It stops and removes the secon daemon, copies your profiles from `/etc/secon/config.toml` to `/etc/resecon/config.toml` if the new file does not exist yet, and registers the resecon daemon. Opening the resecon GUI replaces secon's Start at Login entry. You can then delete `/Applications/secon.app` and `/etc/secon`.

## Configuration

`/etc/resecon/config.toml` for the system daemon. The user daemon uses `~/.config/resecon/config.toml` (Linux) or `~/Library/Application Support/resecon/config.toml` (macOS). `resecon service install` creates a commented sample.

```toml
[[profile]]
name = "office"
server = "vpn.example.com:443"
hub = "VPN"
user = "alice"
password = "secret"          # empty = anonymous
# auth = "radius"            # RADIUS / NT domain user (password sent in plain text inside TLS)
mode = "nic"                 # "nic" or "socks"
auto_connect = true
cert_sha256 = "0e84ded0..."  # pin a self-signed server certificate
# proxy = "http://user:pass@proxy.example.com:8080"

[profile.static]             # omit this table to use DHCP
address = "10.20.0.50/24"
gateway = "10.20.0.1"
dns = ["10.20.0.1"]

[profile.nic]
routes = ["10.20.0.0/16"]    # send only these networks through the VPN
default_gateway = false      # true = send all traffic through the VPN
dns = true                   # use the VPN's DNS server
dns_domains = ["corp.example"]

[[profile.forward]]
listen = "127.0.0.1:13389"
target = "10.20.0.5:3389"
```

For a SOCKS5 profile, set `mode = "socks"` and use `[profile.socks]` with `listen = "127.0.0.1:1080"` (optional `username` / `password`).

### Static IP address

By default the address, gateway and DNS come from DHCP on the VPN side. Set `[profile.static]` (or choose **Static** in the GUI) to skip DHCP:

- `address` (required): IPv4 address with prefix length, e.g. `10.20.0.50/24`
- `gateway` (optional): must be inside that subnet; needed for `routes` and `default_gateway`
- `dns` (optional): DNS servers, used by SOCKS5 name resolution and by `nic.dns`

It works in both NIC and SOCKS modes.

### Server certificate

1. Default: verified against the OS trust store
2. Self-signed: run `resecon debug dump -server vpn.example.com:443 -insecure -duration 1s`, copy the `cert sha256=` value into `cert_sha256` (an authentication error after that line is expected)
3. `insecure_skip_verify = true` disables verification (testing only)

### Routes and the default gateway (NIC mode)

- The VPN subnet (from DHCP or `static.address`) is reachable without any setting.
- `routes`: networks behind the VPN router. They go to the gateway (DHCP router or `static.gateway`); everything else uses your normal connection.
- `default_gateway = true`: all traffic goes through the VPN. The route to the VPN server itself stays on the original gateway.
- Routes pushed by DHCP are applied only if they are /8 or narrower: a hub (or another client on it answering DHCP) cannot take all your traffic with 0.0.0.0/1 + 128.0.0.0/1. Use `default_gateway` for that. Pushed DNS domains that are not plain host names are ignored.
- Routes and DNS settings are removed on disconnect.

## Limitations

- Authentication: password, RADIUS / NT domain (plain password) and anonymous (no certificate authentication yet)
- One TCP connection per session; no UDP acceleration
- IPv4 only
- Tested against SoftEther VPN Server 5.01 and 4.42

## Uninstall

1. `sudo resecon service uninstall` (macOS: `sudo /Applications/resecon.app/Contents/MacOS/resecon service uninstall`)
2. macOS: quit resecon and delete `/Applications/resecon.app`; also delete `~/Library/LaunchAgents/io.github.igoatyouu.resecon-gui.plist` if you enabled Start at Login. Linux: delete the `resecon` binary
3. Optional: `sudo rm -r /etc/resecon` (profiles and passwords)

## Development

- `docs/DESIGN.md`: architecture
- `docs/PROTOCOL.md`: SoftEther protocol notes
- `dev/README.md`: VM-based test environment (Lima + Tart)

Build: `go build ./cmd/resecon` (on macOS with cgo, for the launchd socket; elsewhere pure Go) and `go build ./cmd/resecon-gui` (needs cgo; on Linux also X11/OpenGL headers). macOS app bundle: `packaging/macos/build-app.sh resecon-gui resecon <version> <outdir>`.

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).

resecon is based on [secon](https://github.com/mikuta0407/secon), copyright 2026 mikuta0407, under the same license.

resecon is an independent implementation of the SoftEther VPN protocol and contains no SoftEther VPN source code. It is not affiliated with the SoftEther VPN Project.
