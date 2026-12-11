#!/usr/bin/env bash
# Compile Pause.exe pour Windows (depuis Linux/WSL ou Windows avec bash), sans CGO.
# Usage : scripts/build.sh [version]   (défaut : 2.0.0) ; OUT change le fichier produit.
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${1:-2.0.0}"
VERSION="${VERSION#v}"
OUT="${OUT:-build/bin/Pause.exe}"

# Paquets de logique : testés nativement. L'interface Wails (internal/app) ne cible que Windows.
go test $(go list ./internal/... | grep -v '/internal/app$')
GOOS=windows go vet ./...
go run ./tools/winres "$VERSION"          # icône, manifeste, informations de version
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build \
  -tags production -trimpath \
  -ldflags "-s -w -H windowsgui -X main.Version=${VERSION}" \
  -o "$OUT" .
echo "$OUT (v${VERSION})"
