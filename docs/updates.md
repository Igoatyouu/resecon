# Updates

- [macOS: in-app updates](#macos-in-app-updates)
- [Installed with Homebrew](#installed-with-homebrew)
- [What an update checks before installing](#what-an-update-checks-before-installing)
- [What it trusts](#what-it-trusts)
- [Signed releases](#signed-releases)
- [Builds without updates](#builds-without-updates)
- [Privacy](#privacy)
- [Updating by hand](#updating-by-hand)

## macOS: in-app updates

The app asks GitHub for the latest release of this repository when it starts and then once a day. Pre-releases (versions such as `1.2.0-rc.1`) are never offered.

When a newer version exists:

- if the connection manager is open, it shows the version, the release notes and three buttons;
- if the app was started at login with no window, you get one notification, and the update is offered the next time you open the connection manager;
- the menu bar shows **Update to resecon x.y.z…** until you install it.

| Button | Does |
|---|---|
| **Install and Restart** | Downloads, checks and installs the update, then restarts the app |
| **Later** | Nothing. The update is offered again at the next start |
| **Skip This Version** | Stops offering this version. A later version is offered again |

Nothing is downloaded before you click **Install and Restart**. Installing:

1. verifies the signature on the checksums and downloads the macOS archive;
2. runs the checks below;
3. asks for your administrator password (when the system daemon is installed, or the app is not yours);
4. as administrator, copies the zip to a folder only the administrator can write and runs the checks again on that copy, so that a program running under your account cannot swap the files after they were checked;
5. prepares the new app in that folder, then moves it into place, in place of `resecon.app` (the old app is put back if that fails). Nothing is written in the app's folder before that move, and a link someone left in place of the app is replaced, not followed. In `/Applications`, the app then belongs to the administrator, so programs running under your account cannot change it;
6. runs `resecon service install` with the config file the daemon already uses, so the daemon runs the new version: for the system daemon, from the checked copy, as administrator; for the user daemon, from the new app, as you. VPN connections drop for a moment; profiles are kept;
7. starts the new version.

**Check for Updates…** in the menu checks at once, even for a version you skipped. Untick **Check for Updates Automatically** to stop the automatic checks.

On Linux, the app only links to the release page.

### Installed with Homebrew

The Homebrew cask declares that resecon updates itself (`auto_updates`), so the in-app update is the way to update, and `brew upgrade` skips resecon. `brew outdated` may still show the version Homebrew installed: that is expected for apps that update themselves.

`brew upgrade --greedy` would update it through Homebrew instead; then run `sudo "$(brew --prefix)/bin/resecon" service install` so the daemon runs the new version.

On Linux, the Homebrew formula is updated with `brew upgrade resecon`, followed by `sudo "$(brew --prefix)/bin/resecon" service install`.

## What an update checks before installing

| Check | Protects against |
|---|---|
| The archive comes from `https://github.com/Igoatyouu/resecon/releases/download/` and has the expected name | Being pointed at a file elsewhere |
| For every [signed release](#signed-releases), `SHA256SUMS` carries the resecon release key's signature and lists the archive | A release published by someone else, with the GitHub account or repository taken over |
| Its size and SHA-256 match what the GitHub API publishes for that release (and the signed `SHA256SUMS`) | A corrupted or altered download |
| Paths inside the zip stay inside the app; links are refused | A zip that writes outside its folder |
| The new app has the bundle id `io.github.igoatyouu.resecon` and the announced version | Installing another app, or a different version |
| `codesign --verify --deep --strict` passes | An app modified after it was built |
| The `resecon` command inside reports the announced version | A mismatched build |

The SHA-256, bundle id, version and code signature are checked a second time as administrator, on a copy only the administrator can write, just before installing.

## What it trusts

The updater requires a valid signature from a key embedded in the installed app. A compromised build step or dependency can still affect a signed release. The macOS ad hoc code signature does not establish an Apple Developer ID.

## Verifying a download

Download the zip, `SHA256SUMS` and `SHA256SUMS.sig` to a private directory. Use a checkout you already trust with independently authenticated public keys in `internal/update/sign.go`. Running code from the unverified download would defeat this check. Replace the sample path and version with the intended archive. Include the archive argument to verify its contents.

```sh
go run ./packaging/release verify /path/SHA256SUMS /path/resecon-vX.Y.Z-linux-amd64.zip
```

Require a successful exit and one verified archive. Check the intended version separately to avoid installing an old signed release. Abort installation if the signature or either file is missing.

## Signed releases

The release maintainer signs each release locally with a private key kept outside GitHub. Its `SHA256SUMS` file gets a signature, `SHA256SUMS.sig`. Apps built with that key's public half in [`internal/update/sign.go`](../internal/update/sign.go) install only signed releases, and do not offer a release before it is signed. The archive names in `SHA256SUMS` hold the version, so an older signed release cannot pass for a newer one.

Setting it up, once:

```sh
go run ./packaging/release keygen
```

It asks for a passphrase, writes the encrypted key to `~/.config/resecon/release-signing.key` and prints the public key to add to `publicKeys`. Keep a backup of the key file offline, and create a second key kept offline too, whose public key goes in the list as well: it lets you replace the first one. The version that first carries the key is installed the usual way; from then on, updates must be signed.

Run this from a trusted checkout after the workflow creates the draft. Verify that your local tag matches the reviewed commit first. Append `--keep-draft` to upload the signature without publishing while you test. Running the command without that flag verifies the artifacts again and publishes the draft.

```sh
packaging/release/sign-release.sh vX.Y.Z
```

It downloads the archives and `SHA256SUMS`, checks them, then checks the build provenance of each archive: GitHub attests, with [artifact attestations](https://docs.github.com/actions/security-for-github-actions/using-artifact-attestations), that the Release workflow of this repository built it from the tag, and the tag must point to the commit you have locally. Only then does it sign `SHA256SUMS` (it asks for the passphrase), check the signature with the keys of the source tree and upload `SHA256SUMS.sig`. So the key does not sign archives someone replaced on GitHub, or built from another commit. Fetch the tags first (`git fetch --tags`).

The script requires provenance for all three expected archives. It refuses to sign when verification fails or attestations are unavailable. After verifying the signature and archive hashes, it uploads the signature and publishes the draft. A retry verifies any existing signature. The Homebrew workflow checks the signed files independently after stable publication.

## Builds without updates

A build can name another repository, or check for no updates at all, for example when a company deploys resecon with its own tools:

```sh
go build -ldflags "-X github.com/Igoatyouu/resecon/internal/update.Repo=" -o resecon-gui ./cmd/resecon-gui
```

The update menu items are then hidden.

## Privacy

Checks go to `api.github.com` and downloads to GitHub's release storage. GitHub sees your IP address and a `User-Agent` of the form `resecon/0.5.0`. Nothing else is sent, and no other server is contacted.

## Updating by hand

### macOS

1. In the menu bar, choose **Quit**.
2. Replace `/Applications/resecon.app` with the new one from the release zip.
3. Register the daemon again:

   ```sh
   sudo /Applications/resecon.app/Contents/MacOS/resecon service install
   ```

### Linux

Install the new binary as in the [installation steps](../README.md#linux), then:

```sh
sudo resecon service install
```
