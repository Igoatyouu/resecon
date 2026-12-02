# Security policy

## Supported versions

Only the latest release receives fixes. The macOS app offers updates on its own; see [Updates](docs/updates.md).

## Reporting a vulnerability

Please do not open a public issue for a security problem. Use GitHub's private reporting instead: **Security** tab → **Report a vulnerability** on [Igoatyouu/resecon](https://github.com/Igoatyouu/resecon/security/advisories/new).

Include what you found, how to reproduce it, and the version (`resecon version`). You should get an answer within a week.

## What resecon protects

- The VPN server certificate is checked before anything is sent: against the fingerprint pinned in `cert_sha256`, or the system trust store. A self-signed certificate is pinned only after you compare its fingerprint (and type the profile's password, if one is saved), and a certificate that differs from the pinned one stops the connection. `insecure_skip_verify` turns the check off, for tests only. See [Server certificate](docs/configuration.md#server-certificate).
- The system daemon runs as root from a copy only root can write, and its control socket is limited to one group. See [Daemon](docs/daemon.md).
- Profiles, including passwords, are stored in a file only root can read (`0600`). The daemon never sends a password back (VPN, proxy or SOCKS5), and a saved password is used only with the server, hub, user, authentication, proxy and certificate check it was saved with: changing one of them asks for it again.
- Settings pushed by the VPN hub are filtered before they reach the system: DNS domains must be plain host names and not public suffixes, routes wider than `/8` are ignored, and routes to public addresses are applied only with `accept_public_routes`.
- SOCKS5 and port forwards listen only on this computer, unless a profile allows otherwise (`allow_remote`, with a password for SOCKS5).
- With `default_gateway`, IPv6 traffic outside the local networks is blocked, since resecon carries only IPv4. Routes that existed before the connection are never changed or removed.
- Updates come only from this repository's releases and are checked before installing, a second time as administrator on a copy only the administrator can write. Releases can be signed with a key that never goes to GitHub. [What they trust](docs/updates.md#what-it-trusts) explains the limits.
