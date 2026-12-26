"""Short X11 launcher check for a verified amd64 DEB in the offline test image.

Run under a fresh xvfb-run and D-Bus session. Memory and CPU are observations,
never pass thresholds. The menu must reopen twice without any index or worker.
"""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
from tempfile import TemporaryDirectory
import time


def run(*args):
    return subprocess.run(
        args, capture_output=True, text=True, timeout=12, check=True
    ).stdout


def snapshot(menu):
    assert menu.poll() is None, "launcher exited unexpectedly"
    proc = Path("/proc") / str(menu.pid)
    memory = {}
    graphics = 0
    driver = False
    for line in (proc / "smaps").read_text().splitlines():
        if re.match(r"^[0-9a-f]+-", line):
            driver = any(
                lib in line for lib in ("libLLVM", "libgallium", "swrast", "vulkan_lvp")
            )
        elif line.startswith(("Rss:", "Pss:", "Private_Clean:", "Private_Dirty:")):
            field, value, _ = line.split()
            memory[field] = memory.get(field, 0) + int(value)
            if driver and field == "Rss:":
                graphics += int(value)
    # The command name between parentheses can contain whitespace.
    stat = (proc / "stat").read_text().rsplit(")", 1)[1].split()
    io = dict(line.split(": ") for line in (proc / "io").read_text().splitlines())
    print(
        f"RSS {memory['Rss:'] / 1024:.2f} MiB, PSS {memory['Pss:'] / 1024:.2f} MiB, "
        f"private {(memory['Private_Clean:'] + memory['Private_Dirty:']) / 1024:.2f} MiB, "
        f"LLVM/Mesa {graphics / 1024:.2f} MiB, threads {stat[17]}"
    )
    return (
        int(stat[11]) + int(stat[12]),
        int(stat[7]),
        int(stat[9]),
        int(io["read_bytes"]),
        int(io["write_bytes"]),
    )


def visible(menu):
    # X11 can destroy an animation or decoration window between QueryTree
    # and the geometry request. Retry just that transient error, with the
    # original launcher still alive. Never treat a failed query as hidden.
    for attempt in range(5):
        try:
            return query_visible(menu)
        except subprocess.CalledProcessError as exc:
            if (
                menu.poll() is not None
                or attempt == 4
                or "BadWindow" not in (exc.stderr or "")
            ):
                raise
            time.sleep(0.04)


def query_visible(menu):
    result = subprocess.run(
        ["xdotool", "search", "--onlyvisible", "--pid", str(menu.pid)],
        capture_output=True,
        text=True,
        timeout=3,
    )
    if result.stderr or result.returncode not in (0, 1):
        raise subprocess.CalledProcessError(
            result.returncode, result.args, result.stdout, result.stderr
        )
    for window in result.stdout.split():
        geom = dict(
            line.split("=", 1)
            for line in run(
                "xdotool", "getwindowgeometry", "--shell", window
            ).splitlines()
            if "=" in line
        )
        if int(geom["WIDTH"]) > 260 and int(geom["HEIGHT"]) > 150:
            return True
    return False


def activate(menu, args, show):
    run(*args, "--launchpad", *([] if show else ["--toggle"]))
    deadline = time.monotonic() + 6
    while time.monotonic() < deadline:
        assert menu.poll() is None, "launcher exited during activation"
        if visible(menu) == show:
            return
        time.sleep(0.05)
    raise RuntimeError(f"launcher did not reach visible={show}")


