# Security policy

## Supported versions

Only the latest release receives fixes. The macOS app offers updates on its own; see [Updates](docs/updates.md).

## Reporting a vulnerability

Please do not open a public issue for a security problem. Use GitHub's private reporting instead: **Security** tab → **Report a vulnerability** on [Igoatyouu/resecon](https://github.com/Igoatyouu/resecon/security/advisories/new).

Include what you found, how to reproduce it, and the version (`resecon version`). You should get an answer within a week.

## What resecon protects

- The VPN server certificate is checked against the system trust store, or against the fingerprint pinned in `cert_sha256`.
- The system daemon runs as root from a copy only root can write, and its control socket is limited to one group. See [Daemon](docs/daemon.md).
- Profiles, including passwords, are stored in a file only root can read (`0600`).
- Settings pushed by the VPN hub are filtered before they reach the system: DNS domains must be plain host names, and routes wider than `/8` are ignored.
- Updates come only from this repository's releases and are checked before installing. [What they trust](docs/updates.md#what-it-trusts) explains the limits.
