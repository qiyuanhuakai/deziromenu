"""Verify clean stdio and lifetime on package replacement, using a private copy."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import sys
import time

def stdio(tmp):
    base = Path(tmp)
    cli = base / "deziromenuctl"
    shutil.copy2(Path(os.environ["BIN_DIR"]) / cli.name, cli)
    p = subprocess.Popen([cli, "--portable", base / "unused", "mcp"],
                         stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                         stderr=subprocess.PIPE, text=True, encoding="utf8")
    try:
        def send(method, args, seq=None):
            req = {"jsonrpc": "2.0", "method": method, "params": args}
            if seq is not None:
                req["id"] = seq
            print(json.dumps(req), file=p.stdin, flush=True)
            if seq is not None:
                response = json.loads(p.stdout.readline())
                assert response["id"] == seq
                return response["result"]

        hello = send("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                                   "clientInfo": {"name": "client", "version": "1"}}, 1)
        assert hello["serverInfo"]["name"] == "deziromenu"
        send("notifications/initialized", {})
        tools = send("tools/list", {}, 2)["tools"]
        assert {t["name"] for t in tools} == {"get_version", "get_capabilities"}
        assert not (base / "unused").exists()
        cli.rename(base / "old")
        assert p.wait(timeout=4) != 0
        print("MCP clean stdio, minimal permissions, exit on package replacement OK")
    finally:
        if p.poll() is None:
            p.kill()
        p.wait()

# No IPC shutdown request here. Exercise the OS notification the actual
# daemon and tray use for a dpkg/rpm transaction, in a private directory.
def replace(name, args, probe, expected=0):
    with tempfile.TemporaryDirectory() as tmp:
        base = Path(tmp)
        exe = base / name
        source = Path(os.environ["BIN_DIR"]) / name
        shutil.copy2(source, exe)
        profile = base / "data"
        cli = [Path(os.environ["BIN_DIR"]) / "deziromenuctl", "--no-start", "--portable", profile]
        proc = subprocess.Popen([exe, *args, profile] if probe else [exe, *args],
                                stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        try:
            if probe:
                for _ in range(80):
                    assert proc.poll() is None, proc.returncode
                    if subprocess.run([*cli, *probe], capture_output=True, timeout=2).returncode == 0:
                        break
                    time.sleep(0.05)
                else:
                    raise RuntimeError(f"unavailable {name}")
            else:
                proc.stdin.write(b"example\\n")
                proc.stdin.flush()
                time.sleep(0.25)
            # Replacing an unrelated program in the same installation
            # must not close the launcher or lose an active query.
            other = base / "unrelated"
            other.touch()
            other.rename(base / "old")
            shutil.copy2(source, base / "replacement")
            time.sleep(0.12)
            assert proc.poll() is None
            os.replace(base / "replacement", exe)
            assert proc.wait(timeout=7) == expected, proc.returncode
            if probe:
                assert subprocess.run([*cli, *probe], capture_output=True, timeout=2).returncode != 0
            else:
                assert not proc.stdout.read()
            print(name, args[0], "exited on atomic package replacement")
        finally:
            if proc.poll() is None:
                proc.kill()
            proc.wait()


if "desktop" in sys.argv:
    replace("deziromenu", ["--no-daemon", "--background", "--portable-dir"], ["commands", "list"])
else:
    with tempfile.TemporaryDirectory() as tmp:
        stdio(tmp)
    replace("deziromenud", ["serve", "--portable"], ["index", "status"])
    replace("deziromenu", ["--dmenu"], None, expected=3)
