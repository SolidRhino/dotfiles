#!/usr/bin/env python3
"""Resolve stable PromptShelf releases against the actual pinned Nix fetchers."""

import argparse
import base64
import json
from pathlib import Path
import re
import subprocess
import sys

UPSTREAM = "ETSoftwareStudio/promptshelf"
PINS = Path("nix/promptshelf-pins.json")
VERSION = r"(?:0|[1-9][0-9]{0,8})\.(?:0|[1-9][0-9]{0,8})\.(?:0|[1-9][0-9]{0,8})"
HASH_FIELDS = ("macosHash", "sourceHash", "cargoHash", "pnpmHash")
FETCHERS = {"sourceHash": "src", "cargoHash": "cargoDeps", "pnpmHash": "pnpmDeps"}
FAKE_HASH = "sha256-" + "A" * 43 + "="
NIX_FLAGS = ["--no-update-lock-file", "--no-write-lock-file"]
NATIVE_SYSTEMS = ("x86_64-linux", "aarch64-linux", "aarch64-darwin")


def version_parts(version):
    if not isinstance(version, str) or not re.fullmatch(VERSION, version):
        raise ValueError("Expected an exact stable semantic version")
    return tuple(map(int, version.split(".")))


def checked_hash(value):
    if not isinstance(value, str) or not re.fullmatch(r"sha256-[A-Za-z0-9+/]{43}=", value):
        raise ValueError("Expected a SHA-256 SRI digest")
    raw = base64.b64decode(value[7:], validate=True)
    if len(raw) != 32 or base64.b64encode(raw).decode() != value[7:]:
        raise ValueError("Expected canonical SHA-256 base64")
    if value == FAKE_HASH:
        raise ValueError("Refusing an unresolved digest")
    return value


def checked_pins(pins):
    if set(pins) != {"version", *HASH_FIELDS}:
        raise ValueError("Unexpected pin fields")
    version_parts(pins["version"])
    return {"version": pins["version"], **{key: checked_hash(pins[key]) for key in HASH_FIELDS}}


def stable_asset(release):
    if release.get("draft") is not False or release.get("prerelease") is not False:
        raise ValueError("Release is not published and stable")
    tag = release.get("tag_name")
    if not isinstance(tag, str) or not tag.startswith("v"):
        raise ValueError("Expected an exact vX.Y.Z release tag")
    version = tag[1:]
    version_parts(version)
    name = f"PromptShelf-v{version}-macos-universal.app.tar.gz"
    assets = [asset for asset in release.get("assets", []) if asset.get("name") == name]
    if len(assets) != 1:
        raise ValueError("Expected exactly one universal macOS app archive")
    asset = assets[0]
    url = f"https://github.com/{UPSTREAM}/releases/download/{tag}/{name}"
    if asset.get("browser_download_url") != url or asset.get("state") != "uploaded":
        raise ValueError("Unexpected or incomplete release asset")
    digest = asset.get("digest")
    if not isinstance(digest, str) or not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
        raise ValueError("Release asset has no valid SHA-256 digest")
    sri = checked_hash("sha256-" + base64.b64encode(bytes.fromhex(digest[7:])).decode())
    return version, sri


def discover(current, release):
    current = checked_pins(current)
    version, digest = stable_asset(release)
    if version_parts(version) < version_parts(current["version"]):
        raise ValueError("Latest upstream release is older than our pin")
    if version == current["version"] and digest != current["macosHash"]:
        raise ValueError("An existing release asset changed; manual review required")
    return {"changed": version != current["version"], "version": version, "macosHash": digest}


def selected_pins(current, release, candidate):
    selected = discover(current, release)
    candidate = checked_pins(candidate)
    if not selected["changed"] or any(candidate[k] != selected[k] for k in ("version", "macosHash")):
        raise ValueError("Candidate is not the selected new stable release")
    return candidate


def nix_output(*args):
    return subprocess.check_output(["nix", *args], text=True)


def fixed_output_drv(graph):
    # Nix's versioned derivation JSON keys are store basenames.
    if not isinstance(graph.get("derivations"), dict):
        raise ValueError("Unsupported Nix derivation format")
    matches = [
        f"/nix/store/{name}"
        for name, drv in graph["derivations"].items()
        if drv.get("outputs", {}).get("out", {}).get("hash") == FAKE_HASH
    ]
    if len(matches) != 1 or not re.fullmatch(r"/nix/store/[a-z0-9]{32}-[A-Za-z0-9.+_-]+\.drv", matches[0]):
        raise ValueError("Expected exactly one unresolved fixed-output derivation")
    return matches[0]


