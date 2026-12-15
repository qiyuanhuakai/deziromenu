#!/usr/bin/env bash
# A headless Weston instance lacks a seat. Supply input through Xvfb while both
# test applications use GTK's Wayland backend exclusively.
set -euo pipefail
export WAYLAND_DISPLAY=wayland-transfer
export GDK_BACKEND=wayland XDG_SESSION_TYPE=wayland
openbox >"$ARTIFACTS/wayland/openbox.log" 2>&1 &
wm=$!
trap 'kill "$wm" "${compositor:-}" 2>/dev/null || true' EXIT
weston --backend=x11-backend.so --renderer=pixman --socket="$WAYLAND_DISPLAY" --idle-time=0 --width=1200 --height=820 >"$ARTIFACTS/wayland/transfer.log" 2>&1 &
compositor=$!
for i in {1..100};do
 [[ -S "$XDG_RUNTIME_DIR/$WAYLAND_DISPLAY" ]] && break
 sleep .1
done
[[ -S "$XDG_RUNTIME_DIR/$WAYLAND_DISPLAY" ]]
sleep 1
xdotool mousemove 500 400 click 1
bash tests/docker/transfer.sh
timeout 40s bash tests/docker/selector.sh
