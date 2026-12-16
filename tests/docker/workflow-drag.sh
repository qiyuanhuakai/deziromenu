#!/usr/bin/env bash
# Test the launcher's multiselect gesture in an isolated display session.
set -euo pipefail
[[ -f /.dockerenv && $EUID == 1050 && ($GDK_BACKEND == x11 || $GDK_BACKEND == wayland) ]]
trap 'xdotool mouseup 1; if [[ -n "${pid:-}" ]]; then kill "$pid" 2>/dev/null || true; fi' EXIT
if [[ $1 == accept ]]; then
  log=$(mktemp)
  "$BIN_DIR/transfer" target "$2" "$3" >"$log" 2>&1 &
  pid=$!
  for i in {1..70}; do grep -q READY "$log" && break; sleep .1; done
  grep -q READY "$log" || { cat "$log";exit 1; }
fi
if [[ $GDK_BACKEND == wayland ]]; then
  bash tests/docker/wayland-drag.sh "$1" "$4"
else
  src=$(xdotool search --onlyvisible --name '^DeziroMenu Workflow$' | tail -1)
  xdotool windowmove --sync "$src" 10 70
  if [[ $1 == accept ]]; then
    dst=$(xdotool search --onlyvisible --name '^Transfer-target$' | tail -1)
    xdotool windowmove --sync "$dst" 1020 210
  fi
  xdotool windowactivate --sync "$src"
  xdotool mousemove --window "$src" 220 "$4" sleep .1 mousedown 1 sleep .18
  for x in 242 275 300 329 392 503 670 825 940 1000 1070 1150; do
    xdotool mousemove --sync "$x" 350
    sleep .04
  done
  if [[ $1 == cancel ]]; then
    xdotool key Escape sleep .15 mouseup 1
  else
    xdotool sleep .2 mouseup 1
  fi
fi
if [[ $1 == accept ]]; then
  wait "$pid" || { cat "$log";exit 1; }
  pid=
  grep -F 'PASS target 2' "$log"
fi
test -s "$2" && test -s "$3"