def mismatch_hash(stderr, drv):
    # Accept only the explicit mismatch for our exact fake-hash derivation.
    pattern = (rf"(?m)^error: hash mismatch in fixed-output derivation '{re.escape(drv)}':\s*\n"
               rf"[ \t]+specified:[ \t]+{re.escape(FAKE_HASH)}\s*\n[ \t]+got:[ \t]+(sha256-[A-Za-z0-9+/]{{43}}=)[ \t]*$")
    matches = re.findall(pattern, stderr)
    if len(matches) != 1:
        raise ValueError(f"No unambiguous hash mismatch for {Path(drv).name}")
    return checked_hash(matches[0])


def resolve_hash(pins, field):
    # Evaluate the real package fetcher, not a separately maintained Cargo/pnpm recipe.
    attr = FETCHERS[field]
    pins_json = json.dumps(json.dumps(pins))
    expr = (
        'let f = builtins.getFlake (toString ./.); '
        'pkgs = import f.inputs.nixpkgs { system = builtins.currentSystem; }; '
        f'p = pkgs.callPackage ./nix/promptshelf-linux.nix {{ pins = builtins.fromJSON {pins_json}; }}; '
        f'in p.{attr}.drvPath'
    )
    drv = nix_output("eval", "--impure", "--raw", *NIX_FLAGS, "--expr", expr).strip()
    graph = json.loads(nix_output("derivation", "show", "--recursive", drv))
    unresolved = fixed_output_drv(graph)
    result = subprocess.run(
        ["nix", "build", "--no-link", *NIX_FLAGS, "--log-format", "raw", f"{unresolved}^out"],
        text=True, capture_output=True, check=False,
    )
    if result.returncode == 0:
        raise ValueError("Fake hash unexpectedly built successfully")
    try:
        return mismatch_hash(result.stderr, unresolved)
    except ValueError:
        # Keep actionable download errors without treating arbitrary log lines
        # as workflow commands or digests.
        for line in result.stderr.splitlines()[-12:]:
            print(f"Nix: {line}", file=sys.stderr)
        raise


def resolve(version, macos_hash):
    version_parts(version)
    candidate = {"version": version, "macosHash": checked_hash(macos_hash),
                 **dict.fromkeys(FETCHERS, FAKE_HASH)}
    for field in FETCHERS:
        print(f"Resolving {field} for {version}", file=sys.stderr)
        candidate[field] = resolve_hash(candidate, field)
    return checked_pins(candidate)


def read_json(path):
    def no_duplicates(pairs):
        result = {}
        for key, value in pairs:
            if key in result:
                raise ValueError("Duplicate JSON key")
            result[key] = value
        return result
    return json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=no_duplicates)


def verify_attestations(directory, tree, attempt):
    if not re.fullmatch(r"[0-9a-f]{40}", tree) or not re.fullmatch(r"[1-9][0-9]*", attempt):
        raise ValueError("Invalid candidate tree or run attempt")
    expected = {f"promptshelf-validated-{attempt}-{system}": system for system in NATIVE_SYSTEMS}
    if {entry.name for entry in directory.iterdir()} != set(expected):
        raise ValueError("Expected exactly one current-attempt attestation for each native platform")
    for name, system in expected.items():
        artifact = directory / name
        path = artifact / "attestation.json"
        if (artifact.is_symlink() or not artifact.is_dir()
                or set(artifact.iterdir()) != {path} or path.is_symlink() or not path.is_file()):
            raise ValueError(f"Invalid native attestation artifact for {system}")
        if read_json(path) != {"system": system, "tree": tree, "attempt": attempt}:
            raise ValueError(f"Native validation attestation mismatch for {system}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    for name in ("inspect", "resolve", "verify-current", "apply"):
        command = sub.add_parser(name)
        command.add_argument("release", type=Path)
        if name == "apply":
            command.add_argument("candidate", type=Path)
    verify = sub.add_parser("verify-attestations")
    verify.add_argument("directory", type=Path)
    verify.add_argument("tree")
    verify.add_argument("attempt")
    args = parser.parse_args()
    try:
        if args.command == "verify-attestations":
            verify_attestations(args.directory, args.tree, args.attempt)
            return
        current = checked_pins(read_json(PINS))
        release = read_json(args.release)
        selected = discover(current, release)
        if args.command == "inspect":
            result = selected
        elif args.command == "apply":
            result = selected_pins(current, release, read_json(args.candidate))
            PINS.write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
        else:
            if args.command == "resolve" and not selected["changed"]:
                raise ValueError("No newer release to resolve")
            if args.command == "verify-current" and selected["changed"]:
                raise ValueError("Current release is not the latest")
            result = resolve(selected["version"], selected["macosHash"])
            if args.command == "verify-current" and result != current:
                raise ValueError("Resolved current hashes differ from the pinned hashes")
        print(json.dumps(result, separators=(",", ":")))
    except (ValueError, KeyError, TypeError, OSError, subprocess.CalledProcessError) as error:
        parser.exit(1, f"PromptShelf update refused: {error}\n")


if __name__ == "__main__":
    main()
