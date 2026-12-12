# DeziroMenu v0.1.0 User Guide & Multi-Arch Installers

DeziroMenu is a cross-platform native **macOS-style Application Launchpad** and **Card-List Local Search** tool built with **MyGo Native UI** (`-tags mygo_nowebview`, zero WebView2/WebKitGTK), **deziro-ui Native** compiled material themes (FlatWhite 平白, Liquid Glass 液态玻璃, Mica 云母, Acrylic 亚克力), and a compact binary zero-copy **seekfs-derived** engine.

## Installation (Installers Only — No Portable Release)

### Windows 11 (`amd64` & `arm64`)
- Run the per-user installer:
  - `DeziroMenu-0.1.0-windows-amd64-setup.exe`
  - `DeziroMenu-0.1.0-windows-arm64-setup.exe`
- Installs per-user under `%LOCALAPPDATA%\Programs\DeziroMenu` (no administrator UAC required) with Start Menu shortcuts for **DeziroMenu (Search)** and **DeziroMenu Launchpad**, plus matching `deziromenu.exe`, `deziromenud.exe`, `deziromenuctl.exe`, `deziromenu-extractor.exe`, and optional `deziromenu-ntfs-helper.exe`.
- Uninstalling removes binaries, shortcuts, and autostart entries ONLY; `%LOCALAPPDATA%\DeziroMenu` user data is preserved and indexed user files are never touched.

### Linux (`amd64` / `x86_64` & `arm64` / `aarch64`)
- **Runtime requirement**: GTK 4.14+ (`libgtk-4-1` / `gtk4`). Zero WebKitGTK required. Optional Wayland panel support via `libgtk4-layer-shell.so.0`.
- **Debian / Ubuntu / Linux Mint (`.deb`)**:
  ```bash
  sudo apt install ./deziromenu_0.1.0_amd64.deb   # or _arm64.deb
  ```
- **Fedora / RHEL / openSUSE (`.rpm`)**:
  ```bash
  sudo dnf install ./deziromenu-0.1.0-1.x86_64.rpm   # or .aarch64.rpm
  ```
- **Arch Linux (AUR)**:
  Build from `packaging/linux/aur/PKGBUILD` (`makepkg -si`), supporting both `x86_64` and `aarch64`.

## Separated Surfaces & Default Gesture Hotkeys

| Surface | Default Hotkey | CLI Flag | Experience |
| --- | --- | --- | --- |
| **Card-List Search (搜索)** | **Double-Tap `Ctrl`** (350 ms) | `deziromenu --search` | Floating Spotlight/Deziro card-list search across All (Apps + Filenames), Apps, Files, and Content |
| **Launchpad (启动台)** | **Double-Tap `Alt`** (350 ms) | `deziromenu --launchpad` | macOS / tablet-desktop style paged app grid with large icons, category filter, and page dots |

Both hotkeys are fully customizable in Settings to **Double-Tap (双击)**, **Long-Press (长按)**, or standard **Combo (组合键)** with configurable threshold (ms). Normal shortcuts like `Ctrl+C` / `Ctrl+V` / `Ctrl+Tab` never falsely trigger Double-Tap or Long-Press.

## Themes, Materials, Languages & Auto-Update

- **4 `deziro-ui` Materials**: **FlatWhite (平白)**, **Liquid Glass (液态玻璃)**, **Mica (云母)**, **Acrylic (亚克力)**.
- **Color Schemes**: Follow System / Light / Dark across all 4 materials.
- **Languages (i18n)**: Simplified Chinese (`zh-CN`), English (`en`), Esperanto (`eo`).
- **Auto-Update**: Checks GitHub Releases (`qiyuanhuakai/deziromenu`), verifies `SHA256SUMS.txt` before launching the platform installer, and checkpoints/stops the GUI-owned engine cleanly before upgrading.

## Known Limitations (v0.1.0)

1. **Ordinary Directory Scan vs Optional Windows NTFS Helper (IDX-005)**: Ordinary directory scan runs with current user privileges; optional Windows `deziromenu-ntfs-helper.exe` provides metadata-only MFT/USN acceleration on NTFS volumes and automatically falls back when unavailable or unprivileged.
2. **Wayland Global Gesture Hooks**: On Wayland desktops where raw global modifier tap/hold hooks are blocked by compositor security, DeziroMenu reports capability status cleanly and provides copyable desktop shortcut commands (`deziromenu --search`, `deziromenu --launchpad`).
3. **ARM64 Hardware Verification**: `windows/arm64` and `linux/arm64` installers are cross-compiled and verified for build/package integrity; physical ARM64 desktop runtime remains marked experimental until hardware-tested.
4. **Content Formats**: P0 supports plain text/code, HTML, PDF (text layer only, no OCR), and OOXML (`docx`/`xlsx`/`pptx`/`docm`/`xlsm`/`pptm`).
