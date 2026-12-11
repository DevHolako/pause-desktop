#!/usr/bin/env bash
# Construit l'installateur Windows et latest.yml dans release/ (même disposition que la
# version Electron, pour que ses clients reçoivent la mise à jour).
# Usage : scripts/package.sh <version>      Nécessite makensis (paquet nsis) ; MAKENSIS le remplace.
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${1:?version requise, ex. 2.0.0}"
VERSION="${VERSION#v}"
MAKENSIS="${MAKENSIS:-makensis}"

EXE="build/package/Pause.exe"
OUT="$EXE" scripts/build.sh "$VERSION"

# Amorce WebView2 fournie par Wails (installée seulement si le composant manque)
WAILS_DIR="$(go list -m -f '{{.Dir}}' github.com/wailsapp/wails/v3)"
WEBVIEW2="$WAILS_DIR/internal/commands/webview2/MicrosoftEdgeWebview2Setup.exe"
[ -f "$WEBVIEW2" ] || { echo "amorce WebView2 introuvable : $WEBVIEW2" >&2; exit 1; }

NAME="Pause-Setup-${VERSION}.exe"
rm -rf release && mkdir -p release
IFS=. read -r MA MI PA <<<"${VERSION%%-*}"
"$MAKENSIS" -V2 -INPUTCHARSET UTF8 \
  -DVERSION="$VERSION" -DVERSION4="${MA:-0}.${MI:-0}.${PA:-0}.0" \
  -DEXE="$PWD/$EXE" -DICON="$PWD/build/icon.ico" \
  -DWEBVIEW2="$WEBVIEW2" -DOUTFILE="$PWD/release/$NAME" \
  build/windows/installer.nsi

# latest.yml : lu par electron-updater dans les versions 1.x (sha512 en base64)
SHA512="$(openssl dgst -sha512 -binary "release/$NAME" | base64 -w0)"
SIZE="$(stat -c %s "release/$NAME")"
cat > release/latest.yml <<YML
version: ${VERSION}
files:
  - url: ${NAME}
    sha512: ${SHA512}
    size: ${SIZE}
path: ${NAME}
sha512: ${SHA512}
releaseDate: '$(date -u +%Y-%m-%dT%H:%M:%S.000Z)'
YML
echo "release/$NAME ($SIZE octets) + release/latest.yml"
