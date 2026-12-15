#!/usr/bin/env bash
# A headless Weston instance lacks a seat. Supply input through Xvfb while both
# test applications use GTK's Wayland backend exclusively.
set -euo pipefail
[[ -f /.dockerenv && $EUID == 1050 && $XDG_RUNTIME_DIR == /tmp/* ]]
export WAYLAND_DISPLAY=wayland-transfer
export GDK_BACKEND=wayland XDG_SESSION_TYPE=wayland
openbox >"$ARTIFACTS/wayland/openbox.log" 2>&1 &
wm=$!
trap 'kill "$wm" "${compositor:-}" 2>/dev/null || true' EXIT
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
sleep 1
xdotool mousemove 500 400 click 1
if [[ ${TEST_PROFILE:-quick} == full ]]; then
  mkdir -p "$ARTIFACTS/wayland-seat"
  chmod 755 "$ARTIFACTS/wayland-seat"
  export DEZIROMENU_TEST_WAYLAND_SEAT=1
  DEZIROMENU_SMOKE_DRAG=1 ARTIFACTS="$ARTIFACTS/wayland-seat" \
    timeout -k 3s 55s "$BIN_DIR/workflow"
fi
bash tests/docker/transfer.sh
timeout 40s bash tests/docker/selector.sh
