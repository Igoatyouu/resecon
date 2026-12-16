#!/bin/bash
# Signs and publishes a draft, or verifies and signs an earlier public release:
#
#   packaging/release/sign-release.sh vX.Y.Z [--keep-draft]
#
# Use --keep-draft to sign before testing. Run again without it to publish.
#
# Downloads the release's zips and SHA256SUMS, checks the zips against SHA256SUMS, checks that each
# zip was built by the Release workflow of this repository from the tag as you have it here (its
# GitHub build provenance), signs SHA256SUMS with the release key (it asks for the key's passphrase)
# and uploads SHA256SUMS.sig. Run it on your own computer, from the commit that holds the release key
# in internal/update/sign.go: the private key never goes to GitHub.
#
# Without the provenance check, the key would sign whatever GitHub holds: zips replaced by someone
# who took over the repository, or built from another commit or on a runner of their own, would be
# signed too. A compromised step of the workflow itself, or of its dependencies, is not caught. The
# check needs a release made by the Release workflow run on the tag (gh workflow run Release --ref
# vX.Y.Z -f tag=vX.Y.Z).
#
# Apps built with a release key ignore a release until it is signed. See docs/updates.md.
set -euo pipefail
TAG=${1:-}
if ! [[ $TAG =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$ ]] ||
   [[ $# -gt 1 && ( $# -ne 2 || ${2:-} != --keep-draft ) ]]; then
  echo "usage: $0 vX.Y.Z [--keep-draft]" >&2
  exit 2
fi
keep_draft=${2:-}
REPO=${RESECON_REPO:-Igoatyouu/resecon}
KEY=${RESECON_RELEASE_KEY:-$HOME/.config/resecon/release-signing.key}
GH=${GH:-gh}
cd "$(dirname "$0")/../.."

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
# The commit of the tag as you have it: the zips must have been built from it
commit=$(git rev-parse --verify --quiet "refs/tags/$TAG^{commit}") || { echo "tag $TAG not found here: git fetch --tags, and check it is the commit you released" >&2; exit 1; }

files=("resecon-$TAG-linux-amd64.zip" "resecon-$TAG-linux-arm64.zip" "resecon-$TAG-macos-arm64.zip")
draft=$("$GH" release view "$TAG" --repo "$REPO" --json isDraft --jq .isDraft)
if [ -n "$keep_draft" ] && [ "$draft" != true ]; then
  echo "$TAG is not a draft" >&2
  exit 1
fi
"$GH" release download "$TAG" --repo "$REPO" --dir "$dir" --pattern 'SHA256SUMS*' --pattern '*.zip'
# Hash only the expected names. Never interpret downloaded checksums as local paths.
(cd "$dir" && shasum -a 256 "${files[@]}" > expected && cmp expected SHA256SUMS)
archives=("$dir"/*.zip)
[ "${#archives[@]}" = "${#files[@]}" ] || { echo "unexpected release archives" >&2; exit 1; }
for f in "${files[@]}"; do
  "$GH" attestation verify "$dir/$f" --repo "$REPO" \
    --signer-workflow "$REPO/.github/workflows/release.yml" \
    --source-ref "refs/tags/$TAG" --source-digest "$commit" \
    --deny-self-hosted-runners >/dev/null
  echo "provenance: $f built by the Release workflow from $TAG ($commit)"
done
# A previous run may already have uploaded the signature.
if [ ! -f "$dir/SHA256SUMS.sig" ]; then
  go run ./packaging/release sign "$KEY" "$dir/SHA256SUMS"
  go run ./packaging/release verify "$dir/SHA256SUMS" "${archives[@]}"
  "$GH" release upload "$TAG" "$dir/SHA256SUMS.sig" --repo "$REPO"
else
  go run ./packaging/release verify "$dir/SHA256SUMS" "${archives[@]}"
fi
if [ -n "$keep_draft" ]; then
  echo "signed $TAG (still a draft)"
  exit 0
fi
if [ "$draft" = true ]; then
  "$GH" release edit "$TAG" --repo "$REPO" --draft=false
fi
echo "signed $TAG"
