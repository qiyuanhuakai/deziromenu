#!/usr/bin/env bash
set -euo pipefail

# Build Fedora/RHEL/openSUSE .rpm package for DeziroMenu (amd64 -> x86_64, arm64 -> aarch64).
GOARCH_TARGET="${ARCH:-amd64}"
case "${GOARCH_TARGET}" in
  amd64|x86_64)
    GOARCH_TARGET="amd64"
    RPM_ARCH="x86_64"
    ;;
  arm64|aarch64)
    GOARCH_TARGET="arm64"
    RPM_ARCH="aarch64"
    ;;
  *)
    echo "Unsupported ARCH: ${GOARCH_TARGET}" >&2
    exit 1
    ;;
esac

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT_DIR"
VERSION="$(go run ./scripts/version.go -check "${VERSION:-}")"
PKG_VERSION="$(go run ./scripts/version.go -format linux)"
DIST_DIR="${ROOT_DIR}/dist"
RPMBUILD_TOP="${DIST_DIR}/rpmbuild-${VERSION}-${RPM_ARCH}"

rm -rf "${RPMBUILD_TOP}"
mkdir -p "${RPMBUILD_TOP}"/{BUILD,RPMS,SOURCES,SPECS,SRPMS}

LDFLAGS="-s -w -X main.version=${VERSION}"
echo "[deziromenu] Building Linux (${GOARCH_TARGET} / ${RPM_ARCH}) binaries for RPM..."
CGO_ENABLED=0 GOOS=linux GOARCH="${GOARCH_TARGET}" go build -tags mygo_nowebview -trimpath -ldflags "${LDFLAGS}" -o "${RPMBUILD_TOP}/SOURCES/deziromenu" "${ROOT_DIR}/cmd/deziromenu"
CGO_ENABLED=0 GOOS=linux GOARCH="${GOARCH_TARGET}" go build -trimpath -ldflags "${LDFLAGS}" -o "${RPMBUILD_TOP}/SOURCES/deziromenud" "${ROOT_DIR}/cmd/deziromenud"
CGO_ENABLED=0 GOOS=linux GOARCH="${GOARCH_TARGET}" go build -trimpath -ldflags "${LDFLAGS}" -o "${RPMBUILD_TOP}/SOURCES/deziromenuctl" "${ROOT_DIR}/cmd/deziromenuctl"
CGO_ENABLED=0 GOOS=linux GOARCH="${GOARCH_TARGET}" go build -tags moeluanojit -trimpath -ldflags "${LDFLAGS}" -o "${RPMBUILD_TOP}/SOURCES/deziromenu-worker" "${ROOT_DIR}/cmd/deziromenu-worker"
CGO_ENABLED=0 GOOS=linux GOARCH="${GOARCH_TARGET}" go build -trimpath -ldflags "${LDFLAGS}" -o "${RPMBUILD_TOP}/SOURCES/deziromenu-extractor" "${ROOT_DIR}/cmd/deziromenu-extractor"

cp "${ROOT_DIR}/packaging/linux/io.deziro.DeziroMenu.desktop" "${RPMBUILD_TOP}/SOURCES/"
cp "${ROOT_DIR}/packaging/linux/io.deziro.DeziroMenu.svg" "${RPMBUILD_TOP}/SOURCES/"
cp "${ROOT_DIR}/packaging/linux/deziromenud.service" "${RPMBUILD_TOP}/SOURCES/"
go run ./scripts/stage_guides.go "${RPMBUILD_TOP}/SOURCES"
cp "${ROOT_DIR}/packaging/README.md" "${RPMBUILD_TOP}/SOURCES/"
for sz in 64 128 256 512; do
  cp "${ROOT_DIR}/packaging/icons/hicolor/${sz}x${sz}.png" "${RPMBUILD_TOP}/SOURCES/"
done
[[ -f "${ROOT_DIR}/LICENSE" ]] && cp "${ROOT_DIR}/LICENSE" "${RPMBUILD_TOP}/SOURCES/"
[[ -f "${ROOT_DIR}/THIRD_PARTY_NOTICES.md" ]] && cp "${ROOT_DIR}/THIRD_PARTY_NOTICES.md" "${RPMBUILD_TOP}/SOURCES/"
cp "${ROOT_DIR}/packaging/linux/deziromenu.spec" "${RPMBUILD_TOP}/SPECS/"

rpmbuild -bb \
  --target "${RPM_ARCH}" \
  --define "_topdir ${RPMBUILD_TOP}" \
  --define "_version ${PKG_VERSION}" \
  --define "dist %{nil}" \
  --define "__strip /bin/true" \
  --define "debug_package %{nil}" \
  "${RPMBUILD_TOP}/SPECS/deziromenu.spec"

mkdir -p "${DIST_DIR}"
BUILT_RPM="$(find "${RPMBUILD_TOP}/RPMS" -name '*.rpm' | head -n 1)"
OUT_RPM="${DIST_DIR}/deziromenu-${VERSION}-1.${RPM_ARCH}.rpm"
cp "${BUILT_RPM}" "${OUT_RPM}"
echo "[deziromenu] Created ${OUT_RPM}"
