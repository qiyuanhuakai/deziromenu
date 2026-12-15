#!/usr/bin/env bash
# Run inside Xvfb, directly or through a Weston window supplying a real seat.
set -euo pipefail
base=$(mktemp -d)
ctl=("$BIN_DIR/deziromenuctl" --portable "$base/unused" select --prompt '选择项目' --json)
trap 'if [[ -n "${pid:-}" ]];then kill "$pid" 2>/dev/null || true;fi' EXIT
printf '前缀\r\n\r\n中文项目\r\n中文项目\n  a\tTest  \n' >"$base/rows"
start() {
  "${ctl[@]}" "$@" <"$base/rows" >"$base/out" 2>"$base/log" &
  pid=$!
  for i in {1..100};do
    if ! kill -0 "$pid" 2>/dev/null; then cat "$base/log";exit 1;fi
    if [[ $GDK_BACKEND == x11 ]];then
      window=$(xdotool search --onlyvisible --name '^DeziroMenu Select$'|tail -n1 || true)
      if [[ -n "$window" ]];then xdotool windowactivate --sync "$window";sleep .25;return;fi
    elif pgrep -P "$pid" -f -- '--selector-child' >/dev/null;then
      sleep .85
      return
    fi
    sleep .05
  done
  cat "$base/log"
  echo "Could not open selector on $GDK_BACKEND"
  exit 1
}
finish(){
  local status=0
  if ! timeout 8s tail -f /dev/null --pid="$pid" -s .05;then cat "$base/log";echo "Selector did not exit";exit 1;fi
  wait "$pid" || status=$?
  pid=
  if [[ "$status" -ne "$1" ]];then cat "$base/log";exit 1;fi
  if [[ "$status" == 0 ]];then
    python3 - "$base/out" "$2" "$3" <<'PY'
import json,sys
data=json.load(open(sys.argv[1]))
assert data=={"index":int(sys.argv[2]),"text":sys.argv[3]},data
PY
  else
    test ! -s "$base/out"
  fi
}
start --query 中文
xdotool key Down Return
finish 0 3 中文项目
start
xdotool key Down Return
finish 0 1 ''
start
xdotool type --delay 35 'Test'
xdotool key Return
finish 0 4 $'  a\tTest  '
start
xdotool key Escape
finish 1
test ! -e "$base/unused"
if pgrep -u "$(id -u)" -f "^$BIN_DIR/deziromenu --selector-child" >/dev/null;then exit 1;fi
echo "$GDK_BACKEND selector: duplicate, blank, filter, Esc and cleanup OK"
