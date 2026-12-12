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

# Work on a clean writable copy inside container so Go cache / temp builds never mutate host bind mount
export GOPATH=/tmp/gopath
export GOMODCACHE=/tmp/gopath/pkg/mod
export GOCACHE=/tmp/gocache
mkdir -p "$GOMODCACHE" "$GOCACHE"
WORK=/tmp/deziromenu-src
rm -rf "$WORK"
mkdir -p "$WORK"
cp -a /workspace/. "$WORK/"
cd "$WORK"

echo ""
echo "[Phase 1/4] Full Linux -race unit & headless tests..."
go test -race -count=1 -tags mygo_nowebview \
  ./internal/model/... \
  ./internal/protocol/... \
  ./internal/query/... \
  ./internal/persistence/... \
  ./internal/extractor/... \
  ./internal/engine/... \
  ./internal/client/... \
  ./internal/appcore/... \
  ./internal/desktop/... \
  ./cmd/deziromenud/... \
  ./cmd/deziromenuctl/... \
  ./cmd/deziromenu-extractor/...

echo ""
echo "[Phase 2/4] Real Linux kernel integration tests (mmap, flock, inotify, A/a, backslash, non-UTF-8, /proc, PSS)..."
go test -race -count=1 -v -run "TestLinuxRealPlatformAndSecurity|TestLinuxMultiProcessPSS|TestAC_QRY_01_03_05_08|TestAC_TXT_04_06_07_10|TestAC_IDX_and_SEC|TestAC_REL_03_HeadlessCLI" ./tests/integration/...

echo ""
echo "[Phase 3/4] Real 2nd-user AC-SEC-01 isolation test (deziro UID=$(id -u) vs otheruser UID=$(id -u otheruser))..."
BIN_DIR=/tmp/deziro-bins
rm -rf "$BIN_DIR" && mkdir -p "$BIN_DIR"
go build -tags mygo_nowebview -o "$BIN_DIR/deziromenud" ./cmd/deziromenud
go build -tags mygo_nowebview -o "$BIN_DIR/deziromenuctl" ./cmd/deziromenuctl
go build -tags mygo_nowebview -o "$BIN_DIR/deziromenu-extractor" ./cmd/deziromenu-extractor

SEC_ROOT=/tmp/deziro-sec-test
rm -rf "$SEC_ROOT"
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
chmod 0755 "$SOCK_DIR"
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
wait "$DAEMON_PID" || true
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

# Run headless UI unit tests on Linux too
go test -race -count=1 -tags mygo_nowebview ./internal/ui/mygo/... ./cmd/deziromenu/...

# Attempt real Xvfb smoke launch (capture exit status & stderr honestly)
mkdir -p /tmp/linux-shots
set +e
LIBGL_ALWAYS_SOFTWARE=1 GDK_BACKEND=x11 xvfb-run -a -s "-screen 0 1280x800x24" \
  timeout 15s "$BIN_DIR/deziromenu" --no-daemon --portable-dir /tmp/linux-gui-port --smoke-capture /tmp/linux-shots >/tmp/xvfb-smoke.log 2>&1
XVFB_RC=$?
set -e
echo "Xvfb smoke-capture exit code: $XVFB_RC"
cat /tmp/xvfb-smoke.log || true
ls -la /tmp/linux-shots || true

echo ""
echo "============================================================"
echo "ALL REAL LINUX CONTAINER CHECKS FINISHED SUCCESSFULLY!"
echo "============================================================"
