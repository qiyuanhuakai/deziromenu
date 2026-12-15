"""Verify clean stdio and lifetime on package replacement, using a private copy."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

with tempfile.TemporaryDirectory() as tmp:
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
