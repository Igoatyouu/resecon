# Configuration

resecon keeps its profiles in one [TOML](https://toml.io) file. The app edits it for you; you can also edit it by hand and run `resecon reload`.

- [Where the file is](#where-the-file-is)
- [A complete example](#a-complete-example)
- [Profile reference](#profile-reference)
- [Choosing a mode](#choosing-a-mode)
- [Addresses: DHCP or static](#addresses-dhcp-or-static)
- [Routes and the default gateway](#routes-and-the-default-gateway)
- [DNS](#dns)
- [SOCKS5 proxy](#socks5-proxy)
- [Port forwarding](#port-forwarding)
- [Saved passwords](#saved-passwords)
- [Server certificate](#server-certificate)
- [Reaching the server through an HTTP proxy](#reaching-the-server-through-an-http-proxy)
- [Control socket](#control-socket)

## Where the file is

| Daemon | macOS | Linux |
|---|---|---|
| System daemon (the usual one) | `/etc/resecon/config.toml` | `/etc/resecon/config.toml` |
| User daemon (`service install --user`) | `~/Library/Application Support/resecon/config.toml` | `~/.config/resecon/config.toml` |

`resecon service install` creates the file with commented examples if it does not exist. It is readable by its owner only (mode `0600`) because it holds credentials: the RADIUS and HTTP proxy passwords as they are, and the hashes of the other passwords (see [Saved passwords](#saved-passwords)).

After editing the file by hand, apply it:

```sh
resecon reload
```

When you save a profile in the app, the daemon rewrites the file: comments you added are not kept.

## A complete example

```toml
# Whole machine on the office network, address from DHCP
[[profile]]
name = "office"
server = "vpn.example.com:443"
hub = "VPN"
user = "alice"
password = "secret"
mode = "nic"
auto_connect = true
cert_sha256 = "0e84ded0c1d6a0b8f6e7a3b1a1c4d6f1e3b2a5c7d9e8f0a1b2c3d4e5f6a7b8c9"

[profile.nic]
routes = ["10.20.0.0/16"]
dns = true
dns_domains = ["corp.example"]

[[profile.forward]]
listen = "127.0.0.1:13389"
target = "10.20.0.5:3389"

# SOCKS5 proxy only, no root, RADIUS account, through the company HTTP proxy
[[profile]]
name = "lab"
server = "lab.example.com"
hub = "LAB"
user = "alice"
ask_password = true          # not saved: asked at each connection
auth = "radius"              # needs a pinned certificate: cert_sha256 is set at the first connection
mode = "socks"
proxy = "http://proxy.example.com:8080"

[profile.socks]
listen = "127.0.0.1:1080"
```

## Profile reference

Each `[[profile]]` block is one VPN connection. Profiles are shown in the order of the file; dragging them in the connection manager changes it.

| Key | Default | Description |
|---|---|---|
| `name` | required | Unique name, used in the app and with `resecon connect <name>` |
| `server` | required | `host:port` of the VPN server. The port defaults to `443`. The host is an IP address or a host name of letters, digits, `-`, `_` and `.`, in ASCII (an internationalized name in its `xn--` form) |
| `hub` | required | Virtual hub name |
| `user` | required | User name |
| `password` | empty | Password. Empty means anonymous authentication. Except with `auth = "radius"`, the daemon replaces it with `password_hash` when it saves or loads the file. See [Saved passwords](#saved-passwords) |
| `password_hash` | empty | Written by the daemon in place of `password`. Do not set it by hand |
| `ask_password` | `false` | Do not save the password: the app and `resecon connect` ask for it at each connection. Not with `auto_connect`. See [Saved passwords](#saved-passwords) |
| `auth` | empty | `"radius"` for RADIUS or NT domain accounts. The password is then sent as is inside the TLS connection, which is what the SoftEther server needs for those accounts, so the server certificate must be pinned. See [Server certificate](#server-certificate) |
| `mode` | `"socks"` | `"nic"` (virtual network interface, system daemon only) or `"socks"` (local SOCKS5 proxy) |
| `auto_connect` | `false` | Connect when the daemon starts. Not with `ask_password` |
| `cert_sha256` | empty | SHA-256 of the server certificate, to pin a self-signed certificate. Filled in when you trust the certificate at the first connection. See [Server certificate](#server-certificate) |
| `insecure_skip_verify` | `false` | Do not verify the server certificate. Anyone on the network could then impersonate the server: for tests only |
| `proxy` | empty | HTTP proxy to reach the server: `http://host:port` or `http://user:password@host:port`. See [HTTP proxy](#reaching-the-server-through-an-http-proxy) |
| `[profile.static]` | | Fixed address instead of DHCP. See [Addresses](#addresses-dhcp-or-static) |
| `[profile.nic]` | | Routes and DNS in `nic` mode. See [Routes](#routes-and-the-default-gateway) and [DNS](#dns) |
| `[profile.socks]` | | Proxy settings in `socks` mode. See [SOCKS5 proxy](#socks5-proxy) |
| `[[profile.forward]]` | | Port forwards, in both modes. See [Port forwarding](#port-forwarding) |

## Choosing a mode

| You want | Use |
|---|---|
| Every app on the machine to reach the VPN network | `nic`. Needs the system daemon (root) |
| Only a browser or tools that support SOCKS5 | `socks`. No root, your system routes and DNS are not touched |
| One app without SOCKS support, such as an RDP client | Either mode, plus a [port forward](#port-forwarding) |

In `nic` mode resecon creates a TAP interface on Linux (named `rsc-<profile>`) and a utun interface on macOS. In `socks` mode it runs a TCP/IP stack inside the daemon and no interface is created.

## Addresses: DHCP or static

By default, resecon gets its address, gateway and DNS servers from the DHCP server on the VPN side, like the official client.

If the hub has no DHCP server, set a static address:

```toml
[profile.static]
address = "10.20.0.50/24"   # required: IPv4 address with prefix length
gateway = "10.20.0.1"       # optional, must be inside the subnet; needed for routes and default_gateway
dns = ["10.20.0.1"]         # optional: used by SOCKS5 name resolution and by nic.dns
```

This works in both modes. In the app, choose **Static** as the address source.

## Routes and the default gateway

These settings apply to `nic` mode.

```toml
[profile.nic]
routes = ["10.20.0.0/16", "192.168.50.0/24"]
default_gateway = false
```

- The VPN subnet itself is always reachable. A subnet from DHCP wider than `/8` is refused (a mask such as `128.0.0.0` would send half of the Internet to the hub), and so is a subnet of public addresses, unless `accept_public_routes` or `default_gateway` is set: the profile fails to connect with a message.
- Neither a pushed route nor the VPN subnet may take over the router or a DNS server of a network this computer is already on (the local network, another VPN): a `/32` to your router, or a `/25` inside your `/24` that holds it, is ignored, or refused for the subnet. A wider route does not take it over (the existing route stays) and is accepted; one of the same size is accepted on macOS, where the existing route stays, and refused on Linux, where the VPN's route would win. Other hosts of a local network are not protected: a hub may use part of a wide network you are on, such as a `10.0.0.0/8` guest Wi-Fi or a Docker bridge. Nor are special ranges accepted (`127.0.0.0/8`, `169.254.0.0/16`, multicast). To use a route anyway, put it in `routes`.
- **Routes pushed by the hub** (DHCP options 121 and 249) are applied automatically if they lead to a private network (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`). Routes wider than `/8` are always ignored, so a hub, or another client on it answering DHCP, cannot take all your traffic. Use `default_gateway` for that.
- `accept_public_routes = true`: also apply pushed routes to public addresses. Only for a hub you trust: a route such as `8.0.0.0/8` holds `8.8.8.8` and would send your DNS lookups through the hub. Ignored routes are listed in the log.
- `routes`: extra networks to send through the VPN. They go through the gateway (from DHCP or `static.gateway`).
- `default_gateway = true`: send all traffic through the VPN. resecon keeps the route to the VPN server, and to the HTTP proxy if you use one, on your normal connection.

With `default_gateway`, resecon also blocks IPv6 traffic outside your local networks, and reaches the VPN server over IPv4 (so a server, or proxy, reachable only over IPv6 cannot be used with `default_gateway`). resecon carries only IPv4: without the block, programs would reach IPv6 sites outside the VPN. If another VPN already sends all traffic through itself, the connection fails with a message instead of taking its routes over: disconnect it first, or turn `default_gateway` off.

With `default_gateway`, the connection also fails, and undoes what it set, if IPv6 cannot be blocked or the VPN's DNS servers cannot be set (with `dns`, also if the hub gives no DNS server and `static.dns` sets none): the profile is never shown as connected while IPv6 traffic or DNS lookups could leave through your usual network. A computer without IPv6 at all is not an error.

Everything resecon adds is removed when the profile disconnects, and cleaned up at the next start if the daemon was killed. A route that already existed, from another VPN or your local network, is left as it is: resecon neither changes nor removes it.

## DNS

These settings apply to `nic` mode.

| Setting | What resecon does |
|---|---|
| Nothing set, and the hub pushes DNS servers and domains | Names in those domains are resolved by the VPN DNS servers; everything else by your usual DNS. A pushed domain that is a public suffix (`com`, `co.uk`, `github.io`) is ignored; names outside the public DNS, such as `corp`, `lan` or `home.arpa`, are used |
| `dns = true` | Uses the VPN DNS servers for `dns_domains`, or for the domains the hub pushes if `dns_domains` is empty |
| `dns = true` and `default_gateway = true` | Uses the VPN DNS servers for every name |

```toml
[profile.nic]
dns = true
dns_domains = ["corp.example", "lab.corp.example"]
```

Domains must be plain host names. resecon configures DNS through `scutil` on macOS and `resolvectl` (systemd-resolved) on Linux.

If the DNS servers cannot be set (no `resolvectl` on Linux, for example), names under those domains are resolved by your usual DNS servers. Without `default_gateway`, the profile connects anyway and shows a **Warning** in its status (in the app, the menu and `resecon status`); with `default_gateway`, the connection fails (see [Routes](#routes-and-the-default-gateway)).

A domain pushed by the hub sends every lookup under it to the hub's DNS servers, even when `dns` is off: so a pushed domain is used only if it is a plain host name and not a public suffix, under which anyone can register names. Names outside the public DNS (`corp`, `lan`, `internal`, `home.arpa`) are fine. Ignored domains are listed in the log.

Any other domain the hub pushes is used, including a public one such as `example.com`: lookups of names under it then go to the hub's DNS servers, which can answer what they like (HTTPS still checks certificates). To use only the domains you chose, set `dns_domains`: they replace the pushed ones.

## SOCKS5 proxy

These settings apply to `socks` mode.

```toml
[profile.socks]
listen = "127.0.0.1:1080"   # default
username = "me"             # optional: require this user name and password
password = "proxy-secret"
allow_remote = false        # true: listen on an address other computers can reach
```

Names are resolved on the VPN side, so `socks5h://` works: for example `curl -x socks5h://127.0.0.1:1080 http://intranet.corp.example/`.

`listen` must be on this computer (`127.0.0.1`, `::1` or `localhost`). Otherwise anyone on your network could use the proxy to reach the VPN, so another address needs `allow_remote = true` together with a user name and password. A profile that does not follow this fails to connect with a message.

On this computer, every program and every user account can use a proxy without a user name: on a computer shared with other people, set `username` and `password`. The daemon saves that password as a hash (`password_hash`, PBKDF2-SHA256).

## Port forwarding

A forward listens on a local port and connects each client to a host behind the VPN. It works in both modes, and a profile can have several.

```toml
[[profile.forward]]
listen = "127.0.0.1:13389"
target = "10.20.0.5:3389"

[[profile.forward]]
listen = "127.0.0.1:2222"
target = "build.corp.example:22"
```

Then connect your RDP client to `127.0.0.1:13389`.

`listen` must be on this computer (`127.0.0.1`, `::1` or `localhost`). A forward has no password: anyone who reaches it reaches the target. To listen on another address anyway, set `allow_remote = true` in that `[[profile.forward]]`.

In `socks` mode the target is always reached through the VPN. In `nic` mode it is reached with the computer's own routes: through the VPN for addresses routed there, directly otherwise. So a forward open to the network (`allow_remote`) to `127.0.0.1` or to a host of your local network makes that service reachable by other computers.

`listen` takes a port number (`0` lets the system choose), not a service name such as `http`. Ports below 1024 (for SOCKS5 too) can only be set in the config file, by an administrator: the daemon runs as root and could otherwise take the port of a service of this computer. The app keeps such a port once it is in the file.

## Saved passwords

The daemon never sends a saved password back, to the app or to `resecon` commands.

| Password | What the config file holds |
|---|---|
| VPN, SoftEther password authentication | `password_hash`: the hash the login is computed from, `SHA0(password + USER)` in hex, as the official client saves it. It is all the login needs, so whoever reads the file can still connect to that VPN as you, but not learn the password, which you may use elsewhere |
| VPN, `auth = "radius"` | `password` as it is: the server needs the password itself |
| SOCKS5 (`[profile.socks]`) | `password_hash`: PBKDF2-SHA256 with a random salt |
| HTTP proxy | The password as it is, in `proxy`: it is sent to the proxy as it is |

The daemon converts the passwords of a file written by an older version, or by hand, when it starts or reloads it, and rewrites the file. Like any change saved by the daemon, this drops the file's comments.

The hash is computed with the user name: changing `user` asks for the password again.

To keep a password out of the file entirely, for a RADIUS account whose password is your company account's for example, tick **Ask for the password at each connection** in the app, or set:

```toml
ask_password = true
```

The app and `resecon connect` then ask for it at each connection. The daemon keeps it in memory until the profile is disconnected, also across reconnections; a password the server refuses is not tried again. Such a profile cannot connect automatically (`auto_connect`).

## Server certificate

resecon checks the server certificate before it sends anything, your credentials included:

1. If `cert_sha256` is set, the certificate must have exactly that fingerprint. If it does not, the connection stops: someone may be impersonating the server. Ask its administrator. If the certificate really changed, put the new fingerprint in `cert_sha256` (the saved password is then asked for again).
2. Otherwise the certificate must be trusted by the system: one from a public authority, or from your company's authority if your Mac trusts it.
3. Otherwise (a self-signed certificate, usual with SoftEther) the connection stops and shows the certificate's SHA-256 fingerprint. Compare it with the one the server's administrator gave you, then trust it: **Trust and Connect** in the app, or `resecon trust <profile>` on the command line. If the profile has a saved password, type it: a saved password is never sent to a certificate it was not saved with. resecon writes the fingerprint into `cert_sha256` and connects.

With a fingerprint you were given beforehand, `resecon trust <profile> <sha256>` checks that the server presented that one before trusting it.

Comparing the fingerprint is the step that matters: if someone was between you and the server at that moment, the fingerprint shown is theirs, and trusting it lets them receive what the profile sends. After that, only that certificate is accepted.

**RADIUS profiles** (`auth = "radius"`) send the password as it is, inside TLS: a server that passes the check would receive it. So they connect only to a pinned certificate. A certificate the system trusts (rule 2), or the check turned off, is not enough: the first connection stops on it as in rule 3, with a text that says why, and you pin it the same way. When the server's certificate is renewed, the connection stops again until the new one is pinned.

`insecure_skip_verify = true` turns the check off. Anyone between you and the server could then pretend to be it: read your traffic and connect to the VPN as you. It has no effect on RADIUS profiles, which need a pinned certificate. Use it for tests only. The app asks before turning the check off, and offers to turn it back on for profiles that have it off.

To get the fingerprint ahead of time (to give it to your users, or to put it in profiles you distribute):

```sh
resecon debug dump -server vpn.example.com:443 -insecure -duration 1s
```

Copy the value after `cert sha256=` into `cert_sha256`. The authentication error printed after that line is expected: the command does not send your credentials.

## Reaching the server through an HTTP proxy

```toml
proxy = "http://proxy.example.com:8080"
proxy = "http://user:password@proxy.example.com:8080"
```

resecon sends a `CONNECT` request to the proxy. The port is required. The proxy credentials are sent only when both the user name and password are set.

The daemon never sends the proxy password back, to the app or to `resecon` commands: the app has a separate **Proxy password** field (leave it empty to keep the saved one). Changing the proxy's host or port asks for the proxy password and the VPN password again; changing its user asks for the proxy password.

The proxy credentials travel in clear to the proxy (Basic authentication), as with any HTTP proxy: whoever controls the network path to the proxy can read them. That includes any program allowed to use the daemon, which can add a profile that routes the proxy's address through a VPN of its own. Prefer a proxy without authentication, or one on a network you trust.

## Control socket

The app and the `resecon` command talk to the daemon through a Unix socket. You normally do not need these settings.

```toml
[api]
socket = "/var/run/resecon.sock"   # default for the system daemon
group = "admin"                    # group allowed to use the socket
lock_profiles = false              # true: profiles change only in this file
```

With `lock_profiles = true`, the daemon refuses every change to the profiles through the socket: adding, editing or deleting one, and trusting a new server certificate. The app and `resecon` can still connect, disconnect and reorder them. It is meant for a company that deploys the profiles: a program running under an account allowed to use the socket can then no longer add a profile that sends the computer's traffic or DNS to a server of its own. Edit the file as root and run `sudo resecon reload` to change a profile.

As root, the daemon reads the file only if it, and every folder above it, belongs to root and only root can write them; otherwise it starts without profiles and logs why. `service install` checks the same before registering the system daemon. A config file readable by other users (after an edit with `sudo vim`, say) is made readable by its owner only when the daemon loads it.

The `[api]` settings apply even when a profile has an error. If the file cannot be read at all, only root can use the socket until it is fixed (`sudo resecon reload`). On Linux, `sudo resecon reload` applies a new `group` and closes the connections opened before (the app reconnects if its user is still allowed); on macOS, run `sudo resecon service install` after changing it, which restarts the daemon.

See [Daemon](daemon.md) for the defaults and for permissions.
