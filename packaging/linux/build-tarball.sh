#!/usr/bin/env bash
set -euo pipefail

# Build a Linux release .tar.gz with matching binaries, desktop entry, and user install helpers.
VERSION="${VERSION:-0.0.1}"
ARCH="${ARCH:-amd64}"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
DIST_DIR="${ROOT_DIR}/dist"
BUNDLE_NAME="deziromenu-${VERSION}-linux-${ARCH}"
STAGE_DIR="${DIST_DIR}/${BUNDLE_NAME}"

rm -rf "${STAGE_DIR}"
mkdir -p "${STAGE_DIR}/bin" "${STAGE_DIR}/share/applications" "${STAGE_DIR}/share/icons/hicolor/scalable/apps"

LDFLAGS="-s -w -X main.version=${VERSION}"

echo "[deziromenu] Building Linux (${ARCH}) tarball binaries with -tags mygo_nowebview..."
GOOS=linux GOARCH="${ARCH}" go build -tags mygo_nowebview -ldflags "${LDFLAGS}" -o "${STAGE_DIR}/bin/deziromenu" "${ROOT_DIR}/cmd/deziromenu"
GOOS=linux GOARCH="${ARCH}" go build -ldflags "${LDFLAGS}" -o "${STAGE_DIR}/bin/deziromenud" "${ROOT_DIR}/cmd/deziromenud"
GOOS=linux GOARCH="${ARCH}" go build -ldflags "${LDFLAGS}" -o "${STAGE_DIR}/bin/deziromenuctl" "${ROOT_DIR}/cmd/deziromenuctl"
GOOS=linux GOARCH="${ARCH}" go build -ldflags "${LDFLAGS}" -o "${STAGE_DIR}/bin/deziromenu-extractor" "${ROOT_DIR}/cmd/deziromenu-extractor"

chmod 0755 "${STAGE_DIR}/bin/"*
cp "${ROOT_DIR}/packaging/linux/io.deziro.DeziroMenu.desktop" "${STAGE_DIR}/share/applications/"
cp "${ROOT_DIR}/packaging/linux/io.deziro.DeziroMenu.svg" "${STAGE_DIR}/share/icons/hicolor/scalable/apps/"
cp "${ROOT_DIR}/packaging/README.md" "${STAGE_DIR}/README.md"
if [[ -f "${ROOT_DIR}/THIRD_PARTY_NOTICES.md" ]]; then
  cp "${ROOT_DIR}/THIRD_PARTY_NOTICES.md" "${STAGE_DIR}/THIRD_PARTY_NOTICES.md"
fi

cat > "${STAGE_DIR}/install-user.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PREFIX="${HOME}/.local"

mkdir -p "${PREFIX}/bin" "${PREFIX}/share/applications" "${PREFIX}/share/icons/hicolor/scalable/apps"
install -m 0755 "${SCRIPT_DIR}/bin/deziromenu" "${PREFIX}/bin/deziromenu"
install -m 0755 "${SCRIPT_DIR}/bin/deziromenud" "${PREFIX}/bin/deziromenud"
install -m 0755 "${SCRIPT_DIR}/bin/deziromenuctl" "${PREFIX}/bin/deziromenuctl"
install -m 0755 "${SCRIPT_DIR}/bin/deziromenu-extractor" "${PREFIX}/bin/deziromenu-extractor"

sed "s|^Exec=deziromenu |Exec=${PREFIX}/bin/deziromenu |g" \
  "${SCRIPT_DIR}/share/applications/io.deziro.DeziroMenu.desktop" \
  > "${PREFIX}/share/applications/io.deziro.DeziroMenu.desktop"
install -m 0644 "${SCRIPT_DIR}/share/icons/hicolor/scalable/apps/io.deziro.DeziroMenu.svg" \
  "${PREFIX}/share/icons/hicolor/scalable/apps/io.deziro.DeziroMenu.svg"

if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database "${PREFIX}/share/applications" || true
fi
echo "Installed DeziroMenu into ${PREFIX}. Ensure ${PREFIX}/bin is on your PATH."
echo "Runtime requirements: GTK 4.14+ (libgtk-4-1). Optional Wayland panel: libgtk4-layer-shell.so.0."
EOF
chmod 0755 "${STAGE_DIR}/install-user.sh"

cat > "${STAGE_DIR}/uninstall-user.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
PREFIX="${HOME}/.local"
PURGE_DATA=0
if [[ "${1:-}" == "--purge-data" ]]; then
  PURGE_DATA=1
fi

rm -f \
  "${PREFIX}/bin/deziromenu" \
  "${PREFIX}/bin/deziromenud" \
  "${PREFIX}/bin/deziromenuctl" \
  "${PREFIX}/bin/deziromenu-extractor" \
  "${PREFIX}/share/applications/io.deziro.DeziroMenu.desktop" \
  "${PREFIX}/share/icons/hicolor/scalable/apps/io.deziro.DeziroMenu.svg" \
  "${XDG_CONFIG_HOME:-${HOME}/.config}/autostart/io.deziro.DeziroMenu.desktop"

if [[ "${PURGE_DATA}" -eq 1 ]]; then
  # Only removes DeziroMenu's own config/state/cache; NEVER touches indexed user directories.
  rm -rf \
    "${XDG_CONFIG_HOME:-${HOME}/.config}/deziro-menu" \
    "${XDG_STATE_HOME:-${HOME}/.local/state}/deziro-menu" \
    "${XDG_CACHE_HOME:-${HOME}/.cache}/deziro-menu"
  echo "Removed DeziroMenu binaries and application data."
else
  echo "Removed DeziroMenu binaries. User config/state/cache preserved (pass --purge-data to remove)."
fi
EOF
chmod 0755 "${STAGE_DIR}/uninstall-user.sh"

mkdir -p "${DIST_DIR}"
OUT_TAR="${DIST_DIR}/${BUNDLE_NAME}.tar.gz"
tar -C "${DIST_DIR}" -czf "${OUT_TAR}" "${BUNDLE_NAME}"
echo "[deziromenu] Created ${OUT_TAR}"
