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
- [Server certificate](#server-certificate)
- [Reaching the server through an HTTP proxy](#reaching-the-server-through-an-http-proxy)
- [Control socket](#control-socket)

## Where the file is

| Daemon | macOS | Linux |
|---|---|---|
| System daemon (the usual one) | `/etc/resecon/config.toml` | `/etc/resecon/config.toml` |
| User daemon (`service install --user`) | `~/Library/Application Support/resecon/config.toml` | `~/.config/resecon/config.toml` |

`resecon service install` creates the file with commented examples if it does not exist. It is readable by its owner only (mode `0600`) because it holds passwords in clear text.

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
password = "secret"
auth = "radius"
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
| `server` | required | `host:port` of the VPN server. The port defaults to `443` |
| `hub` | required | Virtual hub name |
| `user` | required | User name |
| `password` | empty | Password. Empty means anonymous authentication |
| `auth` | empty | `"radius"` for RADIUS or NT domain accounts. The password is then sent as is inside the TLS connection, which is what the SoftEther server needs for those accounts |
| `mode` | `"socks"` | `"nic"` (virtual network interface, system daemon only) or `"socks"` (local SOCKS5 proxy) |
| `auto_connect` | `false` | Connect when the daemon starts |
| `cert_sha256` | empty | SHA-256 of the server certificate, to pin a self-signed certificate. See [Server certificate](#server-certificate) |
| `insecure_skip_verify` | `false` | Do not verify the server certificate. For tests only |
| `proxy` | empty | HTTP proxy to reach the server: `http://host:port` or `http://user:password@host:port` |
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

- The VPN subnet itself is always reachable.
- **Routes pushed by the hub** (DHCP options 121 and 249) are applied automatically. For safety, routes wider than `/8` are ignored, so a hub, or another client on it answering DHCP, cannot take all your traffic. Use `default_gateway` for that.
- `routes`: extra networks to send through the VPN. They go through the gateway (from DHCP or `static.gateway`).
- `default_gateway = true`: send all traffic through the VPN. resecon keeps the route to the VPN server, and to the HTTP proxy if you use one, on your normal connection.

Everything resecon adds is removed when the profile disconnects, and cleaned up at the next start if the daemon was killed.

## DNS

These settings apply to `nic` mode.

| Setting | What resecon does |
|---|---|
| Nothing set, and the hub pushes DNS servers and domains | Names in those domains are resolved by the VPN DNS servers; everything else by your usual DNS |
| `dns = true` | Uses the VPN DNS servers for `dns_domains`, or for the domains the hub pushes if `dns_domains` is empty |
| `dns = true` and `default_gateway = true` | Uses the VPN DNS servers for every name |

```toml
[profile.nic]
dns = true
dns_domains = ["corp.example", "lab.corp.example"]
```

Domains must be plain host names. resecon configures DNS through `scutil` on macOS and `resolvectl` (systemd-resolved) on Linux.

## SOCKS5 proxy

These settings apply to `socks` mode.

```toml
[profile.socks]
listen = "127.0.0.1:1080"   # default
username = "me"             # optional: require this user name and password
password = "proxy-secret"
```

Names are resolved on the VPN side, so `socks5h://` works: for example `curl -x socks5h://127.0.0.1:1080 http://intranet.corp.example/`.

Keep `listen` on `127.0.0.1` unless you set a user name and password: on another address, anyone on your network could use the proxy to reach the VPN.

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

## Server certificate

resecon checks the server certificate in this order:

1. If `cert_sha256` is set, the certificate must have exactly that fingerprint.
2. Otherwise it must be trusted by the system (a certificate from a public authority, for example).
3. `insecure_skip_verify = true` turns the check off. Anyone between you and the server could then read your traffic and, with `auth = "radius"`, your password. Use it for tests only.

SoftEther servers usually have a self-signed certificate, so pin it. To get the fingerprint:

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

## Control socket

The app and the `resecon` command talk to the daemon through a Unix socket. You normally do not need these settings.

```toml
[api]
socket = "/var/run/resecon.sock"   # default for the system daemon
group = "admin"                    # group allowed to use the socket
```

See [Daemon](daemon.md) for the defaults and for permissions.
