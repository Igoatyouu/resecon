# Updates

- [macOS: in-app updates](#macos-in-app-updates)
- [Installed with Homebrew](#installed-with-homebrew)
- [What an update checks before installing](#what-an-update-checks-before-installing)
- [What it trusts](#what-it-trusts)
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

1. downloads the macOS zip of the release;
2. runs the checks below;
3. asks for your administrator password;
4. replaces `resecon.app` (the old app is put back if the copy fails), then runs `resecon service install` with the config file the daemon already uses, so the daemon runs the new version. VPN connections drop for a moment; profiles are kept;
5. starts the new version.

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
| Its size and SHA-256 match what the GitHub API publishes for that release | A corrupted or altered download |
| Paths inside the zip stay inside the app; links are refused | A zip that writes outside its folder |
| The new app has the bundle id `io.github.igoatyouu.resecon` and the announced version | Installing another app, or a different version |
| `codesign --verify --deep --strict` passes | An app modified after it was built |
| The `resecon` command inside reports the announced version | A mismatched build |

## What it trusts

The update trusts this GitHub repository and the GitHub account that publishes its releases. Releases are built by the repository's [release workflow](../.github/workflows/release.yml) from a tagged commit.

resecon is signed ad hoc, not with an Apple Developer ID, so the signature proves the app was not modified after it was built, but not who built it. Someone who took over the GitHub account could publish a release that passes the checks above. The same is true of any download from the release page.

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
