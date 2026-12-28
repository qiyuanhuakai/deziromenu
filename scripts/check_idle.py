"""Measure a portable, non-elevated directory index with the release binaries."""

import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
import uuid


def wait_until(probe, timeout=60):
    start = time.monotonic()
    while True:
        value = probe()
        if value:
            return value
        if time.monotonic() - start > timeout:
            raise TimeoutError(probe.__name__)
        time.sleep(0.05)


def measure(options, work):
    suffix = ".exe" if os.name == "nt" else ""
    daemon = options.bin_dir / ("deziromenud" + suffix)
    cli = options.bin_dir / ("deziromenuctl" + suffix)
    address = (r"\\.\pipe\deziromenu-check-" + uuid.uuid4().hex
               if os.name == "nt" else work / "index.sock")
    flags = ["--portable", work / "data", "--ipc", address]
    root = work / "corpus"
    # Keep the historical comparison fixture available. The small profile
    # uses the same 100 text documents plus 28 names under a nested path.
    counts = (100, 28) if options.small else (100,) * 200
    for i, count in enumerate(counts):
        d = root / f"d{i:03d}"
        if options.small and i == 1:
            d /= "示例 目录"
        d.mkdir(parents=True)
        for j in range(count):
            (d / f"test_doc_{j:04d}.txt").write_bytes(b"hello world")

    def ctl(*args, optional=False):
        result = subprocess.run([cli, "--no-start", *flags, "--json", *args],
                                capture_output=True, timeout=20)
        if args[0] == "search" and result.returncode == 1:
            return {"items": []}
        if result.returncode:
            if optional:
                return None
            raise RuntimeError((result.stdout + result.stderr)[-1000:])
        return json.loads(result.stdout or b"{}")

    def ready():
        info = ctl("index", "status")["statuses"][0]
        if info["state"] != "Ready" or info["stage"] != "ready":
            return None
        if options.content and info["counts"]["extracted"] < 100:
            return None
        return info

    def sample():
        processes = ctl("diagnostics")["processes"]
        data = {p["role"]: p for p in processes}
        if data["deziromenud"]["pid"] != proc.pid:
            raise RuntimeError("Unexpected daemon")
        if os.name == "nt" and "seekfs.walk" not in data:
            raise RuntimeError("Missing ordinary seekfs service")
        return data

    def hits(scope, query):
        return (ctl("search", "--scope", scope, "--query", query) or {}).get("items")

    for first in (True, False):
        if not first:
            folder = "d001" if options.small else "d145"
            (root / folder / "offline-change.txt").write_bytes(b"new")
        start = time.monotonic()
        proc = subprocess.Popen([daemon, "serve", "--foreground", "--owner", "daemon", *flags])
        try:
            def online():
                if proc.poll() is not None:
                    raise RuntimeError(f"Daemon exited with {proc.returncode}")
                return ctl("diagnostics", optional=True)

            wait_until(online, 15)
            if first:
                extra = ["--content", "--content-include", root / "d000"] if options.content else []
                start = time.monotonic()
                ctl("sources", "add", "--mode", "directory_walk", *extra, root)
            status = wait_until(ready)
            elapsed = time.monotonic() - start
            print("build" if first else "restart", f"ready={elapsed:.3f}s",
                  f"indexed={status['counts']['indexed']}", flush=True)
            if not hits("files", "test_doc_0001"):
                raise RuntimeError("Missing name matches")
            if options.content and not hits("content", "hello"):
                raise RuntimeError("Missing document matches")
            if not first:
                wait_until(lambda: hits("files", "offline-change"))
                print(f"offline change visible after {time.monotonic() - start:.3f}s")
                continue
            time.sleep(2)
            before = sample()
            time.sleep(options.seconds)
            after = sample()
            if before.keys() != after.keys():
                raise RuntimeError("Service set changed during idle measurement")
            for role, data in after.items():
                prev = before[role]
                if prev["pid"] != data["pid"]:
                    raise RuntimeError(f"{role} restarted during idle measurement")
                cpu = data["cpu_time_ms"] - prev["cpu_time_ms"]
                print(role, f"pid={data['pid']}", f"cpu={cpu}ms/{options.seconds}s",
                      f"start_rss={prev['working_set_bytes'] / 2**20:.2f}MiB",
                      f"rss={data['working_set_bytes'] / 2**20:.2f}MiB",
                      f"private={data['private_bytes'] / 2**20:.2f}MiB", flush=True)
        finally:
            if proc.poll() is None:
                try:
                    ctl("daemon", "stop", optional=True)
                    proc.wait(timeout=5)
                finally:
                    if proc.poll() is None:
                        proc.kill()
                        proc.wait()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("bin_dir", type=Path, help="directory containing the packaged executables")
    parser.add_argument("--small", action="store_true", help="use 128 test files instead of the historical 20,000")
    parser.add_argument("--content", action="store_true", help="index text in d000 (100 files)")
    parser.add_argument("--seconds", type=int, default=30, help="idle interval (default 30 s)")
    opts = parser.parse_args()
    if opts.seconds < 1:
        parser.error("--seconds must be positive")
    opts.bin_dir = opts.bin_dir.resolve(strict=True)
    with tempfile.TemporaryDirectory(prefix="dzm-check-") as tmp:
        measure(opts, Path(tmp))
