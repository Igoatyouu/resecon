# Architecture

This page describes how resecon is put together, for contributors. For the wire protocol, see [Protocol](protocol.md).

- [Processes](#processes)
- [Inside the daemon](#inside-the-daemon)
- [NIC mode](#nic-mode)
- [SOCKS mode](#socks-mode)
- [Control API](#control-api)
- [Service registration](#service-registration)
- [Updates](#updates)
- [Source layout](#source-layout)
- [Design decisions](#design-decisions)

## Processes

```
┌──────── resecon-gui (menu bar / tray) ────────┐   ┌──── resecon (CLI) ────┐
└───────────────────────┬───────────────────────┘   └───────────┬───────────┘
                        │      HTTP + JSON over a Unix socket     │
                        ▼                                         ▼
┌─────────────────────────────── resecon daemon ───────────────────────────────┐
│  Manager: one runner per profile (connect, reconnect with backoff, status)   │
│                                                                              │
│  Session                                                                     │
│   ├─ Transport: TCP → optional HTTP CONNECT → TLS                            │
│   ├─ Protocol:  signature, Hello, login, Welcome, then Ethernet frames       │
│   └─ Link: where the frames go                                               │
│        ├─ nic mode:   OS virtual interface (Linux TAP, macOS utun + L2 emu)  │
│        │              + routes and DNS                                       │
│        └─ socks mode: userspace TCP/IP stack (gVisor netstack) + DHCP        │
│                                                                              │
│  Dialer (same interface in both modes)                                       │
│   ├─ SOCKS5 server (socks mode)                                              │
│   └─ Port forwards (both modes)                                              │
└──────────────────────────────────────────────────────────────────────────────┘
```

| Binary | Role |
|---|---|
| `resecon daemon` | Does all the work. Started by launchd or systemd |
| `resecon <command>` | CLI client of the daemon. Same binary as the daemon |
| `resecon-gui` | Menu bar / tray client of the daemon. A separate binary because it needs cgo |

The CLI and the app hold no VPN logic: everything goes through the daemon's API.

## Inside the daemon

Two small interfaces keep the modes independent:

```go
// internal/nic: a virtual interface that sends and receives Ethernet frames.
// On macOS utun the Ethernet layer is emulated.
type Device interface {
    Name() string
    ReadFrame([]byte) (int, error)
    WriteFrame([]byte) error
    Close() error
}

// internal/socks5, internal/forward: a way to open connections on the VPN side.
type Dialer interface {
    DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}
```

In `nic` mode the frames go to a `Device` and the `Dialer` is a plain `net.Dialer`, since the OS routes the traffic. In `socks` mode the frames go to the netstack and the `Dialer` dials through it. The SOCKS5 server and the port forwards only see a `Dialer`, so they work in both modes.

A runner keeps its listeners (SOCKS5, forwards) across reconnections: a client connecting while the session is down gets an error, not a refused port.

## NIC mode

| | Linux | macOS |
|---|---|---|
| Interface | TAP from `/dev/net/tun`, named `rsc-<profile>`. Frames pass as they are | utun. Layer 3 only, so the daemon converts between Ethernet and IP: ARP replies and resolution, Ethernet headers |
| Address | Built-in DHCP client, then netlink | Built-in DHCP client, then `ifconfig` |
| Routes | netlink | `route` |
| DNS | systemd-resolved (`resolvectl`), per interface | SystemConfiguration dynamic store (`scutil`), as a supplemental resolver |

Both systems use the built-in DHCP client (built on `insomniacslk/dhcp`), because utun cannot run the OS DHCP client.

With `default_gateway`, resecon adds a host route to the VPN server (and to the HTTP proxy) through the original gateway, then `0.0.0.0/1` and `128.0.0.0/1` through the VPN. The original default route is never removed.

Every change is recorded and undone on disconnect. On macOS, DNS keys left by a killed daemon are removed at the next start.

## SOCKS mode

The session's frames feed a gVisor netstack attached as an Ethernet link, so ARP is handled by the stack. The built-in DHCP client configures it (or the static address). The SOCKS5 server supports `CONNECT` with no authentication or user name and password, and resolves names through the VPN DNS servers.

No root is needed and the OS routing table is never touched.

## Control API

HTTP + JSON over a Unix socket.

| Method and path | Does |
|---|---|
| `GET /v1/status` | State of every profile |
| `GET /v1/events` | Server-sent events: the full status on every change |
| `POST /v1/profiles/{name}/connect`, `.../disconnect` | Connect, disconnect |
| `POST /v1/reload` | Re-read the config file |
| `POST /v1/shutdown` | Stop the daemon |
| `GET /v1/config/profiles` | Profiles, passwords removed |
| `POST /v1/config/profiles/{name}/move` | Move a profile to another position (`{"index": 0}`) |
| `POST /v1/config/profiles`, `PUT /v1/config/profiles/{name}`, `DELETE ...` | Edit profiles. The daemon validates, writes the file and applies it |
| `POST /v1/config/profiles/{name}/trust` | Pin the certificate the last connection attempt refused (`{"cert_sha256": "...", "password": "..."}`) |

Passwords never leave the daemon: `GET` returns `password_set` (and `proxy_password_set`, with the password removed from `proxy`) instead, and a `PUT` with an empty password and `password_set` keeps the stored one. It keeps it only if the server, hub, user, authentication, proxy and certificate check are unchanged (`config.Profile.KeepPasswords`); otherwise the `PUT` fails and the password must be sent again. Socket access thus lets a program use the saved credentials with the servers they were saved for, never send them elsewhere.

When a connection stops on the server certificate, the status of the profile carries it (`cert`: `untrusted` or `changed`, with its SHA-256) and the profile stays stopped. `.../trust` pins only a certificate the daemon received itself, from that profile's server, and only with the profile's password if one is saved (`password_saved` in the status): the daemon sets the routes and DNS of every profile, so a client of the socket could make a server name lead to its own host and present its own certificate. A saved password is thus never sent to a certificate it was not saved with. Pinning anything else is an edit.

## Service registration

| | macOS | Linux |
|---|---|---|
| System daemon | LaunchDaemon with socket activation: launchd owns `/var/run/resecon.sock` and starts the daemon on the first connection | systemd unit, started at boot, `Restart=always` |
| User daemon | LaunchAgent, `KeepAlive` | systemd user unit |

The system daemon runs a root-owned copy of the binary (`internal/service/binary.go`) so that a process running as the user cannot replace what root executes. `service install` refuses a destination whose directories are not all owned by root and closed to others.

`/v1/shutdown` asks launchd or systemd to stop the daemon, so that `KeepAlive` or `Restart` does not start it again. Starting the system daemon from the app goes through `osascript` (macOS) or `pkexec` (Linux) for the administrator password.

## Updates

`internal/update` reads `https://api.github.com/repos/Igoatyouu/resecon/releases/latest`, picks the archive for the platform from the repository's own download URL, and records the SHA-256 digest GitHub publishes for it. The app (`cmd/resecon-gui/update.go`) offers the update; on macOS, installing downloads and checks the archive, extracts `resecon.app`, verifies its bundle id, version and code signature, and runs one privileged script that swaps the app and re-runs `service install`. See [Updates](updates.md).

## Source layout

```
cmd/resecon/          CLI, daemon, debug commands
cmd/resecon-gui/      Menu bar / tray app (Fyne)
internal/
  proto/              PACK, signature, Hello, login, Welcome, data channel, keep-alive, SHA-0
  transport/          TCP, HTTP CONNECT, TLS and certificate pinning
  l2/                 Frame parsing, DHCP client, Ethernet emulation for utun (ARP)
  usernet/            gVisor netstack (socks mode)
  nic/                TAP / utun and OS settings (netlink, resolvectl / ifconfig, route, scutil)
  engine/             Profile runners, reconnection, listeners, modes
  socks5/  forward/   SOCKS5 server, port forwards
  api/                Control API server and client
  config/             Config file, validation
  service/            launchd / systemd registration, root-owned daemon binary
  update/             Release check, download, verification, install (macOS)
  i18n/               User-facing messages
packaging/            macOS app bundle (Info.plist, icon, build-app.sh), Linux .desktop
dev/                  VM test environment and test scripts
docs/                 This documentation
```

## Design decisions

- **One binary for the daemon and the CLI**, so that installing the CLI installs the daemon.
- **Built-in DHCP on both systems**, because macOS utun cannot use the OS client.
- **Layer 3 on macOS**: the goal is working IP traffic (SSH, HTTP, SMB). Layer 2 features such as NetBIOS broadcast are out of scope.
- **One TCP connection per session**, no UDP acceleration or compression: simpler, and enough for typical use.
- **Passwords in a root-only file** (`0600`) for now. Moving them to the macOS Keychain or the Secret Service is a possible improvement.
- **The app cannot run in a macOS VM**: Fyne needs OpenGL, which Virtualization.framework VMs do not provide. See [Development](development.md#testing-the-macos-app-in-a-vm).
