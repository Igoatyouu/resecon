# Command line

```
resecon <command> [arguments]
```

On macOS the command is inside the app, at `/Applications/resecon.app/Contents/MacOS/resecon`. The [installation steps](../README.md#macos) show how to link it into your `PATH`.

All commands except `service`, `daemon`, `debug` and `version` talk to the running daemon. To use them without `sudo`, see [Permissions](daemon.md#permissions).

| Command | Does |
|---|---|
| [`status [profile]`](#status) | Lists the profiles, or shows the details of one |
| [`connect <profile>`](#connect) | Connects and waits until the connection is up |
| [`disconnect <profile>`](#disconnect) | Disconnects |
| [`trust <profile> [sha256]`](#trust) | Trusts the server certificate the last connection stopped on, then connects |
| [`reload`](#reload) | Makes the daemon re-read the config file |
| [`route <host>`](#route) | Shows which profile reaches a host |
| [`ssh-config [--print]`](#ssh-config) | Writes the SSH config that gives each profile its own `known_hosts` file |
| [`service install` / `uninstall`](#service) | Registers or removes the daemon |
| [`daemon`](#daemon) | Runs the daemon in the foreground |
| [`debug dump` / `debug socks`](#debug) | Connects without the daemon, for troubleshooting |
| `version` | Prints the version |

## status

```console
$ resecon status
NAME          MODE   STATE         ADDRESS         SERVER
office        nic    connected     10.99.0.137/24  vpn.example.com:443
office-socks  socks  connected     10.99.0.190/24  vpn.example.com:443
datacenter    nic    disconnected  -               vpn.example.com:443
```

With a profile name, it shows the address, the networks routed through the VPN (and, under **Routed elsewhere**, those it asked for that already had a route, which resecon left as they were), gateway, DNS servers, virtual interface, SOCKS5 address, forwards, session and traffic.

Aliases: `list`, `ls`.

## connect

```sh
resecon connect office
```

Waits up to 60 seconds for the connection. If it fails, the error is printed and the daemon keeps retrying in the background; run `resecon disconnect office` to stop it.

If the server's certificate is not trusted (self-signed, and not pinned yet) or is not the pinned one, the connection stops before anything is sent, and the error shows the certificate's SHA-256. A RADIUS profile also stops on a certificate the system trusts, until it is pinned. See [trust](#trust).

For a profile that does not save its password (`ask_password`), `connect` asks for it first. Without a terminal, it reads it from the first line of standard input.

Alias: `up`.

## disconnect

```sh
resecon disconnect office
```

Alias: `down`.

## trust

```sh
resecon trust office
resecon trust office 0E:84:DE:D0:…   # the fingerprint the server's administrator gave you
```

Trusts the self-signed certificate that the last `connect` of the profile stopped on, then connects. Without a fingerprint, it shows the certificate and asks; with one, it trusts the certificate only if the server presented that one. The fingerprint is saved in `cert_sha256`.

If the profile has a saved password, `trust` asks for it (or reads it from standard input when that is not a terminal): a saved password is never sent to a certificate it was not saved with.

A certificate that changed (not the one in `cert_sha256`) cannot be trusted this way: someone may be impersonating the server. Check with its administrator, then edit `cert_sha256` (the password is asked for again). See [Server certificate](configuration.md#server-certificate).

## reload

```sh
resecon reload
```

Re-reads the [config file](configuration.md) and applies the changes. Unchanged profiles are left alone. A changed or deleted profile is disconnected; a new or changed profile connects if it has `auto_connect = true`. Sending `SIGHUP` to the daemon does the same.

If the file has an error, the daemon keeps the previous configuration and the command prints the error.

## route

```console
$ resecon route 172.27.226.108
172.27.226.108 goes through staging-rdv (utun6); SSH checks its key in ~/.ssh/resecon/known_hosts_staging-rdv
```

Shows the connected `nic` profile that reaches a host (a name or an IPv4 address), or why none does. `route --is <key> <host> [<jump>]` prints nothing and only succeeds if the profile with that key reaches the host and there is no jump host; `route --warn <host> [<jump>]` prints why a host in a connected profile's networks gets no profile. The SSH config written by [`ssh-config`](#ssh-config) runs both. See [SSH host keys per VPN](ssh.md#how-it-works) for the rules.

## ssh-config

```sh
resecon ssh-config            # writes ~/.ssh/resecon/config
resecon ssh-config --print    # prints it instead
```

Writes the SSH config that gives each `nic` profile its own `known_hosts` file, so that machines of two VPNs with the same address do not clash. Run it as your own user, then add `Include ~/.ssh/resecon/config` at the top of `~/.ssh/config`, and run it again: it then checks with `ssh -G` that SSH uses each connected profile's file, lists the lines of your SSH config that would defeat it, and the `known_hosts` files no profile uses any more. It refuses to write the file if `ssh` accepts host names with shell characters (OpenSSH before 9.6), or if someone other than you and root could replace resecon. See [SSH host keys per VPN](ssh.md).

## service

```sh
sudo resecon service install            # system daemon: nic and socks modes
resecon service install --user          # user daemon: socks mode only, no root
sudo resecon service uninstall
resecon service uninstall --user
```

| Flag | Default | Description |
|---|---|---|
| `--user` | off | Register a daemon for your user instead of the system daemon |
| `-config <path>` | see [Configuration](configuration.md#where-the-file-is) | Config file the daemon uses |

`install` copies the binary to a path only root can write, registers it with launchd (macOS) or systemd (Linux), and creates the config file if needed. Run it again after updating by hand. See [Daemon](daemon.md).

## daemon

```sh
sudo resecon daemon -config /etc/resecon/config.toml
```

Runs the daemon in the foreground, with logs on the terminal. launchd and systemd normally start it for you.

| Flag | Default | Description |
|---|---|---|
| `-config <path>` | see [Configuration](configuration.md#where-the-file-is) | Config file |
| `-socket <path>` | `/var/run/resecon.sock` as root | Control socket |

## debug

These commands connect directly, without the daemon or a config file. They are meant for troubleshooting.

```sh
# Print the server certificate fingerprint and the server version
resecon debug dump -server vpn.example.com:443 -insecure -duration 1s

# Log in and write the received frames to a pcap file for 10 seconds
resecon debug dump -server vpn.example.com:443 -hub VPN -user alice -pass secret -pcap out.pcap

# Run a SOCKS5 proxy in the foreground
resecon debug socks -server vpn.example.com:443 -hub VPN -user alice -pass secret -listen 127.0.0.1:1080
```

| Flag | Commands | Description |
|---|---|---|
| `-server host:port` | both | VPN server |
| `-hub name` | both | Virtual hub (default `VPN`) |
| `-user`, `-pass` | both | Credentials. No password means anonymous |
| `-radius` | both | RADIUS / NT domain authentication |
| `-proxy URL` | both | HTTP proxy |
| `-insecure` | both | Do not verify the server certificate |
| `-pcap file` | `dump` | Write received frames to a pcap file |
| `-duration 10s` | `dump` | How long to receive |
| `-arp 10.0.0.1` | `dump` | Send an ARP request to this address, to check that sending works |
| `-listen addr` | `socks` | SOCKS5 listen address (default `127.0.0.1:1080`) |
| `-forward listen=target` | `socks` | Port forward, can be repeated |

Passing a password on the command line leaves it in your shell history.
