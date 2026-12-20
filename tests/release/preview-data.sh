#!/usr/bin/env bash
set -euo pipefail
# Upgrade from a preview to a later preview or the stable release in this series.
# Follow the signature checks in README.md first. Use an offline container.
[[ -f /.dockerenv && ${DEZIROMENU_DISTRIBUTION_TEST:-} == 1 ]] || exit 2
pattern='^0\.2\.0-(alpha|beta|rc)\.[1-9][0-9]*$'
[[ $PREV =~ $pattern && ( $CUR =~ $pattern || $CUR == 0.2.0 ) && -f ${PREVIOUS_ARCHIVE:?} ]] || exit 2
self=$(realpath "$0")
here=$(dirname "$self")

if [[ $EUID == 0 ]]; then
  [[ $# == 0 && ! -e /usr/bin/deziromenu ]]
  (cd /old; sha256sum --check --quiet SHA256SUMS.txt)
  (cd /new; sha256sum --check --quiet SHA256SUMS.txt)
  digest=$(sha256sum "$PREVIOUS_ARCHIVE" | cut -d' ' -f1)
  grep -Fxq "sha256sums=('$digest')" /old/PKGBUILD
  dpkg --compare-versions "${PREV/-/\~}" lt "${CUR/-/\~}"
  work=$(runuser -u deziro -- mktemp -d /tmp/dzm-user-XXXXXXXX)
  run_stage() { runuser -u deziro -- env HOME="$work" bash "$self" "$1"; }
  dpkg --path-include='/usr/share/doc/deziromenu/*' -i "/old/deziromenu_${PREV}_amd64.deb" >/dev/null
  run_stage before
  dpkg --path-include='/usr/share/doc/deziromenu/*' -i "/new/deziromenu_${CUR}_amd64.deb" >/dev/null
  run_stage after
  dpkg -r deziromenu >/dev/null
  run_stage removed
  exit 0
fi
[[ $EUID == 1050 && $HOME == /tmp/dzm-user-* ]]
cd "$HOME"
export XDG_RUNTIME_DIR="$HOME/runtime" XDG_CONFIG_HOME="$HOME/config" XDG_CACHE_HOME="$HOME/cache"
export GDK_BACKEND=x11 GSK_RENDERER=cairo LIBGL_ALWAYS_SOFTWARE=1 GTK_A11Y=none
export GOTOOLCHAIN=local GOPROXY=off GOMAXPROCS=4
mkdir -p -m700 "$XDG_RUNTIME_DIR"
profile="$HOME/data"
groups=(snippets quicklinks plugins favorites)
if [[ $1 == before ]]; then
  mkdir -m700 src
  tar -xzf "$PREVIOUS_ARCHIVE" -C src --strip-components=1
  cp "$here/testdata/preview.go" src/fixture.go
  (cd src && go build -tags mygo_nowebview -o "$HOME/fixture" ./fixture.go)
  ./fixture seed "$profile"
  find "$profile/state" -type f -print0 | sort -z | xargs -0 sha256sum >record
fi
if [[ $1 == removed ]]; then
  sha256sum -c --quiet record
  echo "PASS removal retained declarations, bodies and grants"
  exit 0
fi
if [[ $1 == before || $1 == after ]]; then
  timeout 38s dbus-run-session -- xvfb-run -a -s "-screen 0 1440x960x24 -noreset" bash "$self" gui "$1"
  sha256sum -c --quiet record
  if [[ $1 == after ]]; then
    for group in "${groups[@]}"; do cmp "$group-before" "$group-after"; done
    ./fixture read "$profile"
    echo "PASS exact metadata and original file digests $PREV => $CUR"
  fi
  exit 0
fi
[[ $1 == gui ]]
expected="$PREV"
if [[ $2 == after ]]; then expected="$CUR"; fi
deziromenuctl --json version | python3 -c 'import sys,json; assert json.load(sys.stdin)["app_version"] == sys.argv[1]' "$expected"
ctl=(deziromenuctl --portable "$profile" --json)
"${ctl[@]}" --start-menu commands list --limit 50 >"commands-$2"
for group in "${groups[@]}"; do
  "${ctl[@]}" "$group" list >"$group-$2"
done
grep -Fq "Release-link" "quicklinks-$2"
grep -Fq "Release-snippet" "snippets-$2"
grep -Fq "example.greetings" "plugins-$2"
if grep -Fq "plugin.example.greetings.greet" "commands-$2"; then echo "UI-only command leaked"; exit 2; fi
if grep -qE 'TEST-ONLY-BODY|fixture-URL|PRIVATE-SNIP-MARK' ./*-"$2"; then echo "private marker in list"; exit 2; fi
echo "PASS installed $2 menu lists exclude private titles, bodies and URL"
deziromenu --quit-installation /usr/bin/deziromenu --portable-dir "$profile"
for _ in {1..120}; do
  if pgrep --ignore-ancestors -u "$EUID" -af '(^|/)(deziromenu|deziromenud|deziromenuctl|deziromenu-worker|deziromenu-extractor)( |$)' >procs; then
    sleep .05
  else
    [[ $? == 1 ]] || exit 1
    exit 0
  fi
done
cat procs
exit 1
