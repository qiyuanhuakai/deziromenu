#!/usr/bin/env bash
# Run in an otherwise empty Xvfb or Weston session after the screenshot instance exits.
set -euo pipefail
root=$(mktemp -d)
ctl=("$BIN_DIR/deziromenuctl" --json --portable "$root")
for example in calculator local-text greetings projects text-preview git-version batch-rename text-tools date-time path-convert lines copy-names markdown-link colors image-copy project-tools; do
  "${ctl[@]}" plugins validate "docs/plugin-sdk/examples/$example" | grep -Fq "example.$example"
done
if "${ctl[@]}" commands list >"$root/out" 2>"$root/error"; then
  exit 1
else
  test "$?" = 3
fi
test ! -s "$root/out"
grep -q MENU_UNAVAILABLE "$root/error"
"${ctl[@]}" --start-menu commands list >"$root/list"
grep -q core.version "$root/list"
"${ctl[@]}" plugins list >"$root/plugins"
"${ctl[@]}" commands invoke core.version | grep -F "$(go run ./scripts/version.go)"
"${ctl[@]}" commands invoke core.settings | grep -q requires_interaction
"${ctl[@]}" search --scope apps --query terminal >"$root/apps"
test "$(stat -c %a "$root/run/menu.sock")" = 600
# Check filesystem and SO_PEERCRED protection separately. Only relax the
# disposable fixture socket after the ordinary permission test.
if id otheruser &>/dev/null && sudo -n -u otheruser test -x "$BIN_DIR/deziromenuctl"; then
  if sudo -n -u otheruser "${ctl[@]}" commands list >"$root/cross" 2>&1; then exit 1; fi
  chmod 0711 "$root" "$root/run"
  chmod 0666 "$root/run/menu.sock"
  if sudo -n -u otheruser "${ctl[@]}" commands list >"$root/cross" 2>&1; then exit 1; fi
  if grep -q core.version "$root/cross"; then exit 1; fi
  chmod 0600 "$root/run/menu.sock"
  chmod 0700 "$root" "$root/run"
  "${ctl[@]}" commands list | grep -q core.version
  echo "different Linux UID denied by menu IPC"
fi
if [[ $GDK_BACKEND == x11 ]];then
  timeout 25s bash tests/docker/selector.sh
  "${ctl[@]}" commands list | grep -q core.version
fi
if pgrep -u "$(id -u)" -f "^$BIN_DIR/deziromenu-worker " >/dev/null; then echo 'Unexpected worker on discovery';exit 1;fi
"$BIN_DIR/deziromenu" --quit-installation "$BIN_DIR/deziromenu" --portable-dir "$root"
for i in {1..60}; do
  if ! "${ctl[@]}" commands list >/dev/null 2>&1; then echo "menu IPC, explicit background launch and shutdown OK";exit 0;fi
  sleep .1
done
echo "menu owner did not exit"
exit 1
