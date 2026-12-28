#!/usr/bin/env python3
"""Exercise real Setapp planning/reconciliation with an inert CLI fixture."""
import json
import os
from pathlib import Path
import pwd
import subprocess
import sys
import tempfile

SCRIPT = Path(__file__).resolve().parents[1] / "scripts" / "setapp-sync.py"
with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    home = root / "home"
    home.mkdir()
    applications = root / "Applications"
    applications.mkdir()
    cli = root / "setapp-cli"
    log = root / "log"
    cli.write_text(f"#!{sys.executable}\n" + """import os, pathlib, sys
root = pathlib.Path(os.environ["FIXTURE_APPS"])
verb, name = sys.argv[1], sys.argv[-1]
assert sys.argv[2] == "--setapp-path"
assert "--replace" not in sys.argv
with open(os.environ["FIXTURE_LOG"], "a") as log:
    print(verb + " " + name, file=log)
if os.environ.get("FIXTURE_FAIL") == verb:
    sys.exit(1)
target = root / "Setapp" / (name + ".app")
if verb == "install":
    target.mkdir()
elif verb == "remove":
    target.rmdir()
else:
    sys.exit(2)
""")
    cli.chmod(0o755)
    env = dict(os.environ, HOME=str(home), FIXTURE_APPS=str(applications), FIXTURE_LOG=str(log))
    cmd = [
        sys.executable, str(SCRIPT), "plan", json.dumps(["Keep", "Needed App"]),
        "--user", pwd.getpwuid(os.getuid()).pw_name,
        "--applications", str(applications), "--cli", str(cli),
    ]

    def plan():
        return json.loads(subprocess.check_output(cmd, env=env, text=True))

    def apply(approved, success=True, **extra):
        apply_cmd = cmd.copy()
        apply_cmd[2] = "apply"
        result = subprocess.run(
            apply_cmd, env=dict(env, **extra),
            input=json.dumps(approved), text=True, capture_output=True,
        )
        assert (result.returncode == 0) == success, result.stdout + result.stderr

    assert not plan()["ready"]
    apply(plan())
    assert not log.exists()
    (applications / "Setapp.app").mkdir()
    assert not plan()["ready"]
    db = home / "Library/Application Support/Setapp/Default/Databases/Apps.sqlite"
    db.parent.mkdir(parents=True)
    db.touch()
    installed = applications / "Setapp"
    installed.mkdir()
    for name in ("Keep", "Extra"):
        (installed / (name + ".app")).mkdir()
    unrelated = applications / "Extra.app"
    unrelated.mkdir()
    approved = plan()
    assert approved["install"] == ["Needed App"]
    assert approved["remove"] == ["Extra"]
    assert not log.exists(), "preview must be read-only"
    (installed / "New.app").mkdir()
    apply(approved, success=False)
    assert not log.exists(), "inventory drift must refuse before calling CLI"
    (installed / "New.app").rmdir()
    apply(approved, success=False, FIXTURE_FAIL="install")
    assert log.read_text() == "install Needed App\n"
    assert (installed / "Extra.app").exists(), "failed install must not remove apps"
    apply(approved)
    assert log.read_text().splitlines()[-2:] == ["install Needed App", "remove Extra"]
    assert unrelated.exists(), "standalone apps are not managed"
    assert not plan()["install"] and not plan()["remove"]
    apply(plan())  # idempotent
    # Malformed declarations fail closed rather than becoming an empty list.
    for bad in ("", "null", '["Keep", "keep"]', '["--replace"]'):
        cmd[3] = bad
        assert subprocess.run(cmd, env=env, capture_output=True).returncode != 0
    cmd[3] = "[]"
    assert sorted(plan()["remove"]) == ["Keep", "Needed App"]
    apply(plan())
    assert unrelated.exists()
    assert not list(installed.iterdir())
print("Setapp absent/signed-out, read-only plans, drift, failed install, exact cleanup and idempotence verified")
