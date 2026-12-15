"""Install/check synthetic v0.1.10 state in a disposable test profile.

Fixtures were written with v0.1.10 (00a296e) persistence.SaveConfig,
SaveAppsState and HistoryStore.RecordQuery. Only refresh the query time to
avoid exercising history expiration instead of migration.
"""
import datetime
import json
from pathlib import Path
import shutil
import sys
import tomllib


def load(path):
    return json.loads(path.read_text(encoding="utf8"))


def seed(profile):
    fixture = Path(__file__).with_name("v0.1.10")
    for name in ("config", "state"):
        (profile / name).mkdir(parents=True, exist_ok=False)
    shutil.copyfile(fixture / "config.toml", profile / "config/config.toml")
    shutil.copyfile(fixture / "apps_state.json", profile / "state/apps_state.json")
    data = load(fixture / "history_state.json")
    now = datetime.datetime.now(datetime.timezone.utc).isoformat()
    data["queries"][0]["last_used_at"] = now
    (profile / "state/history_state.json").write_text(json.dumps(data), encoding="utf8")


def verify(profile):
    cfg = tomllib.loads((profile / "config/config.toml").read_text(encoding="utf8"))
    assert cfg["schema_version"] == 1
    assert cfg["startup"]["search_hotkey"]["combo"] == "Ctrl+Alt+F8"
    assert cfg["startup"]["launchpad_hotkey"]["threshold_ms"] == 425
    assert cfg["appearance"]["opacity"] == 0.31
    assert cfg["low_memory"]["idle_seconds"] == 37
    assert not cfg["low_memory"]["trim_engine_memory_on_hide"]
    assert not cfg["startup"].get("allow_snippet_paste")
    apps = load(profile / "state/apps_state.json")
    assert apps["overrides"]["b"]["alias"] == "编辑器"
    assert apps["overrides"]["a"]["hidden"] and apps["overrides"]["b"]["pinned"]
    assert [apps["overrides"][i]["order"] for i in ("b", "a")] == [1, 2]
    assert apps["folders"][0]["app_ids"] == ["b", "c"] and apps["folders"][0]["size"] == "2x2"
    hist = load(profile / "state/history_state.json")
    assert hist["history_epoch"] == 1 and any(q["raw_query"] == "旧版记录" for q in hist["queries"])


if __name__ == "__main__":
    operation, root = sys.argv[1:]
    if operation not in ("seed", "verify") or not __debug__:
        raise SystemExit("Use seed or verify with Python 3.11+ assertions enabled")
    if operation == "seed":
        seed(Path(root))
    verify(Path(root))
    print("Legacy app order, folder, history, shortcuts and idle policy OK")
