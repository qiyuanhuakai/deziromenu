#!/usr/bin/env bash
# Run only in an offline, disposable Docker container with verified bundles.
# Root handles dpkg. All application invocations, fixtures, and Arch builds
# run as uid 1050 on the container's own filesystem.
set -euo pipefail
[[ -f /.dockerenv && ${DEZIROMENU_DISTRIBUTION_TEST:-} == 1 ]] || exit 2
[[ $PREV =~ ^[0-9.]+(-[a-z]+\.[0-9]+)?$ && $CUR =~ ^[0-9.]+(-[a-z]+\.[0-9]+)?$ ]] || exit 2
self=$(realpath "$0")
here=$(dirname "$self")
old="/old/deziromenu_${PREV}_amd64.deb"
new="/new/deziromenu_${CUR}_amd64.deb"
version=${CUR/-/\~}

if [[ $EUID == 0 ]]; then
  [[ $# == 0 && ! -e /usr/bin/deziromenu ]]
  run() { runuser -u deziro -- env HOME="$home" bash "$self" "$@"; }
  home=$(runuser -u deziro -- mktemp -d)
  (cd /old; sha256sum --check --ignore-missing SHA256SUMS.txt)
  (cd /new; sha256sum --check SHA256SUMS.txt)
  dpkg --compare-versions "$(dpkg-deb -f "$old" Version)" lt "$version"
  # The minimal Ubuntu image excludes /usr/share/doc/* globally.
  # Include this package's installed guides and SDK for functional checks.
  dpkg --path-include='/usr/share/doc/deziromenu/*' -i "$old"
  run seed
  dpkg --path-include='/usr/share/doc/deziromenu/*' -i "$new"
  [[ $(dpkg-query -W -f='${Version}' deziromenu) == "$version" ]]
  run upgrade
  dpkg -r deziromenu
  [[ ! -e /usr/bin/deziromenu && ! -e /usr/bin/deziromenu-worker && ! -e /usr/share/doc/deziromenu/docs/plugin-sdk/README.md ]]
  run removed
  echo "DEB upgrade $PREV -> $CUR and removal OK"
  run packages
  exit 0
fi

[[ $EUID == 1050 ]]
export XDG_RUNTIME_DIR="$HOME/runtime" XDG_CONFIG_HOME="$HOME/config" XDG_CACHE_HOME="$HOME/cache"
export GDK_BACKEND=x11 GSK_RENDERER=cairo LIBGL_ALWAYS_SOFTWARE=1 GTK_A11Y=none
export GOTOOLCHAIN=local GOPROXY=off GOMAXPROCS=4
mkdir -p -m700 "$XDG_RUNTIME_DIR"
cd "$HOME"
profile="$HOME/data"
ctl=(deziromenuctl --portable "$profile" --json)
version_check() {
  "$1" --json version | python3 -c 'import sys,json; info=json.load(sys.stdin); assert info["app_version"]==sys.argv[1] and info["arch"]=="amd64",info' "$2"
}
no_processes() {
  for _ in {1..120}; do
    if pgrep --ignore-ancestors -u "$EUID" -af '(^|/)(deziromenu|deziromenud|deziromenuctl|deziromenu-worker|deziromenu-extractor)( |$)' >procs; then
      sleep .05
    else
      [[ $? == 1 ]] || exit 1
      return
    fi
  done
  cat procs
  exit 1
}
query() {
  local phase=$1
  for _ in {1..60}; do
    if "${ctl[@]}" search --scope files --query rcmigration020 >"$phase.json" && grep -Fq rcmigration020.txt "$phase.json"; then break; fi
    sleep .15
  done
  python3 - "$phase" <<'PY'
import json,sys
from pathlib import Path
first=json.load(open("source.json"))["source"]["source_id"]
result=json.load(open(sys.argv[1]+".json"))
row,=result["items"]
assert row["native_path"]==str(Path.cwd()/"测试 root"/"rcmigration020.txt")
assert row["target_ref"]["file_ref"]["source_memberships"]==[first]
if sys.argv[1]=="after":
    assert row["result_id"]==json.load(open("before.json"))["items"][0]["result_id"]
    print("Reopened the same source and indexed entry",result["snapshot_generation"])
PY
  "${ctl[@]}" daemon stop | grep -F '"checkpoint_committed": true'
  no_processes
}
case "$1" in
  seed)
    python3 "$here/profile.py" seed "$profile"
    version_check /usr/bin/deziromenuctl "$PREV"
    mkdir "测试 root"
    echo sample >"测试 root/rcmigration020.txt"
    "${ctl[@]}" sources add "$HOME/测试 root" >source.json
    query before
    sha256sum data/index/*.dzn data/index/manifest.json data/engine-state/engine_state.json >snapshot
    ;;
  upgrade)
    sha256sum -c snapshot
    version_check /usr/bin/deziromenuctl "$CUR"
    query after
    python3 "$here/profile.py" verify "$profile"
    timeout 30s dbus-run-session -- xvfb-run -a -s '-screen 0 1440x960x24 -noreset' bash "$self" gui
    python3 "$here/profile.py" verify "$profile"
    no_processes
    sha256sum data/index/*.dzn data/index/manifest.json data/engine-state/engine_state.json >installed
    ;;
  gui)
    "${ctl[@]}" --start-menu commands list >commands
    grep -q core.version commands
    "${ctl[@]}" commands invoke core.version | grep -F "DeziroMenu v$CUR"
    for sample in /usr/share/doc/deziromenu/docs/plugin-sdk/examples/*;do
      "${ctl[@]}" plugins validate "$sample" | grep -F "example.$(basename "$sample")"
    done
    deziromenu --quit-installation /usr/bin/deziromenu --portable-dir "$profile"
    no_processes
    ;;
  removed)
    sha256sum -c installed
    python3 "$here/profile.py" verify "$profile"
    no_processes
    ;;
  packages)
    bash "$here/check-linux-assets.sh"
    ;;
  *) exit 2;;
esac
