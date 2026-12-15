#!/usr/bin/env bash
set -euo pipefail
work=$(mktemp -d)
files=("$work/开发 #1 100%.txt" "$work/a + folder")
touch "${files[0]}"
mkdir "${files[1]}"
trap 'for pid in ${src:-} ${dst:-};do kill "$pid" 2>/dev/null || true;done' EXIT
ready(){
 for i in {1..80};do
   if grep -q "${2:-READY}" "$work/$1";then return;fi
   sleep .1
 done
 cat "$work/$1";exit 1
}
"$BIN_DIR/transfer" source "${files[@]}" >"$work/src" 2>&1 &
src=$!
if [[ $GDK_BACKEND == wayland && ${DEZIROMENU_TEST_WAYLAND_SEAT:-} == 1 ]]; then
 # Copy from a real input event in the sender after the preceding drag.
 ready src WAITING
 bash tests/docker/wayland-drag.sh copy
fi
ready src
"$BIN_DIR/transfer" read "${files[@]}"
if [[ "$GDK_BACKEND" == x11 ]];then
 "$BIN_DIR/transfer" target "${files[@]}" >"$work/dst" 2>&1 &
 dst=$!
 ready dst
 a=$(xdotool search --onlyvisible --name '^Transfer-source$' | tail -1)
 b=$(xdotool search --onlyvisible --name '^Transfer-target$' | tail -1)
 xdotool windowmove --sync "$a" 60 100 windowmove --sync "$b" 630 110
 xdotool mousemove --window "$a" 130 100 mousedown 1 sleep .1
 for x in 212 240 265 310 380 460 550 603 659 703 730 750;do
   xdotool mousemove --sync "$x" 225
   sleep .04
 done
 xdotool sleep .2 mouseup 1
 wait "$dst" || { cat "$work/src" "$work/dst"; exit 1; }
 dst=
 grep 'PASS target 2' "$work/dst"
fi
test -f "${files[0]}" && test -d "${files[1]}"
