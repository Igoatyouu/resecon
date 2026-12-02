#!/bin/bash
# Signs a published release, so that the in-app updater installs it:
#
#   packaging/release/sign-release.sh vX.Y.Z
#
# Downloads the release's zips and SHA256SUMS, checks the zips against SHA256SUMS, signs SHA256SUMS
# with the release key (it asks for the key's passphrase) and uploads SHA256SUMS.sig. Run it on your
# own computer, from the commit that holds the release key in internal/update/sign.go: the private
# key never goes to GitHub.
#
# Apps built with a release key ignore a release until it is signed. See docs/updates.md.
set -euo pipefail
TAG=${1:-}
[[ $TAG =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$ ]] || { echo "usage: $0 vX.Y.Z" >&2; exit 2; }
REPO=${RESECON_REPO:-Igoatyouu/resecon}
KEY=${RESECON_RELEASE_KEY:-$HOME/.config/resecon/release-signing.key}
GH=${GH:-gh}
cd "$(dirname "$0")/../.."

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
"$GH" release download "$TAG" --repo "$REPO" --dir "$dir" --pattern SHA256SUMS --pattern '*.zip'
(cd "$dir" && shasum -a 256 -c SHA256SUMS)
go run ./packaging/release sign "$KEY" "$dir/SHA256SUMS"
go run ./packaging/release verify "$dir/SHA256SUMS"
"$GH" release upload "$TAG" "$dir/SHA256SUMS.sig" --repo "$REPO"
echo "signed $TAG"
