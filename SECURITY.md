# Security policy

## Supported versions

Only the latest release receives fixes. The macOS app offers updates on its own; see [Updates](docs/updates.md).

## Reporting a vulnerability

Please do not open a public issue for a security problem. Use GitHub's private reporting instead: **Security** tab → **Report a vulnerability** on [Igoatyouu/resecon](https://github.com/Igoatyouu/resecon/security/advisories/new).

Include what you found, how to reproduce it, and the version (`resecon version`). You should get an answer within a week.

## What resecon protects

- The VPN server certificate is checked before anything is sent: against the fingerprint pinned in `cert_sha256`, or the system trust store. A self-signed certificate is pinned only after you compare its fingerprint (and type the profile's password, if one is saved), and a certificate that differs from the pinned one stops the connection. `insecure_skip_verify` turns the check off, for tests only. See [Server certificate](docs/configuration.md#server-certificate).
- The system daemon runs as root from a copy only root can write, reads a config file only root can change, and its control socket is limited to one group. Members of that group, and the programs they run, can connect and edit profiles, including profiles that change routes and DNS; `lock_profiles` limits them to connecting and disconnecting the profiles of the file. On Linux, the service keeps only the capabilities it needs. See [Daemon](docs/daemon.md).
- Profiles, including passwords, are stored in a file only root can read (`0600`; a file found readable by others is made private when loaded). The daemon never sends a password back (VPN, proxy or SOCKS5), and a saved password is used only with the server, hub, user, authentication, proxy and certificate check it was saved with: changing one of them asks for it again.
- Settings pushed by the VPN hub are filtered before they reach the system: DNS domains must be plain host names and not public suffixes, routes wider than `/8` are ignored, and routes to public addresses are applied only with `accept_public_routes`. The subnet the hub assigns follows the same rules (nothing wider than `/8`, public only with `accept_public_routes` or `default_gateway`). Neither may take over the router or a DNS server of a network the computer is already on, by a route at least as specific as that network (the same size too on Linux, where the VPN's route would win). Other hosts of a local network are not protected, so that a hub can use part of a wide network the computer is on; nor is a DNS server outside the local networks, since a company's DNS server is often reachable only through its VPN; nor are the DNS domains the hub pushes, unless `dns_domains` replaces them.
- SOCKS5 and port forwards listen only on this computer, unless a profile allows otherwise (`allow_remote`, with a password for SOCKS5). On this computer, every program and user account can use them: set a SOCKS5 user name and password on a shared computer. Ports below 1024 are set only in the config file.
- With `default_gateway`, IPv6 traffic outside the local networks is blocked, since resecon carries only IPv4. Routes that existed before the connection are never changed or removed.
- Updates come only from this repository's releases and are checked before installing, a second time as administrator on a copy only the administrator can write. Releases are signed with a key that never goes to GitHub, after their GitHub build provenance shows they were built by the release workflow from the released tag. [What they trust](docs/updates.md#what-it-trusts) explains the limits.

## Limits

- With the SoftEther protocol, a server that passes the certificate check receives a hash of the password from which the password can be guessed offline, and RADIUS accounts send it as is inside TLS. Pin the certificate, and use long passwords.
- The HTTP proxy credentials travel in clear to the proxy (Basic authentication).
- Other clients on the same virtual hub share its network: one of them can answer DHCP or ARP before the hub's own server. resecon filters what DHCP can change (above), but with `default_gateway` the gateway comes from DHCP: use it only on a hub whose clients you trust, or with the hub's DHCP filtering.
- The macOS app is signed ad hoc, not with an Apple Developer ID, and is not notarized: the code signature proves it was not changed after it was built, not who built it.
