#!/usr/bin/env bash
# tools/release.sh
#
# Publica en GitHub la compilación que dejó `make windows`: firma las huellas con la llave privada del dueño,
# comprueba la firma contra la llave pública que lleva el programa, sube los cambios y crea la Release.
# Los programas instalados la encontrarán desde «Actualizaciones».
#
#   make windows      # compila (sube el número de compilación)
#   make release      # firma y publica;  NOTAS="texto de las novedades" make release
#
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

fail() { echo "ERROR: $*" >&2; exit 1; }

command -v gh >/dev/null || fail "falta la herramienta gh (GitHub CLI)"
gh auth status >/dev/null 2>&1 || fail "gh no tiene sesión iniciada: ejecute gh auth login"

KEY="${SAFIPUV_SIGNING_KEY:-$HOME/.safipuv-signing/release.key}"
[ -f "$KEY" ] || fail "no está la llave de firma en $KEY (se crea una sola vez con: go run ./tools/release keygen)"

BRANCH="$(git rev-parse --abbrev-ref HEAD)"
[ "$BRANCH" = "main" ] || fail "se publica desde la rama main (está en $BRANCH)"

NUM="$(tr -d '[:space:]' < build-resources/BUILD_NUMBER)"
TAG="safipuv-$NUM"
ZIP="dist/$TAG.zip"
[ -f "$ZIP" ] && [ -f dist/SHA256SUMS.txt ] || fail "no está $ZIP: ejecute primero make windows"
grep -q " $TAG.zip\$" dist/SHA256SUMS.txt || fail "SHA256SUMS.txt no corresponde a $TAG"

# Lo único que puede estar sin guardar es el número de compilación que subió make windows.
DIRTY="$(git status --porcelain --untracked-files=no)"
if [ -n "$DIRTY" ]; then
    [ "$DIRTY" = " M build-resources/BUILD_NUMBER" ] || fail "hay cambios sin guardar; confírmelos antes de publicar:
$DIRTY"
    git add build-resources/BUILD_NUMBER
    git commit -q -m "chore: compilación $TAG"
fi

if gh release view "$TAG" >/dev/null 2>&1; then
    fail "la Release $TAG ya existe en GitHub"
fi

echo "=== Firmar las huellas ==="
go run ./tools/release sign -key "$KEY" -in dist/SHA256SUMS.txt -out dist/SHA256SUMS.txt.sig
go run ./tools/release verify -in dist/SHA256SUMS.txt -sig dist/SHA256SUMS.txt.sig

echo "=== Subir el código (rama main) ==="
git push origin main

echo "=== Crear la Release $TAG ==="
gh release create "$TAG" "$ZIP" dist/SHA256SUMS.txt dist/SHA256SUMS.txt.sig \
    --target main --title "$TAG" --notes "${NOTAS:-Compilación $TAG}" --latest

echo "Publicada: https://github.com/pascaniodeb/safipuv-offline/releases/tag/$TAG"
