# Troubleshooting

Start with the daemon log: it says why a connection failed. See [Logs](daemon.md#logs).

- [The app says "Cannot reach the daemon"](#the-app-says-cannot-reach-the-daemon)
- [The daemon runs an older version of resecon than this app](#the-daemon-runs-an-older-version-of-resecon-than-this-app)
- [Permission denied on the control socket](#permission-denied-on-the-control-socket)
- [tls handshake / certificate errors](#tls-handshake--certificate-errors)
- [server error 9 (authentication failed)](#server-error-9-authentication-failed)
- [Connected, but hosts behind the VPN do not answer](#connected-but-hosts-behind-the-vpn-do-not-answer)
- [Names behind the VPN do not resolve](#names-behind-the-vpn-do-not-resolve)
- [Connecting through an HTTP proxy fails](#connecting-through-an-http-proxy-fails)
- [macOS says the app is damaged or cannot be opened](#macos-says-the-app-is-damaged-or-cannot-be-opened)
- [Server error codes](#server-error-codes)

## The app says "Cannot reach the daemon"

The daemon is not registered, or not running.

macOS:

```sh
sudo /Applications/resecon.app/Contents/MacOS/resecon service install
```

Linux:

```sh
sudo resecon service install
systemctl status resecon
```

## The daemon runs an older version of resecon than this app

The app was updated but the daemon still runs the previous version, so it does not understand a new request. Register the daemon again:

```sh
sudo /Applications/resecon.app/Contents/MacOS/resecon service install   # macOS
sudo resecon service install                                             # Linux
```

The in-app update does this for you; it happens after updating by hand or with `brew upgrade --greedy`.

## Permission denied on the control socket

`permission denied on /var/run/resecon.sock` means your account is not in the group allowed to use the daemon. See [Permissions](daemon.md#permissions). Until then, `sudo resecon …` works.

## tls handshake / certificate errors

`the server certificate is not trusted` (in the app: **Unknown Server Certificate**) is normal at the first connection to a SoftEther server with a self-signed certificate. Nothing was sent to the server. Compare the fingerprint with the one the server's administrator gave you, then trust it: **Trust and Connect** in the app, or `resecon trust <profile>`, with the profile's password if one is saved. See [Server certificate](configuration.md#server-certificate).

`the server certificate changed` (in the app: **Server Certificate Changed**) means the server now presents another certificate than the one you pinned. Check with the server administrator before updating `cert_sha256`: it can also mean someone is intercepting the connection.

`enter the password again` when saving a profile: you changed its server, hub, user, authentication, proxy or certificate check, and a saved password is not kept across such changes. Type it again.

## server error 9 (authentication failed)

- Check the user name, the password and the hub.
- For an account checked by RADIUS or a Windows domain, enable **RADIUS / NT domain authentication** (`auth = "radius"`).
- With an empty password, resecon tries anonymous authentication.

## Connected, but hosts behind the VPN do not answer

In `nic` mode, only the VPN subnet and the routes the hub pushes are sent through the VPN. Run `resecon status <profile>` and check the address and gateway, then:

- add the networks you need to `routes`, or set `default_gateway = true` (see [Routes](configuration.md#routes-and-the-default-gateway));
- remember that pushed routes wider than `/8` are ignored on purpose.

In `socks` mode, only apps that use the proxy reach the VPN.

## Names behind the VPN do not resolve

In `nic` mode, VPN DNS is used only for the domains the hub pushes, or the ones in `dns_domains`. Set `dns = true` and list your domains (see [DNS](configuration.md#dns)).

On Linux, VPN DNS needs systemd-resolved. Check with `resolvectl status`.

In `socks` mode, use `socks5h://` (not `socks5://`) so that names are resolved on the VPN side.

## Connecting through an HTTP proxy fails

- `proxy authentication failed`: check the user name and password in the `proxy` URL.
- The URL must be `http://` with a port, for example `http://proxy.example.com:8080`.

## macOS says the app is damaged or cannot be opened

resecon is not notarized by Apple. Right-click the app in Finder and choose **Open**, or run:

```sh
xattr -dr com.apple.quarantine /Applications/resecon.app
```

## Server error codes

| Code | Meaning |
|---|---|
| 1 | Connection failed |
| 2 | Not a SoftEther VPN server |
| 3 | Disconnected by the server |
| 7 | Authentication method not supported by the hub |
| 8 | Hub not found |
| 9 | Authentication failed |
| 10 | Hub is stopping |
| 11 | Session removed by the server |
| 12 | Access denied |
| 13 | Session timed out |
| 15, 16, 20, 63 | Too many connections, sessions or users |
| 105 | The server cannot accept connections now |
| 109 | Your IP address is not allowed |
