#!/usr/bin/env bash
set -euo pipefail
out="$ARTIFACTS/$GDK_BACKEND"
mkdir -p "$out"
trap 'if [[ -n "${compositor:-}" ]]; then kill "$compositor" 2>/dev/null || true; wait "$compositor" || true; fi' EXIT
if [[ "$GDK_BACKEND" == wayland ]]; then
  unset DISPLAY
  export WAYLAND_DISPLAY=wayland-deziro
  renderer=(--renderer=pixman)
  if grep -q -- '--use-pixman' <<<"$(weston --help)"; then renderer=(--use-pixman); fi
  weston --backend=headless-backend.so "${renderer[@]}" --socket="$WAYLAND_DISPLAY" --idle-time=0 --width=1440 --height=960 >"$out/weston.log" 2>&1 &
  compositor=$!
  for i in {1..100}; do
    [[ -S "$XDG_RUNTIME_DIR/$WAYLAND_DISPLAY" ]] && break
    sleep .1
  done
  [[ -S "$XDG_RUNTIME_DIR/$WAYLAND_DISPLAY" ]] || { cat "$out/weston.log"; exit 1; }
else
  openbox >"$out/openbox.log" 2>&1 &
  compositor=$!
fi
echo "Testing native GTK on $GDK_BACKEND"
timeout -k 3s 60s "$BIN_DIR/deziromenu" --no-daemon --portable-dir "$(mktemp -d)" --smoke-capture "$out" 2>&1 | tee "$out/app.log"
for file in 06-settings-glass{,-dark}-02.png 09-settings-cove{,-dark,-clear,-solid}.png 09-settings-{scifi,folio}{,-dark}.png 09-search-{scifi,cove,folio}{,-dark}.png 00-search-home.png 02-launchpad-v016-themed-select-grid.png 10-diagnostics.png 11-compact.png 12-commands.png 13-actions.png 14-add-location.png 15-save-search.png 16-new-link.png 17-new-snippet.png 18-extensions.png 18-guide.png 18-builtins.png 21-favorites.png 06-settings-history.png 06-settings-plugins.png 06-settings-filters.png 20-access-dark.png 19-script.png 20-access.png 21-bookmarks.png 22-folder.png; do
  test "$(stat -c %s "$out/$file")" -gt 1024
done
if grep -Eq 'smoke-capture .*failed|panic:|fatal error:' "$out/app.log"; then exit 1; fi
python3 - "$out" <<'PY'
import struct,sys,pathlib
def size(name):
    png=(pathlib.Path(sys.argv[1])/name).read_bytes()
    return struct.unpack('>II',png[16:24])
if not (50<=size('11-compact.png')[1]<150 and size('12-commands.png')[1]>=500):
    raise ValueError("window did not collapse or expand")
PY
DEZIROMENU_SMOKE_DIR="$out" go test -race -count=1 -tags mygo_nowebview ./internal/ui/mygo -run '^TestRenderedWindowOpacity$'
timeout 15s python3 tests/docker/cli-replace.py desktop
timeout 35s bash tests/docker/menu.sh
DEZIROMENU_SMOKE_DRAG=1 ARTIFACTS="$out" timeout -k 3s 55s "$BIN_DIR/workflow"
for file in 24-preview-text.png 25-preview-image.png 26-jump.png 27-reopen.png 28-quicklink.png 29-snippet.png 30-bookmarks.png 31-script.png 32-preview-typ.png 32-preview-md.png 32-preview-svg.png; do
  test "$(stat -c %s "$out/$file")" -gt 1024
done
# Check only synthetic captures, not application profiles or sources.
# The archive uploader on the host runs with a different UID.
for capture in "$out"/*.png; do
  [[ $(( 8#$(stat -c %a "$capture") & 4 )) -ne 0 ]] || { echo "Capture inaccessible to archive uploader: $capture" >&2; exit 1; }
done
if [[ $GDK_BACKEND == x11 ]];then
  bash tests/docker/transfer.sh
  timeout -k 3s 28s bash tests/docker/floating.sh
  timeout -k 3s 20s bash tests/docker/floating.sh --background
fi
