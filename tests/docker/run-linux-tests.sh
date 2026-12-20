#!/usr/bin/env bash
set -euo pipefail

echo "============================================================"
echo "DeziroMenu Real Linux Container Verification Suite"
echo "============================================================"
echo "Kernel:  $(uname -srm)"
echo "Distro:  $(grep PRETTY_NAME /etc/os-release | cut -d= -f2- | tr -d '"')"
echo "User:    $(id)"
echo "Other:   $(id otheruser)"
echo "Go:      $(go version)"
echo "GTK4:    $(pkg-config --modversion gtk4)"
echo "============================================================"

[[ $(id -u) != 0 ]] || { echo "Run functional tests as deziro"; exit 1; }
export TEST_PROFILE="${TEST_PROFILE:-quick}" TEST_DISPLAY="${TEST_DISPLAY:-x11}"
case "$TEST_PROFILE" in quick|full) ;; *) exit 2;; esac
case "$TEST_DISPLAY" in x11|wayland|all) ;; *) exit 2;; esac
export HOME="$(mktemp -d)" GOCACHE="${GOCACHE:-/tmp/gocache}"
export XDG_RUNTIME_DIR="$HOME/runtime" XDG_CONFIG_HOME="$HOME/config" XDG_CACHE_HOME="$HOME/cache" XDG_DATA_HOME="$HOME/data"
mkdir -p -m 700 "$XDG_RUNTIME_DIR" "$GOCACHE"
export ARTIFACTS="${ARTIFACTS:-/tmp/verification}"
mkdir -p "$ARTIFACTS"
WORK=$(mktemp -d)
# inotify and mmap tests use a native Linux filesystem, never the host mount.
tar -C /workspace --exclude=.git --exclude=dist --exclude=.scratch --exclude=build --exclude=coverage --exclude=node_modules -cf - . | tar --no-same-owner -xf - -C "$WORK"
cd "$WORK"
export GOTOOLCHAIN=local
bash tests/docker/check-versions.sh
echo "[1] vet and race, profile=$TEST_PROFILE display=$TEST_DISPLAY"
packages=(./internal/... ./cmd/... ./tests/integration/... ./tests/desktop/...)
go vet -tags mygo_nowebview "${packages[@]}"
args=()
if [[ $TEST_PROFILE == quick ]]; then args+=(-short); fi
# Avoid running UI latency checks alongside other packages' builds on
# CPU-limited runners. Keep the race detector and in-package concurrency.
xvfb-run -a go test -p 1 -count=1 -race -tags mygo_nowebview "${args[@]}" "${packages[@]}" 2>&1 | tee "$ARTIFACTS/tests.log"
echo "[2] non-root process isolation"
BIN_DIR=/tmp/deziro-bins
mkdir -p "$BIN_DIR"
go build -tags mygo_nowebview -o "$BIN_DIR/deziromenud" ./cmd/deziromenud
go build -tags mygo_nowebview -o "$BIN_DIR/deziromenuctl" ./cmd/deziromenuctl
go build -tags moeluanojit -o "$BIN_DIR/deziromenu-worker" ./cmd/deziromenu-worker
go build -tags mygo_nowebview -o "$BIN_DIR/deziromenu-extractor" ./cmd/deziromenu-extractor

SEC_ROOT=/tmp/deziro-sec-test
mkdir -p "$SEC_ROOT/portable" "$SEC_ROOT/corpus"
chmod 0755 "$SEC_ROOT" "$SEC_ROOT/portable" "$SEC_ROOT/corpus"
echo "SECRET_OWNER_ONLY_DOCUMENT" > "$SEC_ROOT/corpus/private_notes.txt"
SOCK_DIR="$SEC_ROOT/portable/run"
SOCK_PATH="$SOCK_DIR/deziromenud.sock"

"$BIN_DIR/deziromenud" serve --foreground --owner daemon --portable "$SEC_ROOT/portable" --ipc "$SOCK_PATH" >/tmp/deziro-sec-daemon.log 2>&1 &
DAEMON_PID=$!
trap 'kill $DAEMON_PID 2>/dev/null || true' EXIT

for i in $(seq 1 40); do
  if "$BIN_DIR/deziromenuctl" --no-start --portable "$SEC_ROOT/portable" --ipc "$SOCK_PATH" index status --json >/dev/null 2>&1; then
    break
  fi
  sleep 0.1
done

"$BIN_DIR/deziromenuctl" --no-start --portable "$SEC_ROOT/portable" --ipc "$SOCK_PATH" sources add --content --json "$SEC_ROOT/corpus" >/dev/null
sleep 0.5

echo "Runtime dir stat: $(stat -c '%a %U:%G' "$SOCK_DIR")"
echo "UDS socket stat:  $(stat -c '%a %U:%G' "$SOCK_PATH")"

