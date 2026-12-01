#!/bin/bash
# resecon.app を組み立てる。
# 使い方: build-app.sh <resecon-gui バイナリ> <resecon バイナリ> <バージョン> <出力ディレクトリ>
#   → <出力ディレクトリ>/resecon.app
# resecon (CLI) も同梱する (Homebrew Cask がここから bin にリンクする)。
set -euo pipefail
GUI=$1 CLI=$2 VERSION=$3 OUT=$4
HERE=$(cd "$(dirname "$0")" && pwd)
APP="$OUT/resecon.app"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
install -m 755 "$GUI" "$APP/Contents/MacOS/resecon-gui"
install -m 755 "$CLI" "$APP/Contents/MacOS/resecon"
cp "$HERE/resecon.icns" "$APP/Contents/Resources/resecon.icns"
sed "s/@VERSION@/$VERSION/g" "$HERE/Info.plist.in" > "$APP/Contents/Info.plist"
plutil -lint "$APP/Contents/Info.plist" >/dev/null
# ad-hoc 署名 (Apple Silicon では未署名のバイナリは起動できない。バンドル全体として署名し直す)
codesign --force --deep --sign - "$APP"
codesign --verify --deep --strict "$APP"
echo "$APP"
