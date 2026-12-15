Name:           deziromenu
Version:        %{_version}
Release:        1%{?dist}
Summary:        Native cross-platform application launchpad and local search
License:        MIT
URL:            https://github.com/qiyuanhuakai/deziromenu
Requires:       glibc, gtk4 >= 4.14, libXi, libX11
Recommends:     gtk4-layer-shell, xdg-desktop-portal

%description
DeziroMenu is a native GTK4 application launchpad and local filename/content
search tool using a local Linux index and inotify. Built with MyGo
Native UI (-tags mygo_nowebview) and deziro-ui themes without WebKitGTK.

%install
mkdir -p %{buildroot}/usr/bin
mkdir -p %{buildroot}/usr/share/applications
mkdir -p %{buildroot}/usr/share/icons/hicolor/scalable/apps
mkdir -p %{buildroot}/usr/share/icons/hicolor/64x64/apps
mkdir -p %{buildroot}/usr/share/icons/hicolor/128x128/apps
mkdir -p %{buildroot}/usr/share/icons/hicolor/256x256/apps
mkdir -p %{buildroot}/usr/share/icons/hicolor/512x512/apps
mkdir -p %{buildroot}/usr/lib/systemd/user
mkdir -p %{buildroot}/usr/share/doc/deziromenu

install -m 0755 %{_sourcedir}/deziromenu %{buildroot}/usr/bin/deziromenu
install -m 0755 %{_sourcedir}/deziromenud %{buildroot}/usr/bin/deziromenud
install -m 0755 %{_sourcedir}/deziromenuctl %{buildroot}/usr/bin/deziromenuctl
install -m 0755 %{_sourcedir}/deziromenu-worker %{buildroot}/usr/bin/deziromenu-worker
install -m 0755 %{_sourcedir}/deziromenu-extractor %{buildroot}/usr/bin/deziromenu-extractor
install -m 0644 %{_sourcedir}/io.deziro.DeziroMenu.desktop %{buildroot}/usr/share/applications/io.deziro.DeziroMenu.desktop
install -m 0644 %{_sourcedir}/io.deziro.DeziroMenu.svg %{buildroot}/usr/share/icons/hicolor/scalable/apps/io.deziro.DeziroMenu.svg
install -m 0644 %{_sourcedir}/64x64.png %{buildroot}/usr/share/icons/hicolor/64x64/apps/io.deziro.DeziroMenu.png
install -m 0644 %{_sourcedir}/128x128.png %{buildroot}/usr/share/icons/hicolor/128x128/apps/io.deziro.DeziroMenu.png
install -m 0644 %{_sourcedir}/256x256.png %{buildroot}/usr/share/icons/hicolor/256x256/apps/io.deziro.DeziroMenu.png
install -m 0644 %{_sourcedir}/512x512.png %{buildroot}/usr/share/icons/hicolor/512x512/apps/io.deziro.DeziroMenu.png
install -m 0644 %{_sourcedir}/deziromenud.service %{buildroot}/usr/lib/systemd/user/deziromenud.service
cp -r %{_sourcedir}/docs %{buildroot}/usr/share/doc/deziromenu/
install -m 0644 %{_sourcedir}/README.md %{buildroot}/usr/share/doc/deziromenu/README.md
if [ -f "%{_sourcedir}/LICENSE" ]; then
  install -m 0644 %{_sourcedir}/LICENSE %{buildroot}/usr/share/doc/deziromenu/LICENSE
fi
if [ -f "%{_sourcedir}/THIRD_PARTY_NOTICES.md" ]; then
  install -m 0644 %{_sourcedir}/THIRD_PARTY_NOTICES.md %{buildroot}/usr/share/doc/deziromenu/THIRD_PARTY_NOTICES.md
fi

%files
/usr/bin/deziromenu
/usr/bin/deziromenud
/usr/bin/deziromenuctl
/usr/bin/deziromenu-worker
/usr/bin/deziromenu-extractor
/usr/share/applications/io.deziro.DeziroMenu.desktop
/usr/share/icons/hicolor/scalable/apps/io.deziro.DeziroMenu.svg
/usr/share/icons/hicolor/64x64/apps/io.deziro.DeziroMenu.png
/usr/share/icons/hicolor/128x128/apps/io.deziro.DeziroMenu.png
/usr/share/icons/hicolor/256x256/apps/io.deziro.DeziroMenu.png
/usr/share/icons/hicolor/512x512/apps/io.deziro.DeziroMenu.png
/usr/lib/systemd/user/deziromenud.service
/usr/share/doc/deziromenu/*

%post
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database /usr/share/applications || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
fi

%postun
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database /usr/share/applications || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
fi
