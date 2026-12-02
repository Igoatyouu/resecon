#!/bin/bash
# Signs a published release, so that the in-app updater installs it:
#
#   packaging/release/sign-release.sh vX.Y.Z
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
# vX.Y.Z -f tag=vX.Y.Z). RESECON_SKIP_PROVENANCE=1 skips it (a private repository without artifact
# attestations): then compare the zips with a build of your own before signing.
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
# The commit of the tag as you have it: the zips must have been built from it
commit=$(git rev-parse --verify --quiet "refs/tags/$TAG^{commit}") || { echo "tag $TAG not found here: git fetch --tags, and check it is the commit you released" >&2; exit 1; }

"$GH" release download "$TAG" --repo "$REPO" --dir "$dir" --pattern SHA256SUMS --pattern '*.zip'
(cd "$dir" && shasum -a 256 -c SHA256SUMS)
# SHA256SUMS lists exactly the zips of this release
listed=$(awk '{ sub(/^\*/, "", $2); print $2 }' "$dir/SHA256SUMS" | sort)
present=$(cd "$dir" && for z in ./*.zip; do echo "${z#./}"; done | sort)
[ "$listed" = "$present" ] || { echo "SHA256SUMS does not list exactly the release's zips" >&2; exit 1; }
for f in $listed; do
  [[ $f =~ ^resecon-${TAG//./\\.}-[a-z0-9-]+\.zip$ ]] || { echo "unexpected file in SHA256SUMS: $f" >&2; exit 1; }
done

if [ "${RESECON_SKIP_PROVENANCE:-}" = 1 ]; then
  echo "WARNING: build provenance not checked (RESECON_SKIP_PROVENANCE=1)" >&2
else
  for f in $listed; do
    "$GH" attestation verify "$dir/$f" --repo "$REPO" \
      --signer-workflow "$REPO/.github/workflows/release.yml" \
      --source-ref "refs/tags/$TAG" --source-digest "$commit" \
      --deny-self-hosted-runners >/dev/null
    echo "provenance: $f built by the Release workflow from $TAG ($commit)"
  done
fi
go run ./packaging/release sign "$KEY" "$dir/SHA256SUMS"
go run ./packaging/release verify "$dir/SHA256SUMS"
"$GH" release upload "$TAG" "$dir/SHA256SUMS.sig" --repo "$REPO"
echo "signed $TAG"
