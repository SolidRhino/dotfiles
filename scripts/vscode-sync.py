#!/usr/bin/env python3
"""Reconcile the default local VS Code profile with pinned, writable VSIX installs."""
import argparse
import json
import os
from pathlib import Path
import plistlib
import pwd
import re
import subprocess
import sys
import zipfile


ID = re.compile(r"[a-z0-9][a-z0-9-]*\.[a-z0-9][a-z0-9-]*")
VERSION = re.compile(r"[0-9]+(?:\.[0-9]+)+(?:[-+][a-zA-Z0-9.-]+)?")
STORE = re.compile(r"/nix/store/[a-z0-9]{32}-[^/]+\.vsix")


def validate_id(value):
    if not isinstance(value, str) or not ID.fullmatch(value.lower()):
        raise ValueError(f"Invalid extension ID: {value!r}")
    return value.lower()


def validate_version(value):
    if not isinstance(value, str) or not VERSION.fullmatch(value):
        raise ValueError(f"Invalid extension version: {value!r}")
    return value


def desired(manifest):
    validate_version(manifest["editorVersion"])
    result = {}
    for entry in manifest["extensions"]:
        key = validate_id(entry["id"])
        version = validate_version(entry["version"])
        path = entry["vsix"]
        if key in result or not isinstance(path, str) or not STORE.fullmatch(path):
            raise ValueError(f"Duplicate ID or invalid VSIX store path: {key}")
        result[key] = {"version": version, "vsix": path}
    return result


def parse_inventory(lines):
    result = {}
    for line in lines:
        key, sep, version = line.strip().partition("@")
        if not sep or validate_id(key) in result:
            raise ValueError(f"Unexpected extension inventory: {line!r}")
        result[validate_id(key)] = validate_version(version)
    return result


def installed(cli):
    if cli.is_file() and os.access(cli, os.X_OK):
        output = subprocess.check_output(
            [cli, "--list-extensions", "--show-versions"], text=True
        )
        return parse_inventory(output.splitlines())
    # First activation may install the Homebrew cask. Preserve any previous
    # local inventory even if the application is not currently installed.
    return local_inventory(Path.home() / ".vscode" / "extensions")


def local_inventory(root):
    # Doctor reads the default local profile's index without launching VS Code.
    # The CLI is authoritative before applying changes.
    index = root / "extensions.json"
    if index.is_file():
        return parse_inventory(
            f"{item['identifier']['id']}@{item['version']}"
            for item in json.loads(index.read_text())
        )
    if root.exists() and any(root.iterdir()):
        raise ValueError("VS Code extension directory exists without an inventory; open VS Code first.")
    return {}


def plan(manifest, current):
    wanted = desired(manifest)
    return {
        "installed": current,
        "install": [
            {"id": key, "from": current.get(key), "to": entry["version"]}
            for key, entry in sorted(wanted.items())
            if current.get(key) != entry["version"]
        ],
        "remove": sorted(current.keys() - wanted.keys()),
    }


def editor_version(cli):
    if not cli.is_file() or not os.access(cli, os.X_OK):
        return None
    # Homebrew's executable is a symlink to the signed application bundle.
    # Read its build metadata instead of starting the editor during doctor.
    contents = cli.resolve().parent.parent.parent.parent
    if contents.name != "Contents":
        raise ValueError("VS Code CLI does not resolve to an application bundle.")
    with (contents / "Info.plist").open("rb") as plist:
        return validate_version(plistlib.load(plist)["CFBundleShortVersionString"])


def doctor(manifest, cli, root):
    return {
        **plan(manifest, local_inventory(root)),
        "editor": {
            "expected": manifest["editorVersion"],
            "actual": editor_version(cli),
        },
    }


def verify_archives(manifest):
    wanted = desired(manifest)
    for key, entry in wanted.items():
        with zipfile.ZipFile(entry["vsix"]) as archive:
            package = json.loads(archive.read("extension/package.json"))
        if (validate_id(f"{package['publisher']}.{package['name']}") != key
                or package["version"] != entry["version"]):
            raise ValueError(f"VSIX identity mismatch for {key}")
        for dependency in package.get("extensionDependencies", []) + package.get("extensionPack", []):
            dep = validate_id(dependency)
            if dep not in wanted and not dep.startswith("vscode."):
                raise ValueError(f"{key} requires undeclared extension {dep}")


def apply(manifest, approved, cli):
    if not cli.is_file() or not os.access(cli, os.X_OK):
        raise ValueError("VS Code CLI missing after Homebrew activation.")
    current = installed(cli)
    if plan(manifest, current) != approved:
        raise ValueError("VS Code extension inventory changed after preview; run just diff again.")
    wanted = desired(manifest)
    expected = {key: entry["version"] for key, entry in wanted.items()}
    verify_archives(manifest)
    if approved["install"]:
        args = [cli, "--force", "--do-not-include-pack-dependencies"]
        for entry in approved["install"]:
            args += ["--install-extension", wanted[entry["id"]]["vsix"]]
        subprocess.run(args, check=True)
    after = installed(cli)
    if any(after.get(key) != ver for key, ver in expected.items()):
        raise ValueError("VS Code did not install every pinned version; no undeclared extensions removed.")
    if set(after) - set(expected) != set(approved["remove"]):
        raise ValueError("Extension inventory drifted during installation; no undeclared extensions removed.")
    for key in approved["remove"]:
        if key not in after:
            continue
        subprocess.run([cli, "--uninstall-extension", key], check=True)
        after = installed(cli)
        if any(after.get(k) != v for k, v in expected.items()):
            raise ValueError("Removing an extension affected a declared dependency; stop and run just diff.")
        if set(after) - set(expected) - set(approved["remove"]):
            raise ValueError("Unexpected extensions appeared; stop and run just diff.")
    if installed(cli) != expected:
        raise ValueError("VS Code extension inventory does not match the declaration.")
    print("VS Code pinned extensions match.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("plan", "apply", "check", "doctor"))
    parser.add_argument("manifest", help="Evaluated manifest JSON")
    parser.add_argument("--cli", type=Path)
    parser.add_argument("--user")
    args = parser.parse_args()
    manifest = json.loads(args.manifest)
    if args.mode == "check":
        verify_archives(manifest)
        return
    if not args.cli or args.user != pwd.getpwuid(os.getuid()).pw_name:
        raise ValueError("VS Code reconciliation must run as the configured user, not root.")
    if args.mode == "doctor":
        print(json.dumps(doctor(manifest, args.cli, Path.home() / ".vscode" / "extensions")))
    elif args.mode == "plan":
        print(json.dumps(plan(manifest, installed(args.cli))))
    else:
        apply(manifest, json.load(sys.stdin), args.cli)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, OSError, subprocess.SubprocessError, zipfile.BadZipFile) as exc:
        sys.exit(f"VS Code sync: {exc}")
