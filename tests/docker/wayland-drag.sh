#!/usr/bin/env bash
# Nested Weston only. Both GTK applications must be native Wayland clients.
# Only the host window containing the isolated compositor is an X11 window.
set -euo pipefail
[[ -f /.dockerenv && $EUID == 1050 && $GDK_BACKEND == wayland ]]
[[ ${DEZIROMENU_TEST_WAYLAND_SEAT:-} == 1 && $WAYLAND_DISPLAY == wayland-transfer ]]
outer=$(xdotool getactivewindow)
[[ $(xdotool getwindowname "$outer") == 'Weston Compositor - screen0' ]]

# Return the top left of each opaque surface, excluding decoration shadows.
position() {
  timeout 3s weston-debug scene-graph | awk -v title="top-level window '$1'" '
    /View [0-9]+ / { matchTitle = index($0, title) > 0 }
    matchTitle && /\[opaque: / {
      gsub(/[^0-9 -]/, "", $0)
      print $1, $2
      count++
    }
    END { if (count != 1) exit 1 }'
}

move() { xdotool mousemove --window "$outer" "$1" "$2"; }
drag() {
  local x=$1 y=$2 dx=$(($3-$1)) dy=$(($4-$2))
  move "$x" "$y"
  xdotool sleep .12 mousedown 1 sleep .16
  for i in {1..20}; do
    move "$((x+dx*i/20))" "$((y+dy*i/20))"
    sleep .04
  done
}

sleep .35
if [[ $1 == copy ]]; then
  read -r x y < <(position Transfer-source)
  move "$((x+170))" "$((y+150))"
  xdotool sleep .15 click 1
  exit 0
fi
read -r sx sy < <(position 'DeziroMenu Workflow')
tx=1390
if (( sx+460 > 800 )); then tx=210; fi
ty=660
if [[ $1 == accept ]]; then
  # Activating the source can cover the drop target. Move the latter by
  # its title bar, then check its actual position before beginning a copy.
  read -r x y < <(position Transfer-target)
  drag "$((x+105))" "$((y+19))" "$((tx-65))" "$((y+19))"
  xdotool mouseup 1 sleep .25
  read -r x y < <(position Transfer-target)
  tx=$((x+170))
  ty=$((y+150))
  (( tx < sx || tx > sx+920 ))
fi
drag "$((sx+220))" "$((sy+282))" "$tx" "$ty"
if [[ $1 == cancel ]]; then xdotool key Escape; fi
xdotool sleep .25 mouseup 1
