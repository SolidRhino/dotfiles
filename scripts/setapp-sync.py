#!/usr/bin/env python3
"""Preview and reconcile the declared Setapp apps, never other Mac apps.

The plan is created as the logged-in user before nh runs, then revalidated
after activation. No Setapp command is run by the read-only preview.
"""
import argparse
import json
import os
from pathlib import Path
import pwd
import subprocess
import sys
import time


def names(items):
    result = {}
    if not isinstance(items, list):
        raise ValueError("Setapp declaration must be a JSON array")
    for name in items:
        if (
            not isinstance(name, str)
            or not name
            or name != name.strip()
            or name.startswith("-")
            or "/" in name
            or any(ord(char) < 32 or ord(char) == 127 for char in name)
        ):
            raise ValueError(f"Invalid Setapp app name: {name!r}")
        key = name.casefold()
        if key in result:
            raise ValueError(f"Duplicate Setapp app name: {name}")
        result[key] = name
    return result


def inventory(applications, home):
    installed = []
    for directory in (applications / "Setapp", home / "Applications/Setapp"):
        if directory.is_symlink():
            raise ValueError(f"Refusing a symlinked Setapp directory: {directory}")
        try:
            entries = list(directory.iterdir())
        except FileNotFoundError:
            continue
        for entry in entries:
            if entry.suffix == ".app":
                if entry.is_symlink() or not entry.is_dir():
                    raise ValueError(f"Unexpected Setapp application entry: {entry}")
                installed.append(entry.stem)
    return names(installed)


def plan(args):
    desired = names(json.loads(args.apps_json))
    home = Path.home()
    app = next(
        (
            path
            for path in (args.applications / "Setapp.app", home / "Applications/Setapp.app")
            if path.is_dir()
        ),
        None,
    )
    if app is None:
        return {"ready": False, "reason": "Setapp is not installed"}
    database = home / "Library/Application Support/Setapp/Default/Databases/Apps.sqlite"
    if not database.is_file():
        return {"ready": False, "reason": "Open Setapp and sign in first"}
    if os.getuid() == 0 or pwd.getpwuid(os.getuid()).pw_name != args.user:
        raise ValueError("Run just switch as the configured macOS user, not root")
    installed = inventory(args.applications, home)
    return {
        "ready": True,
        "app": str(app),
        "installed": sorted(installed),
        "install": [desired[key] for key in sorted(desired.keys() - installed.keys())],
        "remove": [installed[key] for key in sorted(installed.keys() - desired.keys())],
    }


def apply(args, approved):
    if not approved["ready"]:
        print("Setapp: skipped (" + approved["reason"] + "); re-run switch after signing in.")
        return
    if plan(args) != approved:
        raise ValueError("Setapp inventory changed after preview; run just diff again")
    if not approved["install"] and not approved["remove"]:
        print("Setapp: declared apps already match")
        return
    if not args.cli.is_file() or not os.access(args.cli, os.X_OK):
        raise ValueError("setapp-cli missing after Homebrew activation")
    # Keep the exact approved inventory. In particular, never call a broad
    # bundle cleanup against a newly changed live app list.
    expected = set(approved["installed"])
    home = Path.home()

    def actual():
        return set(inventory(args.applications, home))

    def verify():
        current = plan(args)
        if actual() != expected or not current["ready"] or current["app"] != approved["app"]:
            raise ValueError("Setapp inventory or sign-in state changed; run just diff again")

    def change(verb, name):
        verify()
        # Single-app operations propagate errors, unlike bundle install/cleanup,
        # and --replace is deliberately never used.
        subprocess.run(
            [str(args.cli), verb, "--setapp-path", approved["app"], name],
            check=True,
            stdin=subprocess.DEVNULL,
        )
        key = name.casefold()
        if verb == "install":
            expected.add(key)
        else:
            expected.remove(key)
        # Verify the filesystem, not just the CLI exit code.
        for _ in range(30):
            if actual() == expected:
                return
            time.sleep(1)
        raise ValueError(f"Setapp {verb} did not reach expected inventory: {name}")

    # Never remove any existing app if installing a declared app fails.
    for app in approved["install"]:
        change("install", app)
    for app in approved["remove"]:
        change("remove", app)
    verify()
    print("Setapp: declared apps reconciled")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("plan", "apply"))
    parser.add_argument("apps_json", help="Evaluated homebrew.setappApps JSON array")
    parser.add_argument("--user", required=True)
    parser.add_argument("--applications", type=Path, default=Path("/Applications"))
    parser.add_argument("--cli", type=Path, default=Path("/opt/homebrew/bin/setapp-cli"))
    args = parser.parse_args()
    try:
        if args.mode == "plan":
            print(json.dumps(plan(args)))
        else:
            apply(args, json.load(sys.stdin))
    except (OSError, ValueError, KeyError, subprocess.CalledProcessError) as error:
        print(f"Setapp: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
