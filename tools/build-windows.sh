#!/usr/bin/env bash
# tools/build-windows.sh
#
# Construcción reproducible de SAFIPUV para Windows (amd64).
#
# Secuencia:
#   1. go vet ./...
#   2. go test ./...   (debe pasar todo)
#   3. gofmt -l .      (debe estar vacío)
#   4. Versión: git describe --tags --always --dirty (fallback "dev")
#   5. Recursos de Windows con go-winres (invocado con @latest, NO se agrega a go.mod)
#   6. Compilación: CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath
#   7. ZIP: dist/safipuv-NNN.zip (safipuv.exe + LEEME.txt)
#   8. SHA256SUMS.txt
#   9. Reproducibilidad: dos compilaciones, mismo hash
#
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

echo "============================================================"
echo "  SAFIPUV - Construcción para Windows (amd64)"
echo "============================================================"
echo ""

echo "=== 1. go vet ./... ==="
go vet ./...
echo "OK: go vet"
echo ""

echo "=== 2. go test ./... ==="
go test ./...
echo "OK: go test"
echo ""

echo "=== 3. gofmt check ==="
FMT_OUTPUT="$(gofmt -l .)"
if [ -n "$FMT_OUTPUT" ]; then
    echo "ERROR: gofmt encontró problemas de formato en:" >&2
    echo "$FMT_OUTPUT" >&2
    exit 1
fi
echo "OK: gofmt (sin archivos con problemas)"
echo ""

echo "=== 4. Número de compilación ==="
# Cada entrega lleva un número consecutivo (safipuv-001, safipuv-002…). Se guarda en
# build-resources/BUILD_NUMBER y se incrementa en cada construcción; NO_BUMP=1 repite el actual.
LAST="$(tr -d '[:space:]' < build-resources/BUILD_NUMBER)"
if [ "${NO_BUMP:-0}" = "1" ]; then
    NUM=$((10#$LAST))
else
    NUM=$((10#$LAST + 1))
fi
BUILD_ID="$(printf 'safipuv-%03d' "$NUM")"
printf '%03d\n' "$NUM" > build-resources/BUILD_NUMBER
VERSION="$BUILD_ID"
echo "Compilación: $BUILD_ID (commit $(git rev-parse --short HEAD 2>/dev/null || echo ?))"

# Commit timestamp para compilaciones reproducibles (SOURCE_DATE_EPOCH)
COMMIT_DATE="$(git log -1 --format=%ct 2>/dev/null || echo "0")"
export SOURCE_DATE_EPOCH="$COMMIT_DATE"
echo "SOURCE_DATE_EPOCH: $SOURCE_DATE_EPOCH"

# Versión en formato X.Y.Z.W para el recurso de Windows (RT_VERSION)
WIN_VERSION="0.0.$NUM.0"
echo "Versión para recurso de Windows: $WIN_VERSION"
rm -f dist/*.zip dist/SHA256SUMS.txt dist/SHA256SUMS.txt.sig
echo ""

echo "=== 5. Generar recursos de Windows (go-winres) ==="
# go-winres se invoca con @latest: se descarga en un módulo temporal,
# NO se agrega a go.mod ni a go.sum como dependencia de ejecución.
go run github.com/tc-hib/go-winres@latest make \
    --in tools/winres.json \
    --out tools/rsrc \
    --arch amd64 \
    --product-version "$WIN_VERSION" \
    --file-version "$WIN_VERSION"
echo "OK: recursos de Windows generados"
echo ""

echo "=== 6. Copiar .syso al paquete principal ==="
cp tools/rsrc_windows_amd64.syso cmd/safipuv-offline/rsrc_windows_amd64.syso
echo "OK: rsrc_windows_amd64.syso copiado a cmd/safipuv-offline/"
echo ""

echo "=== 7. Compilar para Windows ==="
mkdir -p dist
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
    -ldflags "-s -w -H=windowsgui -X main.version=$VERSION" \
    -o dist/safipuv.exe ./cmd/safipuv-offline
echo "OK: dist/safipuv.exe compilado"
echo ""

echo "=== 8. Segunda compilación para prueba de reproducibilidad ==="
TMP_BUILD="$(mktemp -d)"
trap 'rm -rf "$TMP_BUILD"' EXIT
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
    -ldflags "-s -w -H=windowsgui -X main.version=$VERSION" \
    -o "$TMP_BUILD/safipuv.exe" ./cmd/safipuv-offline
echo "OK: segunda compilación en $TMP_BUILD"
echo ""

HASH1="$(sha256sum dist/safipuv.exe | awk '{print $1}')"
HASH2="$(sha256sum "$TMP_BUILD/safipuv.exe" | awk '{print $1}')"

echo "Hash compilación 1: $HASH1"
echo "Hash compilación 2: $HASH2"
echo ""

if [ "$HASH1" = "$HASH2" ]; then
    echo "RESULTADO: REPRODUCIBLE — ambos hashes coinciden."
else
    echo "ERROR: los hashes NO coinciden. La compilación no es reproducible." >&2
    exit 1
fi
echo ""

echo "=== 9. Limpiar .syso temporal del paquete principal ==="
rm -f cmd/safipuv-offline/rsrc_windows_amd64.syso
echo "OK: .syso eliminado de cmd/safipuv-offline/ (no se confirma en el repositorio)"
echo ""

echo "=== 10. Crear ZIP ==="
ZIP_NAME="$BUILD_ID.zip"
# Marcar timestamps fijos para que el ZIP sea reproducible
# macOS (BSD touch) usa -t con formato [[CC]YY]MMDDhhmm[.SS]
TOUCH_TIME="$(date -r "$SOURCE_DATE_EPOCH" +%Y%m%d%H%M.%S 2>/dev/null || date -u +%Y%m%d%H%M.%S)"
cp build-resources/LEEME.txt dist/LEEME.txt
touch -t "$TOUCH_TIME" dist/safipuv.exe dist/LEEME.txt
(cd dist && zip -X "$ZIP_NAME" safipuv.exe LEEME.txt)
echo "OK: dist/$ZIP_NAME creado"
echo ""

echo "=== 11. Crear SHA256SUMS.txt ==="
(cd dist && sha256sum safipuv.exe "$ZIP_NAME" > SHA256SUMS.txt)
echo "OK: dist/SHA256SUMS.txt creado"
cat dist/SHA256SUMS.txt
echo ""

echo "============================================================"
echo "  Construcción completada."
echo "  Ejecutable: dist/safipuv.exe"
echo "  ZIP:        dist/$ZIP_NAME"
echo "  Checksums:  dist/SHA256SUMS.txt"
echo "============================================================"
