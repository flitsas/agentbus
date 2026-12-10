#!/bin/sh
# Instala agentbus en Linux o macOS y lo configura en todos los clientes de IA.
#
#   gh release download --repo flitsas/agentbus --pattern install.sh -O - | sh
#
# El repositorio es privado: hace falta el GitHub CLI (gh) con sesión iniciada
# en una cuenta con acceso a la organización (`gh auth login`).
#
# Variables opcionales: AGENTBUS_REPO (por defecto flitsas/agentbus),
#   AGENTBUS_BIN_DIR (por defecto ~/.local/bin), AGENTBUS_LIBRARY (dónde guardar
#   la biblioteca), AGENTBUS_DOWNLOAD_URL (mirror interno con los mismos archivos).
set -eu

REPO="${AGENTBUS_REPO:-flitsas/agentbus}"
BIN_DIR="${AGENTBUS_BIN_DIR:-$HOME/.local/bin}"

# El GitHub CLI de verdad: puede haber otro programa llamado "gh" antes en el PATH.
find_gh() {
  for g in "$(command -v gh 2>/dev/null || true)" /usr/bin/gh /usr/local/bin/gh /opt/homebrew/bin/gh /home/linuxbrew/.linuxbrew/bin/gh; do
    if [ -n "$g" ] && [ -x "$g" ] && "$g" --version 2>/dev/null | grep -q '^gh version'; then
      echo "$g"; return 0
    fi
  done
  return 1
}

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in linux|darwin) ;; *) echo "Sistema no soportado: $os (en Windows usa install.ps1)" >&2; exit 1 ;; esac
arch=$(uname -m)
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) echo "Arquitectura no soportada: $arch" >&2; exit 1 ;;
esac
asset="agentbus_${os}_${arch}"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

echo "Descargando $asset de $REPO..."
if [ -n "${AGENTBUS_DOWNLOAD_URL:-}" ]; then
  curl -fsSL "$AGENTBUS_DOWNLOAD_URL/$asset" -o "$tmp/$asset"
  curl -fsSL "$AGENTBUS_DOWNLOAD_URL/checksums.txt" -o "$tmp/checksums.txt"
elif GH=$(find_gh) && "$GH" auth status >/dev/null 2>&1; then
  "$GH" release download --repo "$REPO" --pattern "$asset" --pattern checksums.txt --dir "$tmp"
elif curl -fsSL "https://github.com/$REPO/releases/latest/download/checksums.txt" -o "$tmp/checksums.txt" 2>/dev/null; then
  curl -fsSL "https://github.com/$REPO/releases/latest/download/$asset" -o "$tmp/$asset"
else
  echo "No se pudo descargar de $REPO. El repositorio es privado: instala el GitHub CLI" >&2
  echo "(https://cli.github.com) y ejecuta \`gh auth login\` con una cuenta de la organización." >&2
  exit 1
fi

expected=$(awk -v f="$asset" '$2 == f { print $1 }' "$tmp/checksums.txt")
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum "$tmp/$asset" | awk '{ print $1 }')
else
  actual=$(shasum -a 256 "$tmp/$asset" | awk '{ print $1 }')
fi
if [ -z "$expected" ] || [ "$expected" != "$actual" ]; then
  echo "La suma SHA-256 no coincide: descarga corrupta o manipulada." >&2
  exit 1
fi

mkdir -p "$BIN_DIR"
cp "$tmp/$asset" "$BIN_DIR/agentbus.new"
chmod 755 "$BIN_DIR/agentbus.new"
mv -f "$BIN_DIR/agentbus.new" "$BIN_DIR/agentbus"
if [ "$os" = darwin ]; then
  xattr -d com.apple.quarantine "$BIN_DIR/agentbus" 2>/dev/null || true
fi
echo "Instalado en $BIN_DIR/agentbus"

case ":$PATH:" in
  *":$BIN_DIR:"*) ;;
  *) echo "Aviso: $BIN_DIR no está en tu PATH. Añádelo en tu ~/.bashrc o ~/.zshrc: export PATH=\"$BIN_DIR:\$PATH\"" ;;
esac

if [ -n "${AGENTBUS_LIBRARY:-}" ]; then
  "$BIN_DIR/agentbus" install --library "$AGENTBUS_LIBRARY"
else
  "$BIN_DIR/agentbus" install
fi
