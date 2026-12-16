#!/usr/bin/env bash
# A headless Weston instance lacks a seat. Supply input through Xvfb while both
# test applications use GTK's Wayland backend exclusively.
set -euo pipefail
[[ -f /.dockerenv && $EUID == 1050 && $XDG_RUNTIME_DIR == /tmp/* ]]
export WAYLAND_DISPLAY=wayland-transfer
export GDK_BACKEND=wayland XDG_SESSION_TYPE=wayland
mkdir -p "${XDG_CACHE_HOME:-$HOME/.cache}"
openbox >"$ARTIFACTS/wayland/openbox.log" 2>&1 &
wm=$!
trap 'kill "$wm" "${compositor:-}" 2>/dev/null || true' EXIT
# Wait until the window manager can actually manage the first client.
for i in {1..80}; do
  kill -0 "$wm"
  if xdotool search --name '.*' getwindowname %@ 2>/dev/null | grep -Fx 'Openbox' >/dev/null; then break; fi
  sleep .1
done
# Expose the test compositor's own scene geometry only on its private
# container socket. Do not enable debugging on any host compositor.
args=()
if [[ ${TEST_PROFILE:-quick} == full ]]; then args=(--debug); fi
weston "${args[@]}" --backend=x11-backend.so --renderer=pixman --socket="$WAYLAND_DISPLAY" --idle-time=0 --width=1600 --height=920 >"$ARTIFACTS/wayland/transfer.log" 2>&1 &
compositor=$!
for i in {1..100};do
 [[ -S "$XDG_RUNTIME_DIR/$WAYLAND_DISPLAY" ]] && break
 sleep .1
done
[[ -S "$XDG_RUNTIME_DIR/$WAYLAND_DISPLAY" ]]
# The socket can be listening before Openbox has mapped and focused the
# outer X11 window. Direct input only to the isolated Weston compositor.
outer=
for i in {1..80}; do
  kill -0 "$wm" "$compositor"
  # Weston sets the UTF-8 title, but not every version sets WM_NAME.
  # xdotool search --name alone can miss the compositor entirely.
  outer=
  while read -r id; do
    if [[ $(xdotool getwindowname "$id" 2>/dev/null || true) == 'Weston Compositor - screen0' ]]; then
      outer=$id
      break
    fi
  done < <(xdotool search --onlyvisible --name '.*')
  if [[ -n $outer ]]; then
    if [[ $(xdotool getactivewindow 2>/dev/null || true) == "$outer" ]]; then break; fi
    xdotool windowactivate "$outer" 2>/dev/null || true
  fi
  sleep .1
done
[[ -n $outer && $(xdotool getactivewindow) == "$outer" ]] || { echo "Isolated Weston did not receive focus" >&2; exit 1; }
xdotool mousemove --window "$outer" 500 400 click 1
if [[ ${TEST_PROFILE:-quick} == full ]]; then
  mkdir -p "$ARTIFACTS/wayland-seat"
  chmod 755 "$ARTIFACTS/wayland-seat"
  export DEZIROMENU_TEST_WAYLAND_SEAT=1
  DEZIROMENU_SMOKE_DRAG=1 ARTIFACTS="$ARTIFACTS/wayland-seat" \
    timeout -k 3s 55s "$BIN_DIR/workflow"
fi
bash tests/docker/transfer.sh
timeout 40s bash tests/docker/selector.sh
