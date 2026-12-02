# Daemon

The daemon makes the VPN connections. The app and the `resecon` command only send it requests through a Unix socket.

- [System or user daemon](#system-or-user-daemon)
- [macOS: the daemon runs on demand](#macos-the-daemon-runs-on-demand)
- [Why the daemon runs its own copy of resecon](#why-the-daemon-runs-its-own-copy-of-resecon)
- [Permissions](#permissions)
- [Files](#files)
- [Logs](#logs)

## System or user daemon

| | System daemon | User daemon |
|---|---|---|
| Install | `sudo resecon service install` | `resecon service install --user` |
| Runs as | root | you |
| Modes | `nic` and `socks` | `socks` only |
| Use it when | Normal case | You have no admin rights, or only need a SOCKS5 proxy |

Install only one of them. `service install` registers a launchd job on macOS and a systemd unit on Linux.

## macOS: the daemon runs on demand

On macOS the system daemon does not run all the time. launchd keeps its socket open and starts the daemon on the first request: when you open the app or run a `resecon` command. **Quit** in the app disconnects the VPNs and stops it; **Quit (Keep VPNs Connected)** leaves it running.

On Linux the system daemon starts at boot and keeps running.

## Why the daemon runs its own copy of resecon

The system daemon runs as root. If it ran `/Applications/resecon.app/Contents/MacOS/resecon` or `/usr/local/bin/resecon`, any program running under your account could replace that file and get root the next time the daemon starts. So `service install` copies the binary to a place only root can write, and registers that copy:

| macOS | Linux |
|---|---|
| `/Library/PrivilegedHelperTools/io.github.igoatyouu.resecon` | `/usr/local/libexec/resecon/resecon` |

That copy does not follow updates of the app or of `/usr/local/bin/resecon` by itself. The in-app update on macOS runs `service install` for you; after updating by hand, run it again. To check which version the daemon runs:

```sh
/Library/PrivilegedHelperTools/io.github.igoatyouu.resecon version   # macOS
/usr/local/libexec/resecon/resecon version                         # Linux
```

## Permissions

The socket of the system daemon belongs to root and to one group. Members of that group can use the app and the `resecon` command without `sudo`.

| macOS | Linux |
|---|---|
| `admin` (administrator accounts) | The first group that exists among `resecon`, `secon`, `sudo`, `wheel` |

On Linux, to use a dedicated group:

```sh
sudo groupadd resecon
sudo usermod -aG resecon "$USER"
```

Log out and back in, then run `sudo resecon service install` again. To choose another group on Linux, set `group` in the [`[api]` section](configuration.md#control-socket) of the config file. On macOS the socket is created by launchd and always uses `admin`.

Members of the group can connect and disconnect every profile, and edit them. They never see a password, and a saved password is only used with the server, hub, user, authentication, proxy and certificate check it was saved with: changing one of them, or trusting a new certificate, asks for the password again. They can still use the saved credentials to connect to those servers, and they can add profiles that change routes and DNS, which exposes HTTP proxy credentials (sent in clear to the proxy). Give the group only to people who may use them.

## Files

| | macOS | Linux |
|---|---|---|
| Config | `/etc/resecon/config.toml` | `/etc/resecon/config.toml` |
| Socket | `/var/run/resecon.sock` | `/var/run/resecon.sock` |
| Daemon binary | `/Library/PrivilegedHelperTools/io.github.igoatyouu.resecon` | `/usr/local/libexec/resecon/resecon` |
| Service | `/Library/LaunchDaemons/io.github.igoatyouu.resecon.plist` | `/etc/systemd/system/resecon.service` |
| Log | `/var/log/resecon.log` | systemd journal |

With the user daemon:

| | macOS | Linux |
|---|---|---|
| Config | `~/Library/Application Support/resecon/config.toml` | `~/.config/resecon/config.toml` |
| Socket | `~/Library/Caches/resecon/resecon.sock` | `$XDG_RUNTIME_DIR/resecon.sock` |
| Service | `~/Library/LaunchAgents/io.github.igoatyouu.resecon.plist` | `~/.config/systemd/user/resecon.service` |
| Log | `~/Library/Logs/resecon.log` | systemd journal (`journalctl --user -u resecon`) |

The `RESECON_SOCKET` environment variable makes the app and the `resecon` command use another socket.

## Logs

macOS:

```sh
tail -f /var/log/resecon.log
```

Linux:

```sh
journalctl -u resecon -f
```

Each line starts with the profile name. Passwords are never logged.