def exercise(root, profile, version, mode):
    print("Testing", version, mode)
    profile.mkdir()
    (profile / "config").mkdir()
    (profile / "config/config.toml").write_text(
        f'schema_version = 1\nsetup_complete = true\nperformance_mode = "{mode}"\n'
    )
    app = root / "deziromenu"
    args = [app, "--no-daemon", "--portable-dir", profile]
    ctl = [root / "deziromenuctl", "--portable", profile, "--json"]
    menu = subprocess.Popen([*args, "--background"], stdin=subprocess.DEVNULL)
    try:
        time.sleep(3)
        assert not visible(menu)
        reply = json.loads(run(*ctl, "commands", "invoke", "core.version"))
        assert reply["outcome"]["text"] == "DeziroMenu v" + version
        print("Before first activation")
        snapshot(menu)
        for cycle in range(2):
            activate(menu, args, True)
            time.sleep(1)
            print("Visible", cycle + 1)
            snapshot(menu)
            activate(menu, args, False)
            time.sleep(4)
            print("Hidden +4s")
            start = snapshot(menu)
            time.sleep(6)
            print("Hidden +10s")
            end = snapshot(menu)
            ticks, minor, major, reads, writes = (b - a for a, b in zip(start, end))
            print(
                f"Idle CPU {1000 * ticks / os.sysconf('SC_CLK_TCK'):.1f} ms, "
                f"minor/major faults {minor}/{major}, disk read/write bytes {reads}/{writes}"
            )
            assert not visible(menu)
            parents = run("ps", "-o", "ppid=", "-u", "1050").split()
            assert str(menu.pid) not in parents, "unexpected child of idle launcher"
    finally:
        if menu.poll() is None:
            try:
                run(app, "--quit-installation", app, "--portable-dir", profile)
                assert menu.wait(10) == 0
            finally:
                if menu.poll() is None:
                    menu.terminate()
                    menu.wait(5)
    print("PASS", mode, "two hide/reopen cycles and exit")


def main():
    if (
        not __debug__
        or not Path("/.dockerenv").exists()
        or os.getuid() != 1050
        or os.environ.get("DEZIROMENU_DISTRIBUTION_TEST") != "1"
    ):
        raise SystemExit("Use the isolated Linux test container as deziro")
    parser = argparse.ArgumentParser()
    parser.add_argument(
        "--force-cairo",
        action="store_true",
        help="compare with the desktop smoke test override",
    )
    options = parser.parse_args()
    version = os.environ["CUR"]
    assert re.fullmatch(r"0\.(?:2|3)\.0(?:-(?:alpha|beta|rc)\.[1-9]\d*)?", version)
    deb = Path("/new") / f"deziromenu_{version}_amd64.deb"
    with deb.open("rb") as data:
        digest = hashlib.file_digest(data, "sha256").hexdigest()
    assert (
        f"{digest}  {deb.name}"
        in (deb.parent / "SHA256SUMS.txt").read_text().splitlines()
    )
    with TemporaryDirectory() as temp:
        home = Path(temp)
        os.environ.update(
            HOME=temp,
            XDG_RUNTIME_DIR=temp,
            XDG_CONFIG_HOME=str(home / "config"),
            XDG_CACHE_HOME=str(home / "cache"),
            XDG_SESSION_TYPE="x11",
            GDK_BACKEND="x11",
            LIBGL_ALWAYS_SOFTWARE="1",
            GTK_A11Y="none",
        )
        for name in ("GSK_RENDERER", "GDK_DEBUG", "GDK_DISABLE", "MYGO_GPU"):
            os.environ.pop(name, None)
        if options.force_cairo:
            os.environ["GSK_RENDERER"] = "cairo"
        print("GSK_RENDERER", os.environ.get("GSK_RENDERER", "auto"))
        run("dpkg-deb", "-x", deb, home / "package")
        root = home / "package/usr/bin"
        info = json.loads(run(root / "deziromenuctl", "--json", "version"))
        assert (info["app_version"], info["arch"]) == (version, "amd64")
        wm = subprocess.Popen(
            ["openbox"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL
        )
        try:
            time.sleep(0.3)
            assert wm.poll() is None
            for mode in ("balanced", "low"):
                exercise(root, home / mode, version, mode)
        finally:
            wm.terminate()
            wm.wait(5)


if __name__ == "__main__":
    main()
