# DeziroMenu User Guide & Packaging Reference

DeziroMenu is a cross-platform native application launcher and local file/content search tool built with **MyGo Native UI** (`-tags mygo_nowebview`, zero WebView2/WebKitGTK), **deziro-ui Native**, and a user-owned **seekfs-derived** indexing engine.

## Binaries (Always Keep Versions Matched)

| Binary | Role |
| --- | --- |
| `deziromenu` | Native GUI launcher (`--show`, `--toggle`, `--query <text>`, `--portable`) |
| `deziromenud` | User-level background/foreground indexing engine (`serve --foreground`) |
| `deziromenuctl` | Headless CLI for file/content search, source/index management, and diagnostics |
| `deziromenu-extractor` | Isolated, killable worker process for PDF/OOXML content extraction |
| `deziromenu-ntfs-helper` | Optional Windows NTFS metadata/USN journal helper (metadata-only, caller-token authorized) |

## Installation

### Windows 11 (x64)
- **User Installer**: Run `packaging/windows/build-installer.ps1` to produce a per-user installer (no administrator elevation required). Installs under `%LOCALAPPDATA%\Programs\DeziroMenu`. User data is stored in `%LOCALAPPDATA%\DeziroMenu` and preserved by default on uninstall.
- **Portable ZIP**: Run `packaging/windows/build-portable.ps1` to build a portable archive. Launch with `deziromenu.exe --portable --show` so all writable data stays under `.\data\`. Avoid placing portable index storage on UNC/SMB network shares.

### Linux (x64: Cinnamon/X11, GNOME/Wayland, KDE/Wayland)
- **Runtime requirement**: GTK 4.14+ (`libgtk-4-1 >= 4.14`). No WebKitGTK is required.
- **Optional Wayland panel support**: `libgtk4-layer-shell.so.0` (automatically degrades to a standard activatable window when unavailable, such as on GNOME).
- **Debian/Ubuntu/Mint `.deb`**: Run `packaging/linux/build-deb.sh`. Installs binaries into `/usr/bin/` and `io.deziro.DeziroMenu.desktop` into `/usr/share/applications/`.
- **Tarball `.tar.gz`**: Run `packaging/linux/build-tarball.sh`, extract, and run `./install-user.sh` to install into `~/.local/`.
- **Data directories**:
  - Config: `$XDG_CONFIG_HOME/deziro-menu` (`~/.config/deziro-menu`)
  - State/History/Overrides: `$XDG_STATE_HOME/deziro-menu` (`~/.local/state/deziro-menu`)
  - Rebuildable Index & Icon Cache: `$XDG_CACHE_HOME/deziro-menu` (`~/.cache/deziro-menu`)
  - IPC Socket: `$XDG_RUNTIME_DIR/deziro-menu` (0700 dir, 0600 socket)

Uninstalling removes only DeziroMenu binaries and desktop/autostart entries; user configuration/state is preserved unless explicitly purged, and **indexed user files are never deleted**.

## Keyboard Shortcuts

| Shortcut | Action |
| --- | --- |
| `Alt+Space` (configurable) | Summon / hide DeziroMenu |
| `Ctrl+L` | Focus search bar and select query |
| `Ctrl+1` / `Ctrl+2` / `Ctrl+3` / `Ctrl+4` | Switch scope: 综合 (应用与文件名) / 应用 / 文件 / 内容 |
| `Ctrl+Tab` / `Ctrl+Shift+Tab` | Next / previous search scope |
| `Up` / `Down` | Move result selection (never hijacks active IME composition) |
| `Enter` | Execute default action on the currently selected stable result |
| `Ctrl+Enter` | Reveal selected file or app entry in file manager |
| `Ctrl+Shift+C` | Copy raw native file path (or explicit App ID for packaged apps) |
| `Tab` / `Shift+Tab` | Standard focus traversal |
| `Esc` | Cancel IME / close modal or popup first; otherwise hide main panel |

## Search Scopes & Query Syntax

- **综合 (应用与文件名)**: Searches installed/manual apps and indexed filenames grouped by source. Content search runs in its own dedicated scope.
- **应用**: Searches visible app entries with exact, prefix, alias, substring, Pinyin (full + initials), and bounded fuzzy matching.
- **文件**: Searches indexed filenames/paths with filters:
  - `type:document`, `type:image`, `type:audio`, `type:video`, `type:code`, `type:archive`, `type:app`, `type:folder`, `type:other`
  - `ext:pdf,docx`
  - `kind:file`, `kind:folder`
  - `in:"C:/Work"` or `in:"/home/user/notes"`
  - `size:>10MiB`, `size:1MiB..20MiB`
  - `modified:today`, `modified:7d`, `modified:30d`
  - `"exact phrase"`
- **内容**: Searches extracted text inside explicitly configured content directories (no automatic out-of-scope Git worktree expansion).

## Supported Content Formats (P0)

- **Plain text & code** (UTF-8, BOM UTF-8, BOM UTF-16, or explicit per-directory encoding): TXT, MD, JSON, YAML, CSV, logs, common source files. Verified 1-based line numbers. Default 8 MiB raw/extracted cap (oversized files record `truncated` prefix).
- **HTML / HTM**: Readable text only; zero script execution or network requests.
- **PDF**: Text layer only (no OCR). Encrypted, scanned/image-only, and corrupted PDFs are explicitly labeled. Shows verified page numbers when available.
- **OOXML**: DOCX, XLSX, PPTX, DOCM, XLSM, PPTM (macro-safe XML text extraction only; verified via format registry + ZIP magic bytes). 32 MiB raw container cap.

## Headless CLI Usage

`deziromenuctl` and `deziromenud` work without a desktop session or GUI runtime libraries:

```bash
deziromenud serve --foreground
deziromenuctl search --scope files --query "report ext:pdf" --json
deziromenuctl search --scope content --query "architecture" --json
deziromenuctl index status --json
deziromenuctl index pause --source <SOURCE_ID>
deziromenuctl index resume --source <SOURCE_ID>
deziromenuctl index rebuild --source <SOURCE_ID>
deziromenuctl daemon start
deziromenuctl daemon stop
```

## Known Limitations (v0.0.1)

1. **Ordinary Directory Scan vs Optional Windows NTFS Helper (IDX-005)**: By default, both Windows and Linux run with ordinary user privileges using directory scanning + native watchers (`ReadDirectoryChangesW` / recursive `inotify`). On Windows NTFS volumes, users can optionally enable `deziromenu-ntfs-helper.exe` for faster MFT/USN metadata enumeration; first-build speed differs substantially between ordinary directory scan and NTFS accelerated mode, and DeziroMenu automatically falls back to ordinary directory scan if the helper is not running, elevation is declined, or the volume is non-NTFS.
2. **Wayland Desktop Capabilities**: On Wayland desktops without `libgtk4-layer-shell.so.0` (e.g., GNOME), DeziroMenu runs as a standard activatable window whose placement is controlled by the compositor. If `GlobalShortcuts` portal is unavailable or denied, bind a custom desktop shortcut to `deziromenu --show`.
3. **Network File Systems**: UNC/SMB/NFS network shares are out of P0 scope and do not claim real-time incremental watch support.
4. **Content Format Scope**: Legacy binary Office (`.doc`/`.xls`/`.ppt`), ODF/EPUB/EML, and image OCR are not included in P0 content search (filenames remain searchable).
5. **ARM64**: Build targets are reserved as experimental until verified on physical ARM64 hardware.
6. **Screen Reader Coverage**: Windows UIA and Linux GTK4/AT-SPI semantic metadata are implemented, subject to upstream MyGo/GTK accessibility bridge capabilities.
