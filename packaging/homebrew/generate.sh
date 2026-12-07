#!/bin/bash
# Writes the Homebrew cask (macOS app) and formula (Linux CLI) for a release.
#
#   packaging/homebrew/generate.sh <version> <dir with the release zips> <tap checkout>
#
# The release workflow runs it and pushes the result to Igoatyouu/homebrew-tap.
#
# The cask declares auto_updates: the app updates itself (in-app updates), so `brew upgrade`
# leaves it alone, like other self-updating apps. The formula is for Linux, which has no in-app
# updates: `brew upgrade` updates it.
set -euo pipefail
VERSION=${1#v} DIST=$2 TAP=$3
REPO=Igoatyouu/resecon
LABEL=io.github.igoatyouu.resecon

sha() {
	local f="$DIST/resecon-v$VERSION-$1.zip"
	[ -f "$f" ] || { echo "missing $f" >&2; exit 1; }
	shasum -a 256 "$f" | cut -d' ' -f1
}
MAC=$(sha macos-arm64)
AMD64=$(sha linux-amd64)
ARM64=$(sha linux-arm64)

mkdir -p "$TAP/Casks" "$TAP/Formula"

cat >"$TAP/Casks/resecon.rb" <<EOF
cask "resecon" do
  version "$VERSION"
  sha256 "$MAC"

  url "https://github.com/$REPO/releases/download/v#{version}/resecon-v#{version}-macos-arm64.zip"
  name "resecon"
  desc "SoftEther VPN client with a menu bar app"
  homepage "https://github.com/$REPO"

  livecheck do
    url :url
    strategy :github_latest
  end

  # The app installs its own updates (with the administrator password, to update the daemon too)
  auto_updates true
  depends_on arch: :arm64
  depends_on macos: :monterey

  app "resecon.app"
  binary "#{appdir}/resecon.app/Contents/MacOS/resecon"

  # resecon is signed ad hoc, not notarized: without this, Gatekeeper refuses to open it
  postflight_steps do
    run "/usr/bin/xattr",
        args:           ["-dr", "com.apple.quarantine", "{{appdir}}/resecon.app"],
        writable_paths: ["resecon.app"],
        writable_base:  :appdir
  end

  uninstall launchctl: "$LABEL",
            quit:      "$LABEL",
            delete:    [
              "/Library/LaunchDaemons/$LABEL.plist",
              "/Library/PrivilegedHelperTools/$LABEL",
            ]

  zap trash: [
    "/etc/resecon",
    "~/Library/Caches/resecon",
    "~/Library/LaunchAgents/$LABEL-gui.plist",
    "~/Library/Preferences/fyne/$LABEL",
  ]

  caveats <<~EOS
    Register the VPN daemon, once and again after updating with brew. Choose one:

    1. System daemon (recommended). Every program reaches the VPN with no setting:
       SSH, browsers, curl, ping... It runs as root, like the official SoftEther
       client's service.
         sudo #{HOMEBREW_PREFIX}/bin/resecon service install

    2. User daemon, if you do not want a daemon running as root. SOCKS5 proxy
       only: nothing reaches the VPN until you configure each program by hand
       to use the proxy (SSH, Firefox, curl, git...), and ping and traceroute
       never do.
         #{HOMEBREW_PREFIX}/bin/resecon service install --user

    See https://github.com/$REPO/blob/main/docs/daemon.md

    Then open resecon from Launchpad. It installs its own updates.
  EOS
end
EOF

cat >"$TAP/Formula/resecon.rb" <<EOF
class Resecon < Formula
  desc "SoftEther VPN client (command-line tool and daemon)"
  homepage "https://github.com/$REPO"
  version "$VERSION"
  license "Apache-2.0"

  livecheck do
    url :stable
    strategy :github_latest
  end

  # On macOS, install the app instead: brew install --cask igoatyouu/tap/resecon
  depends_on :linux

  on_linux do
    on_intel do
      url "https://github.com/$REPO/releases/download/v#{version}/resecon-v#{version}-linux-amd64.zip"
      sha256 "$AMD64"
    end
    on_arm do
      url "https://github.com/$REPO/releases/download/v#{version}/resecon-v#{version}-linux-arm64.zip"
      sha256 "$ARM64"
    end
  end

  def install
    bin.install "resecon"
  end

  def caveats
    <<~EOS
      Register the VPN daemon, once and again after every brew upgrade. Choose one:

      1. System daemon (recommended). Every program reaches the VPN with no
         setting: SSH, browsers, curl, ping... It runs as root, like the
         official SoftEther client's service.
           sudo #{opt_bin}/resecon service install

      2. User daemon, if you do not want a daemon running as root. SOCKS5 proxy
         only: nothing reaches the VPN until you configure each program by hand
         to use the proxy (SSH, Firefox, curl, git...), and ping and traceroute
         never do.
           #{opt_bin}/resecon service install --user

      See https://github.com/$REPO/blob/main/docs/daemon.md
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/resecon version")
  end
end
EOF

cat >"$TAP/README.md" <<EOF
# Igoatyouu/homebrew-tap

Homebrew packages for [resecon](https://github.com/$REPO), a SoftEther VPN client.

Homebrew asks you to trust a third-party tap before using it:

\`\`\`sh
brew tap igoatyouu/tap
brew trust igoatyouu/tap
\`\`\`

| System | Install | Updates |
|---|---|---|
| macOS (Apple Silicon) | \`brew install --cask resecon\` | The app updates itself |
| Linux | \`brew install resecon\` | \`brew upgrade resecon\` |

After installing, register the VPN daemon once. Choose one:

1. **System daemon (recommended).** Every program reaches the VPN with no setting: SSH, browsers, curl, ping... It runs as root, like the official SoftEther client's service.

   \`\`\`sh
   sudo "\$(brew --prefix)/bin/resecon" service install
   \`\`\`

2. **User daemon**, if you do not want a daemon running as root. SOCKS5 proxy only: nothing reaches the VPN until you configure each program by hand to use the proxy (SSH, Firefox, curl, git...), and ping and traceroute never do.

   \`\`\`sh
   "\$(brew --prefix)/bin/resecon" service install --user
   \`\`\`

See [System or user daemon](https://github.com/$REPO/blob/main/docs/daemon.md#system-or-user-daemon). On Linux, run the command again after each \`brew upgrade\`.

The files here are generated by the [release workflow](https://github.com/$REPO/blob/main/.github/workflows/release.yml) of resecon: change them there, not here.
EOF

echo "wrote $TAP/Casks/resecon.rb, $TAP/Formula/resecon.rb, $TAP/README.md for $VERSION"
