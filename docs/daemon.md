# Daemon

The daemon makes the VPN connections. The app and the `resecon` command only send it requests through a Unix socket.

- [System or user daemon](#system-or-user-daemon)
- [macOS: the daemon runs on demand](#macos-the-daemon-runs-on-demand)
- [Why the daemon runs its own copy of resecon](#why-the-daemon-runs-its-own-copy-of-resecon)
- [Permissions](#permissions)
- [Files](#files)
- [Logs](#logs)

## System or user daemon

Install only one of them.

**1. System daemon (recommended).**

```sh
sudo resecon service install
```

It runs as root, like the service of the official SoftEther client (which also installs a network driver in the kernel; resecon does not). It gives the computer a virtual network card with the VPN's routes and DNS (`nic` mode), so every program reaches the machines and sites behind the VPN without any setting: SSH by IP address or by name, browsers, `curl`, `git`, `ping`, mounted shares. `socks` profiles work too.

**2. User daemon, if you do not want a daemon running as root.**

```sh
resecon service install --user
```

It runs as you, needs no administrator rights, and never changes the computer's routes or DNS. But only `socks` mode works: **nothing goes through the VPN until you configure each program by hand** to use the SOCKS5 proxy of the profile (`127.0.0.1:1080` by default). Names are resolved on the VPN side, so internal names work once a program uses the proxy.

| Program | Setting, once |
|---|---|
| SSH | In `~/.ssh/config`, for the hosts behind the VPN:<br>`Host *.corp.example 10.20.*`<br>`    ProxyCommand nc -X 5 -x 127.0.0.1:1080 %h %p` |
| Firefox | **Settings** → **Network Settings** → **Manual proxy configuration**: SOCKS host `127.0.0.1`, port `1080`, **SOCKS v5**, and tick **Proxy DNS when using SOCKS v5**. To send only internal sites through the VPN, use a PAC file or an extension such as FoxyProxy |
| `curl` | `curl -x socks5h://127.0.0.1:1080 https://intranet.corp.example/`, or `export ALL_PROXY=socks5h://127.0.0.1:1080` |
| `git` over HTTPS | `git config --global http.https://git.corp.example/.proxy socks5h://127.0.0.1:1080` |
| A program without SOCKS5 support (database client, RDP) | A [port forward](configuration.md#port-forwarding) per service |
| `ping`, `traceroute`, mounted shares (SMB, NFS) | Not possible: they do not go through the VPN |

The user daemon's config file is in your home folder: every program running as you can read it (see [Files](#files)).

| | System daemon | User daemon |
|---|---|---|
| Install | `sudo resecon service install` | `resecon service install --user` |
| Runs as | root | you |
| Modes | `nic` and `socks` | `socks` only |
| Programs reach the VPN | All, with no setting | Only those configured to use the SOCKS5 proxy |
| Use it when | Normal case | You do not want a root daemon, or have no admin rights, and use only a few programs through the VPN | `service install` registers a launchd job on macOS and a systemd unit on Linux.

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

For [managed devices](managed.md), use a dedicated group and `sudo resecon service install --managed`. The installer checks the configuration and group before replacing the service. When the socket group changes, existing control connections are closed. If the socket permissions cannot be applied, access is restricted to root and the new profiles are withheld. On macOS reinstall the service to update the launchd group.

The socket of the system daemon belongs to root and to one group. Members of that group can use the app and the `resecon` command without `sudo`.

| macOS | Linux |
|---|---|
| `admin` (administrator accounts) | The first group that exists among `resecon`, `secon`, `sudo`, `wheel` |

On Linux, to use a dedicated group:

```sh
sudo groupadd resecon
sudo usermod -aG resecon "$USER"
```

Log out and back in, then run `sudo resecon service install` again. To choose another group, set `group` in the [`[api]` section](configuration.md#control-socket) of the config file, then run `sudo resecon service install` again (on macOS, launchd creates the socket with the group of the registered service; on Linux, `sudo resecon reload` is enough). On macOS, a dedicated group is made with `sudo dseditgroup -o create resecon` and `sudo dseditgroup -o edit -a "$USER" -t user resecon`.

On a personal installation, members of the group can connect and disconnect every profile, and edit them. They never see a password, and a saved password is only used with the server, hub, user, authentication, proxy and certificate check it was saved with: changing one of them, or trusting a new certificate, asks for the password again. They can still use the saved credentials to connect to those servers, and they can add profiles that change routes and DNS, which exposes HTTP proxy credentials (sent in clear to the proxy). Give the group only to people who may use them. Any program running under such an account can do the same without asking: on a company computer whose users are administrators (the `admin` group on macOS), set a dedicated group, and set `lock_profiles = true` in the [`[api]` section](configuration.md#control-socket) so that the profiles change only in the config file.

On Linux, the system service runs with only the capabilities it needs (network settings, the socket's group, ports below 1024) and a read-only system apart from its config folder and `/run`.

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
