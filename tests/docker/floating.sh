#!/usr/bin/env bash
# Actual X11 hotkey events in a disposable display. No installed profile,
# index service, system clipboard or physical input devices are involved.
set -euo pipefail
[[ -e /.dockerenv && $EUID == 1050 && $GDK_BACKEND == x11 && $XDG_SESSION_TYPE == x11 ]]
app="$BIN_DIR/deziromenu"
profile=$(mktemp -d)
mkdir -p "$profile/config"
cat >"$profile/config/config.toml" <<'EOF'
schema_version = 1
setup_complete = true
[auto_update]
enabled = false
[startup]
taskbar_resident = true
[appearance]
compact_search = false
[indexing]
defaults_seeded = true
EOF
launch() {
  "$app" --no-daemon --portable-dir "$profile" "$@"
}
# Give a real background window keyboard focus when we click outside.
touch "$profile/a" "$profile/b"
"$BIN_DIR/transfer" target "$profile/a" "$profile/b" >"$profile/target.log" 2>&1 &
peer=$!
finish() {
  kill "$peer" 2>/dev/null || true
  wait "$peer" 2>/dev/null || true
  if [[ -n ${pid:-} ]]; then
    launch --quit-installation "$app"
    wait "$pid"
  fi
}
trap finish EXIT
for _ in {1..60}; do
  target=$(xdotool search --all --pid "$peer" --onlyvisible --name '^Transfer-target$' 2>/dev/null | head -1 || true)
  [[ -n $target ]] && break
  sleep .05
done
[[ -n $target ]] || { cat "$profile/target.log"; exit 1; }
xdotool windowmove --sync "$target" 15 15
mode=${1:---launchpad}
"$app" --no-daemon --portable-dir "$profile" "$mode" &
pid=$!
panel() {
  local w
  for w in $(xdotool search --pid "$pid" --onlyvisible 2>/dev/null || true); do
    if xdotool getwindowgeometry --shell "$w" | grep -qx 'WIDTH=920'; then
      xdotool getwindowgeometry --shell "$w"
      return
    fi
  done
}
size() {
  local state
  for _ in {1..60}; do
    kill -0 "$pid"
    state=$(panel)
    if [[ $1 == hidden && -z $state ]] || grep -qx "HEIGHT=$1" <<<"$state"; then
      return
    fi
    sleep .05
  done
  echo "Expected $1 at $2, got $state" >&2
  xdotool getactivewindow getwindowname >&2 || true
  for w in $(xdotool search --pid "$pid" 2>/dev/null || true); do
    xdotool getwindowname "$w" getwindowgeometry --shell "$w" >&2 || true
  done
  exit 1
}
if [[ $mode == --background ]]; then
  for _ in {1..60}; do
    [[ -S $profile/run/menu.sock ]] && break
    sleep .05
  done
  [[ -S $profile/run/menu.sock ]]
  sleep .35
  size hidden "login"
  [[ $(xdotool getactivewindow) == "$target" ]]
  # A spurious PanelShown runs first-use work even if no window stays up.
  [[ ! -e $profile/state/workspace/examples-v1 ]]
  xdotool key ctrl+alt+space
  size 76 "first activation after login"
  sleep .18
  size 76 "settled after login"
  [[ -e $profile/state/workspace/examples-v1 ]]
  xdotool key ctrl+alt+space
  size hidden "hide after login"
  panelid=$(xdotool search --all --pid "$pid" --name '^DeziroMenu$' | tail -1)
  xdotool windowactivate --sync "$panelid"
  size 640 "native restore"
  sleep .2
  size 640 "settled after native restore"
  echo "PASS login stays idle, first activation and taskbar restore"
  exit 0
fi
size 640 launchpad
sleep .35
size 640 "launchpad after initial taskbar sync"
regular_position=$(panel | grep -E '^(X|Y)=')
for cycle in 1 2 3; do
  xdotool key ctrl+alt+space
  size 76 "shortcut $cycle"
  sleep .18
  position=$(panel | grep -E '^(X|Y)=')
  xdotool type --delay 18 documents
  size 640 "typing $cycle"
  sleep .2
  [[ $(panel | grep -E '^(X|Y)=') == "$position" ]]
  xdotool key ctrl+alt+space
  size hidden "hide $cycle"
  echo "PASS X11 floating hotkey $cycle"
done
xdotool key ctrl+alt+space
size 76 "before Tab"
sleep .18
position=$(panel | grep -E '^(X|Y)=')
xdotool key Tab
size 640 "Tab to launchpad"
sleep .2
[[ $(panel | grep -E '^(X|Y)=') == "$position" ]]
xdotool key Tab
sleep .2
[[ $(panel | grep -E '^(X|Y)=') == "$position" ]]
xdotool key ctrl+alt+space
size hidden "floating shortcut hides after switching surfaces"
launch --search
size 640 "normal taskbar placement"
sleep .2
[[ $(panel | grep -E '^(X|Y)=') == "$regular_position" ]]
echo "PASS floating placement persists across tabs and resets on hide"
launch --floating-search
size 76 "IPC show"
launch --floating-search --toggle
size hidden "IPC hide"
# REG-063: click the rightmost title-bar action in the 920x76 window.
# Verify that the same process still receives the floating shortcut.
launch --floating-search
size 76 "before compact close"
sleep .18
panelid=$(panel | sed -n 's/^WINDOW=//p')
[[ -n $panelid ]]
xdotool mousemove --window "$panelid" 886 35 click 1
size hidden "compact close"
xdotool key ctrl+alt+space
size 76 "hotkey after compact close"
xdotool key ctrl+alt+space
size hidden "hide after compact close"
echo "PASS compact close and floating shortcut reopen"
launch --search
size 640 "regular search"
echo "PASS normal search after floating"
xdotool key ctrl+alt+space
size 76 "before outside click"
sleep .18
size 76 "transient keyboard grab"
xdotool mousemove --window "$target" 75 80 click 1
size hidden "outside click"
[[ $(xdotool getactivewindow) == "$target" ]]
echo "PASS outside click dismisses floating search"
