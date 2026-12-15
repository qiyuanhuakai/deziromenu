#!/usr/bin/env bash
# Run in an otherwise empty Xvfb or Weston session after the screenshot instance exits.
set -euo pipefail
root=$(mktemp -d)
ctl=("$BIN_DIR/deziromenuctl" --json --portable "$root")
for example in local-text greetings projects text-preview; do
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
if pgrep -u "$(id -u)" -f "^$BIN_DIR/deziromenu-worker " >/dev/null; then echo 'Unexpected worker on discovery';exit 1;fi
"$BIN_DIR/deziromenu" --quit-installation "$BIN_DIR/deziromenu" --portable-dir "$root"
for i in {1..60}; do
  if ! "${ctl[@]}" commands list >/dev/null 2>&1; then echo "menu IPC, explicit background launch and shutdown OK";exit 0;fi
  sleep .1
done
echo "menu owner did not exit"
exit 1
