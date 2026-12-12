#!/usr/bin/env bash
set -euo pipefail

# Build a Debian/Ubuntu/Linux Mint .deb package for DeziroMenu (Native GTK 4.14+, zero WebKitGTK).
VERSION="${VERSION:-0.0.1}"
ARCH="${ARCH:-amd64}"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
DIST_DIR="${ROOT_DIR}/dist"
STAGE_DIR="${DIST_DIR}/deb-stage-${VERSION}-${ARCH}"
PKG_DIR="${STAGE_DIR}/deziromenu_${VERSION}_${ARCH}"

rm -rf "${STAGE_DIR}"
mkdir -p \
  "${PKG_DIR}/DEBIAN" \
  "${PKG_DIR}/usr/bin" \
  "${PKG_DIR}/usr/share/applications" \
  "${PKG_DIR}/usr/share/icons/hicolor/scalable/apps" \
  "${PKG_DIR}/usr/share/doc/deziromenu"

LDFLAGS="-s -w -X main.version=${VERSION}"

echo "[deziromenu] Building Linux (${ARCH}) binaries with -tags mygo_nowebview..."
GOOS=linux GOARCH="${ARCH}" go build -tags mygo_nowebview -ldflags "${LDFLAGS}" -o "${PKG_DIR}/usr/bin/deziromenu" "${ROOT_DIR}/cmd/deziromenu"
GOOS=linux GOARCH="${ARCH}" go build -ldflags "${LDFLAGS}" -o "${PKG_DIR}/usr/bin/deziromenud" "${ROOT_DIR}/cmd/deziromenud"
GOOS=linux GOARCH="${ARCH}" go build -ldflags "${LDFLAGS}" -o "${PKG_DIR}/usr/bin/deziromenuctl" "${ROOT_DIR}/cmd/deziromenuctl"
GOOS=linux GOARCH="${ARCH}" go build -ldflags "${LDFLAGS}" -o "${PKG_DIR}/usr/bin/deziromenu-extractor" "${ROOT_DIR}/cmd/deziromenu-extractor"

chmod 0755 \
  "${PKG_DIR}/usr/bin/deziromenu" \
  "${PKG_DIR}/usr/bin/deziromenud" \
  "${PKG_DIR}/usr/bin/deziromenuctl" \
  "${PKG_DIR}/usr/bin/deziromenu-extractor"

install -m 0644 "${ROOT_DIR}/packaging/linux/io.deziro.DeziroMenu.desktop" \
  "${PKG_DIR}/usr/share/applications/io.deziro.DeziroMenu.desktop"
install -m 0644 "${ROOT_DIR}/packaging/linux/io.deziro.DeziroMenu.svg" \
  "${PKG_DIR}/usr/share/icons/hicolor/scalable/apps/io.deziro.DeziroMenu.svg"
install -m 0644 "${ROOT_DIR}/packaging/README.md" \
  "${PKG_DIR}/usr/share/doc/deziromenu/README.md"
if [[ -f "${ROOT_DIR}/THIRD_PARTY_NOTICES.md" ]]; then
  install -m 0644 "${ROOT_DIR}/THIRD_PARTY_NOTICES.md" \
    "${PKG_DIR}/usr/share/doc/deziromenu/THIRD_PARTY_NOTICES.md"
fi

cat > "${PKG_DIR}/DEBIAN/control" <<EOF
Package: deziromenu
Version: ${VERSION}
Section: utils
Priority: optional
Architecture: ${ARCH}
Maintainer: DeziroMenu Maintainers <maintainers@deziro.io>
Depends: libc6, libgtk-4-1 (>= 4.14)
Recommends: libgtk4-layer-shell0, xdg-desktop-portal
Description: Native cross-platform application launcher and local search
 DeziroMenu is a native GTK4 application launcher and local filename/content
 search tool powered by a user-owned seekfs-derived engine. Built with MyGo
 Native UI (-tags mygo_nowebview) without WebKitGTK.
EOF

cat > "${PKG_DIR}/DEBIAN/postinst" <<'EOF'
#!/usr/bin/env bash
set -e
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database /usr/share/applications || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
fi
EOF
chmod 0755 "${PKG_DIR}/DEBIAN/postinst"

cat > "${PKG_DIR}/DEBIAN/postrm" <<'EOF'
#!/usr/bin/env bash
set -e
# Spec §14.3 / §17.2: Uninstall preserves user data under XDG config/state/cache
# and never deletes indexed user directories.
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database /usr/share/applications || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
fi
EOF
chmod 0755 "${PKG_DIR}/DEBIAN/postrm"

mkdir -p "${DIST_DIR}"
OUT_DEB="${DIST_DIR}/deziromenu_${VERSION}_${ARCH}.deb"
dpkg-deb --build --root-owner-group "${PKG_DIR}" "${OUT_DEB}"
echo "[deziromenu] Created ${OUT_DEB}"
