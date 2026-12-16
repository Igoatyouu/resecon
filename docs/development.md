# Development

- [Building](#building)
- [Running the tests](#running-the-tests)
- [Test environment](#test-environment)
- [Testing the macOS app in a VM](#testing-the-macos-app-in-a-vm)
- [Releasing](#releasing)

## Building

Requires Go (the version in [`go.mod`](../go.mod)).

### macOS

The CLI needs cgo for launchd socket activation, and the app needs cgo for Cocoa and OpenGL. Xcode Command Line Tools provide both.

```sh
go build -o dist/resecon ./cmd/resecon
go build -o dist/resecon-gui ./cmd/resecon-gui
packaging/macos/build-app.sh dist/resecon-gui dist/resecon 0.0.0-dev dist
open dist/resecon.app
```

`build-app.sh` assembles `dist/resecon.app` and signs it ad hoc. `dist/` is ignored by git.

To build a version number into the binaries, as releases do, add `-ldflags "-X main.version=1.2.3"`. Builds without it report `dev` and never check for updates.

### Linux

The CLI is pure Go:

```sh
CGO_ENABLED=0 go build -o resecon ./cmd/resecon
```

The app needs cgo and the X11 / OpenGL headers. On Debian or Ubuntu:

```sh
sudo apt-get install -y gcc libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev wayland-protocols
go build -o resecon-gui ./cmd/resecon-gui
```

## Running the tests

```sh
go test ./...
go vet ./...
govulncheck ./...
```

`TestLiveRelease` in `internal/update` checks the latest real release end to end (API, download, checksum, app verification) without installing anything. It talks to GitHub, so it only runs when asked:

```sh
RESECON_LIVE_UPDATE_TEST=1 go test -run Live -v ./internal/update
```

## Test environment

resecon changes routes and DNS, so the integration tests run in virtual machines, never on your own network setup.

| VM | Kind | Role |
|---|---|---|
| `vpn-server` | Lima, Ubuntu 24.04 | SoftEther VPN Server 5.01 (hub `VPN`, user `test` / `testpass`). On the VPN side, `10.99.0.0/24` has DHCP, DNS (`vpn.test`), HTTP, SMB and SSH; `10.100.0.1` is behind a static route; squid listens on 3128 |
| `client-linux` | Lima, Ubuntu 24.04 | Linux tests. The official client is installed for comparison |
| `client-mac` | Tart, macOS 26 | macOS tests (`admin` / `admin`, passwordless `sudo`) |

vmnet NAT blocks traffic between VMs, so `dev/relay`, running on the host, forwards `<host bridge IP>:8443` to `vpn-server:443` and `:3128` to squid.

```sh
dev/vm/up.sh               # start the VMs and the relay; prints the addresses to use
dev/vm/mac-ssh-setup.sh    # once: install an SSH key in client-mac
source dev/vm/env.sh       # helpers: mac_ssh, mac_scp, lima_ip, ...
```

First setup: run `dev/vm/server-setup.sh` and `dev/vm/client-linux-setup.sh` as root inside each VM. Both can be run again safely.

### Test scripts

Run them inside the client VMs.

| Script | Tests |
|---|---|
| `dev/test/daemon-socks.sh` | User daemon and CLI: SOCKS5, port forwards, authentication errors |
| `dev/test/daemon-nic.sh` | Linux `nic` mode (`sudo`). A third argument `true` also tests `default_gateway` |
| `dev/test/daemon-nic-mac.sh` | macOS `nic` mode (`sudo`). Same arguments |
| `dev/test/service.sh` | systemd / launchd registration, and use by a non-root user |
| `dev/test/static.sh` | Static addresses in both modes (`sudo`) |
| `dev/test/crash-mac.sh` | `kill -9` of the daemon while connected on macOS, then cleanup and reconnection at restart (`sudo`) |
| `dev/test/gui-linux.sh` | Starts the app under Xvfb, adds a profile with xdotool, takes a screenshot |
| `dev/vm/official-client-check.sh` | Checks the server setup with the official client |

The daemon always runs under `timeout` in the tests and cleans its routes, interfaces and DNS on `SIGTERM`.

## Testing the macOS app in a VM

macOS VMs have no hardware OpenGL, so `dev/macgui/build.sh` builds a test version of the app without the GLFW requirement. Run it in the VM's graphical session with `dev/macgui/run.sh <command>` (SSH sessions cannot reach the window server).

`click X Y [move]` clicks or moves the pointer (coordinates in points), `wins resecon` lists the windows, `screencapture -x` takes a screenshot. Start the VM with a display: `tart run --vnc-experimental client-mac` (`--no-graphics` has none).

## Local diagnostics

Production builds exclude direct VPN diagnostics. For development on an isolated test machine, build with `go build -tags resecon_debug -o dist/resecon-debug ./cmd/resecon`. See `dist/resecon-debug debug dump -help` or `debug socks -help`. Use `-ask-password` for a prompt. RADIUS also requires `-cert-sha256`. Do not distribute diagnostic builds. Captures contain private traffic.

## Releasing

Releases are built by [`.github/workflows/release.yml`](../.github/workflows/release.yml) from a tag. Tags ending in `-rc.N` are published as pre-releases, which the in-app updater ignores.

1. Add a section for the version to [`CHANGELOG.md`](../CHANGELOG.md). The release description is taken from it, and the workflow fails if the section is missing.
2. Commit and push to `main`.
3. Tag and push:

   ```sh
   git tag -a v1.2.3 -m "resecon v1.2.3"
   git push origin v1.2.3
   ```

4. If the workflow did not start on the tag push, start it by hand, on the tag (the workflow refuses another ref: the build provenance must name the tag):

   ```sh
   gh workflow run Release --repo Igoatyouu/resecon --ref v1.2.3 -f tag=v1.2.3
   ```

5. The workflow leaves a draft. Review the tag and run the [signing script](updates.md#signed-releases) from a trusted checkout. It **publishes** the draft once the checks and signature upload succeed. Append `--keep-draft` to sign and test first, then run again without the flag to publish.

   ```sh
   packaging/release/sign-release.sh v1.2.3
   ```

   See [Signed releases](updates.md#signed-releases).

Before building, the workflow runs [govulncheck](https://go.dev/doc/security/vuln/) on what it ships, with the Go version it builds with (the latest patch release of Go 1.27): a known vulnerability reachable from the code stops the release. [`vulncheck.yml`](../.github/workflows/vulncheck.yml) runs the same check every week.

After stable publication, the [Homebrew workflow](../.github/workflows/homebrew.yml) verifies the signed checksums and all three archives, then writes the Homebrew cask and formula of that version to [Igoatyouu/homebrew-tap](https://github.com/Igoatyouu/homebrew-tap), with [`packaging/homebrew/generate.sh`](../packaging/homebrew/generate.sh). It pushes with the deploy key stored in the `HOMEBREW_TAP_DEPLOY_KEY` secret; without the secret, the tap is left unchanged and the workflow prints a warning. Change the recipes in `generate.sh`, never in the tap.

To check the recipes locally:

```sh
packaging/homebrew/generate.sh v1.2.3 <dir with the release zips> /tmp/tap
brew style /tmp/tap/Casks/resecon.rb /tmp/tap/Formula/resecon.rb
```

The release contains:

| File | Contents |
|---|---|
| `resecon-v1.2.3-macos-arm64.zip` | `resecon.app` (with `resecon` and `resecon-gui` inside), LICENSE, NOTICE, README |
| `resecon-v1.2.3-linux-amd64.zip`, `...-linux-arm64.zip` | `resecon`, LICENSE, NOTICE, README |
| `SHA256SUMS` | SHA-256 of each archive |
| `SHA256SUMS.sig` | Signature of `SHA256SUMS` with the release key, added by `sign-release.sh` |
