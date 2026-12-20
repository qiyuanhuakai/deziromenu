#!/usr/bin/env bash
# Non-root half of linux-packages.sh. makepkg checks the actual tag tarball
# with the checksum from the published recipe. No dependency downloads.
set -euo pipefail
[[ $EUID == 1050 && -f /.dockerenv && ${DEZIROMENU_DISTRIBUTION_TEST:-} == 1 ]] || exit 2
version=${CUR/-/\~}
archver=$(sed -E 's/-([a-z]+)\./\1/' <<<"$CUR")
work=$(mktemp -d)
cd "$work"
cp /new/PKGBUILD .
cp "${SOURCE_ARCHIVE:-/workspace/.scratch/deziromenu-$CUR.tar.gz}" "deziromenu-$CUR.tar.gz"
for file in LICENSE THIRD_PARTY_NOTICES.md; do
  tar -xOf "deziromenu-$CUR.tar.gz" "deziromenu-$CUR/$file" >"$file"
done
pacman -Dk
makepkg --printsrcinfo >actual
diff -u /new/default.SRCINFO actual
makepkg --verifysource --nodeps --noconfirm
tar -xOf "deziromenu-$CUR.tar.gz" "deziromenu-$CUR/packaging/guides.list" >guides
check_tree() {
  local root=$1 arch=$2 type=$3
  local docs="$root/usr/share/doc/deziromenu" license="$root/usr/share/doc/deziromenu"
  if [[ $type == arch ]]; then license="$root/usr/share/licenses/deziromenu"; fi
  cmp "$work/LICENSE" "$license/LICENSE"
  cmp "$work/THIRD_PARTY_NOTICES.md" "$license/THIRD_PARTY_NOTICES.md"
  test -s "$docs/README.md"
  test -s "$root/usr/share/applications/io.deziro.DeziroMenu.desktop"
  test -s "$root/usr/lib/systemd/user/deziromenud.service"
  while IFS= read -r file; do test -s "$docs/docs/$file" || { echo "missing $file";exit 1; }; done <guides
  for app in deziromenu deziromenud deziromenuctl deziromenu-worker deziromenu-extractor; do
    bin="$root/usr/bin/$app"
    test -x "$bin"
    readelf -h "$bin" >header
    if [[ $arch == amd64 ]]; then grep -Fq 'X86-64' header; else grep -Fq AArch64 header; fi
    go version -m "$bin" >buildinfo
    grep -Fq "GOARCH=$arch" buildinfo
    if grep -Eiq 'webkit|webview2' buildinfo; then echo "WebView in $bin"; exit 1; fi
    case "$app" in
      deziromenu) grep -Fq mygo_nowebview buildinfo;;
      deziromenu-worker) grep -Fq moeluanojit buildinfo;;
      deziromenuctl|deziromenud)
        if grep -Fq github.com/egoist/mygo buildinfo; then echo "GUI linked into $app"; exit 1; fi;;
    esac
  done
  if [[ $arch == amd64 ]]; then
    "$root/usr/bin/deziromenuctl" --json version | python3 -c 'import sys,json; assert json.load(sys.stdin)["app_version"]==sys.argv[1]' "$CUR"
    "$root/usr/bin/deziromenud" --version | grep -F "$CUR"
    "$root/usr/bin/deziromenu" --version | grep -F "$CUR"
    "$root/usr/bin/deziromenuctl" --json plugins validate "$docs/docs/plugin-sdk/examples/greetings" | grep -F example.greetings
    "$root/usr/bin/deziromenuctl" --json plugins validate "$docs/docs/plugin-sdk/examples/calculator" | grep -F example.calculator
  fi
  echo "$type $arch $CUR metadata, binaries, workers, licenses and guides OK"
}
for arch in amd64 arm64; do
  platform=x86_64
  [[ $arch == amd64 ]] || platform=aarch64
  deb=/new/deziromenu_${CUR}_$arch.deb
  rpm=/new/deziromenu-$CUR-1.$platform.rpm
  [[ $(dpkg-deb -f "$deb" Package) == deziromenu && $(dpkg-deb -f "$deb" Version) == "$version" && $(dpkg-deb -f "$deb" Architecture) == "$arch" ]]
  dpkg-deb -f "$deb" Depends | grep -F 'libgtk-4-1 (>= 4.14)'
  [[ $(rpm -qp --qf '%{NAME} %{VERSION} %{RELEASE} %{ARCH}' "$rpm") == "deziromenu $version 1 $platform" ]]
  rpm -qpR "$rpm" | grep -F 'gtk4 >= 4.14'
  dpkg-deb -x "$deb" "deb-$arch"
  check_tree "$work/deb-$arch" "$arch" deb
  mkdir "rpm-$arch"
  bsdtar -xf "$rpm" -C "rpm-$arch"
  check_tree "$work/rpm-$arch" "$arch" rpm
done
makepkg --nodeps --noconfirm
mkdir db arch
pkg=("$work"/*.pkg.tar.*)
[[ ${#pkg[@]} == 1 ]]
[[ $(pacman --dbpath "$work/db" -Qp "${pkg[0]}") == "deziromenu $archver-1" ]]
bsdtar -xf "${pkg[0]}" -C arch
grep -Fx 'arch = x86_64' arch/.PKGINFO
grep -Fx 'depend = gtk4' arch/.PKGINFO
check_tree "$work/arch" amd64 arch