# Test 3a: otheruser MUST be rejected by 0700 dir / 0600 socket permissions
if sudo -u otheruser "$BIN_DIR/deziromenuctl" --no-start --ipc "$SOCK_PATH" index status --json >/tmp/otheruser-out1.txt 2>&1; then
  echo "AC-SEC-01 VIOLATION: otheruser connected to deziro's private UDS!"
  exit 1
else
  echo "AC-SEC-01 PASS (0700/0600 FS ACL): otheruser rejected: $(head -n 2 /tmp/otheruser-out1.txt | tr '\n' ' ')"
fi

# Test 3b: Even if directory & socket permissions were explicitly relaxed to 0755/0666,
# SO_PEERCRED UID verification inside deziromenud MUST STILL REJECT otheruser!
chmod 0755 "$SEC_ROOT/portable" "$SOCK_DIR"
chmod 0666 "$SOCK_PATH"
if sudo -u otheruser "$BIN_DIR/deziromenuctl" --no-start --ipc "$SOCK_PATH" index status --json >/tmp/otheruser-out2.txt 2>&1; then
  echo "AC-SEC-01 VIOLATION: SO_PEERCRED allowed otheruser when socket mode was 0666!"
  exit 1
else
  echo "AC-SEC-01 PASS (SO_PEERCRED UID check): otheruser rejected even on 0666 socket: $(head -n 2 /tmp/otheruser-out2.txt | tr '\n' ' ')"
fi
chmod 0600 "$SOCK_PATH"
chmod 0700 "$SOCK_DIR"

# Test 3c: otheruser MUST NOT be able to read deziro's private state/index files
if sudo -u otheruser cat "$SEC_ROOT/portable/engine-state/engine_state.json" >/dev/null 2>&1; then
  echo "AC-SEC-01 VIOLATION: otheruser read deziro's engine_state.json!"
  exit 1
else
  echo "AC-SEC-01 PASS (state file ACL): otheruser cannot read private engine-state"
fi

# Print live Linux daemon PSS & FD count
echo "Live Linux daemon /proc/$DAEMON_PID/smaps_rollup:"
grep -E '^(Pss|Rss|Private_Dirty|Private_Clean):' "/proc/$DAEMON_PID/smaps_rollup" || true
echo "Live Linux daemon Open FDs: $(ls -1 "/proc/$DAEMON_PID/fd" | wc -l)"

"$BIN_DIR/deziromenuctl" --no-start --portable "$SEC_ROOT/portable" --ipc "$SOCK_PATH" daemon stop --json >/dev/null
wait "$DAEMON_PID"
trap - EXIT

echo ""
echo "[Phase 4/4] Real Linux GTK 4.14+ Native GUI build (-tags mygo_nowebview), zero-WebKit check & Xvfb smoke..."
go build -tags mygo_nowebview -o "$BIN_DIR/deziromenu" ./cmd/deziromenu
echo "GUI binary built: $(ls -lh "$BIN_DIR/deziromenu")"
echo "GUI --version: $("$BIN_DIR/deziromenu" --version)"

echo "Checking ldd for ZERO WebKit/WebView linkage:"
if ldd "$BIN_DIR/deziromenu" 2>&1 | grep -iE 'webkit|webview'; then
  echo "AC-REL-03 VIOLATION: WebKit/WebView library linked into Linux native binary!"
  exit 1
else
  echo "AC-REL-03 PASS: Zero WebKit/WebView shared library linkage in ldd output"
fi

export BIN_DIR
timeout 15s python3 tests/docker/cli-replace.py
go build -tags mygo_nowebview -o "$BIN_DIR/transfer" ./tests/desktop/transfer
go build -tags mygo_nowebview -o "$BIN_DIR/workflow" ./tests/desktop/workflow
export GSK_RENDERER=cairo LIBGL_ALWAYS_SOFTWARE=1 GTK_A11Y=none
if [[ $TEST_DISPLAY != wayland ]]; then
  GDK_BACKEND=x11 DEZIROMENU_XVFB_TEST=1 xvfb-run -a go test -race -count=1 -tags mygo_nowebview ./cmd/deziromenu -run '^TestX11GlassWindowHint$'
  for pkg in linux taskbar; do
    DEZIROMENU_XVFB_TEST=1 xvfb-run -a -s "-screen 0 1280x960x24 -noreset" go test -race -count=3 -tags mygo_nowebview ./internal/desktop/"$pkg" -run '^TestX11'
  done
  XDG_SESSION_TYPE=x11 GDK_BACKEND=x11 dbus-run-session -- xvfb-run -a -s "-screen 0 1440x960x24 -noreset" bash tests/docker/desktop.sh
fi
if [[ $TEST_DISPLAY != x11 ]]; then
  XDG_SESSION_TYPE=wayland GDK_BACKEND=wayland dbus-run-session -- bash tests/docker/desktop.sh
  dbus-run-session -- xvfb-run -a -s "-screen 0 1800x1100x24 -noreset" bash tests/docker/wayland-transfer.sh
fi
echo "Linux verification passed ($TEST_PROFILE $TEST_DISPLAY)"
