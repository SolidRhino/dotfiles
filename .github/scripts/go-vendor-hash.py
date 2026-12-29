#!/usr/bin/env python3
"""Refresh only the Nix Go vendor hash of an exact Dependabot candidate.

The read-only build job runs dependency code. The writer never checks out or
executes the candidate and commits a single generated file using GitHub's
expectedHeadOid compare-and-swap. No part of this script merges a PR.
"""

import argparse
import base64
import json
import os
from pathlib import Path
import re
import subprocess
import sys


PACKAGE = "nix/dotfiles-manager.nix"
GO_FILES = {"tui/go.mod", "tui/go.sum"}
DEPENDABOT_ID = 49699333
SHA = re.compile(r"[0-9a-f]{40}")
HASH = re.compile(r"sha256-[A-Za-z0-9+/]{43}=")
HASH_LINE = re.compile(rb'(?m)^([ \t]*vendorHash = ")([^"\r\n]+)(";[ \t]*)$')
FAKE_HASH = "sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
COMMIT = """mutation($input: CreateCommitOnBranchInput!) {
  createCommitOnBranch(input: $input) { commit { oid } }
}"""


def valid_hash(value):
    if not isinstance(value, str) or not HASH.fullmatch(value):
        return False
    try:
        raw = base64.b64decode(value[7:], validate=True)
    except ValueError:
        return False
    return len(raw) == 32 and base64.b64encode(raw).decode() == value[7:]


def replace_hash(source, value):
    if not valid_hash(value):
        raise ValueError("Invalid SRI SHA-256 vendor hash")
    matches = list(HASH_LINE.finditer(source))
    if len(matches) != 1 or not valid_hash(matches[0].group(2).decode()):
        raise ValueError("Expected exactly one literal vendorHash")
    match = matches[0]
    return source[:match.start(2)] + value.encode() + source[match.end(2):]


def extracted_hash(log, drv):
    # The fake hash must fail in the exact Go modules fixed-output derivation.
    # Never accept a hash from an unrelated dependency, or a partial error.
    pattern = (
        r"(?m)^error: hash mismatch in fixed-output derivation '"
        + re.escape(drv)
        + r"':\n[ \t]+specified: " + re.escape(FAKE_HASH)
        + r"\n[ \t]+got:[ \t]+(sha256-[A-Za-z0-9+/]{43}=)[ \t]*$"
    )
    matches = re.findall(pattern, log)
    if log.count("hash mismatch in fixed-output derivation") != 1 or len(matches) != 1:
        raise ValueError("Expected exactly one hash mismatch for the selected Go modules derivation")
    if not valid_hash(matches[0]) or matches[0] == FAKE_HASH:
        raise ValueError("Invalid computed vendor hash")
    return matches[0]


def candidate(pr, repo):
    """Only Dependabot-owned, same-repository Go module PRs targeting main."""
    try:
        user = pr["user"]
        head = pr["head"]
        base = pr["base"]
        number = pr["number"]
        if (
            pr["state"] != "open"
            or pr["draft"] is not False
            or user["login"] != "dependabot[bot]"
            or user["id"] != DEPENDABOT_ID
            or user["type"] != "Bot"
            or head["repo"]["full_name"] != repo
            or base["repo"]["full_name"] != repo
            or base["ref"] != "main"
            or not head["ref"].startswith("dependabot/go_modules/tui/")
            or not SHA.fullmatch(head["sha"])
            or type(number) is not int
            or number < 1
        ):
            return None
        return {"pr": number, "head": head["sha"]}
    except (KeyError, TypeError, AttributeError):
        return None


def allowed_files(files, count):
    """Fail closed on unexpected, deleted, added, or renamed files."""
    if type(count) is not int or count < 1 or count > len(GO_FILES) or len(files) != count:
        return False
    paths = [file.get("filename") for file in files]
    return len(set(paths)) == count and set(paths) <= GO_FILES and all(
        file.get("status") == "modified" and not file.get("previous_filename")
        for file in files
    )


def api(*args, payload=None):
    command = ["gh", "api", *args]
    if payload is not None:
        command.extend(["--input", "-"])
    result = subprocess.run(
        command, input=json.dumps(payload) if payload is not None else None,
        text=True, capture_output=True, check=True,
    )
    return json.loads(result.stdout)


def pages(endpoint):
    result = api(endpoint, "--paginate", "--slurp")
    if not isinstance(result, list) or not all(isinstance(page, list) for page in result):
        raise ValueError("Unexpected paginated GitHub API response")
    return [item for page in result for item in page]


def eligible(repo, number, head):
    pr = api(f"repos/{repo}/pulls/{number}")
    if candidate(pr, repo) != {"pr": number, "head": head}:
        return None
    if type(pr.get("changed_files")) is not int or not 1 <= pr["changed_files"] <= len(GO_FILES):
        return None
    files = pages(f"repos/{repo}/pulls/{number}/files?per_page=100")
    if not allowed_files(files, pr.get("changed_files")):
        return None
    return pr["head"]["ref"]


def discover(repo):
    results = []
    for pr in pages(f"repos/{repo}/pulls?state=open&base=main&per_page=100"):
        item = candidate(pr, repo)
        if item and eligible(repo, item["pr"], item["head"]):
            results.append(item)
    return sorted(results, key=lambda item: item["pr"])


def nix(cwd, *args, check=True):
    # No GH_TOKEN or GITHUB_TOKEN during dependency evaluation/building.
    env = {key: value for key, value in os.environ.items() if key not in {"GH_TOKEN", "GITHUB_TOKEN"}}
    return subprocess.run(
        ["nix", *args], cwd=cwd, env=env, text=True, capture_output=True, check=check,
    )


def git(cwd, *args):
    return subprocess.check_output(["git", *args], cwd=cwd, text=True).strip()


def refresh(path, expected_head):
    """Calculate from the locked candidate and verify the actual package build."""
    if git(path, "rev-parse", "HEAD") != expected_head or git(path, "status", "--porcelain"):
        raise ValueError("Candidate checkout must be clean and match the exact PR head")
    for relative in GO_FILES | {PACKAGE}:
        file = path / relative
        if not file.is_file() or file.is_symlink():
            raise ValueError("Candidate package and Go manifests must be regular files")
    package = path / PACKAGE
    original = package.read_bytes()
    options = ("--no-update-lock-file", "--no-write-lock-file")
    try:
        package.write_bytes(replace_hash(original, FAKE_HASH))
        drv = nix(path, "eval", *options, "--raw", ".#dotfiles.goModules.drvPath").stdout.strip()
        if not re.fullmatch(r"/nix/store/[0-9a-z]{32}-[^/\r\n]+-go-modules\.drv", drv):
            raise ValueError("Unexpected Go modules derivation path")
        result = nix(path, "build", *options, "--no-link", ".#dotfiles.goModules", check=False)
        if result.returncode == 0:
            raise ValueError("Fake vendor hash unexpectedly built successfully")
        value = extracted_hash(result.stderr, drv)
        package.write_bytes(replace_hash(original, value))
        # Do not publish a merely guessed hash from an unsuccessful build.
        nix(path, "build", *options, "--no-link", ".#dotfiles")
        changes = git(path, "diff", "--name-only").splitlines()
        if changes not in ([], [PACKAGE]) or git(path, "diff", "--cached", "--name-only"):
            raise ValueError("Unexpected candidate changes during build")
        return value
    finally:
        package.write_bytes(original)


def load_artifact(path, number, head):
    if path.is_symlink() or not path.is_file() or path.stat().st_size > 512:
        raise ValueError("Invalid hash artifact file")
    result = json.loads(path.read_text())
    if (
        not isinstance(result, dict)
        or set(result) != {"pr", "head", "hash"}
        or type(result["pr"]) is not int
        or result["pr"] != number
        or result["head"] != head
        or not valid_hash(result["hash"])
        or result["hash"] == FAKE_HASH
    ):
        raise ValueError("Hash artifact does not match the selected candidate")
    return result["hash"]


def publish(repo, number, head, result):
    """Use data only, recheck scope, and atomically update the same branch."""
    value = load_artifact(result, number, head)
    branch = eligible(repo, number, head)
    if not branch:
        print("PR is no longer an eligible candidate; leaving it unchanged")
        return
    response = api(f"repos/{repo}/contents/{PACKAGE}?ref={head}")
    if response.get("type") != "file" or response.get("encoding") != "base64":
        raise ValueError("Expected a base64-encoded regular package file")
    encoded = response.get("content")
    if not isinstance(encoded, str) or len(encoded) > 65536:
        raise ValueError("Invalid package file content")
    original = base64.b64decode("".join(encoded.split()), validate=True)
    updated = replace_hash(original, value)
    if updated == original:
        print("The candidate already has the correct vendor hash")
        return
    payload = {
        "query": COMMIT,
        "variables": {"input": {
            "branch": {"repositoryNameWithOwner": repo, "branchName": branch},
            "expectedHeadOid": head,
            "message": {"headline": "chore(nix): refresh Go vendor hash"},
            "fileChanges": {"additions": [{
                "path": PACKAGE,
                "contents": base64.b64encode(updated).decode(),
            }]},
        }},
    }
    response = api("graphql", payload=payload)
    commit = response.get("data", {}).get("createCommitOnBranch", {}).get("commit", {}).get("oid")
    if not isinstance(commit, str) or not SHA.fullmatch(commit):
        raise ValueError("GitHub did not confirm the compare-and-swap commit")
    print(f"Updated PR #{number} at {commit[:12]}; review and approve native CI before merging.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    sub.add_parser("discover")
    for command in ("eligible", "refresh", "publish"):
        p = sub.add_parser(command)
        p.add_argument("--pr", type=int, required=True)
        p.add_argument("--head", required=True)
        if command == "refresh":
            p.add_argument("--checkout", required=True, type=Path)
        if command != "eligible":
            p.add_argument("--result", required=True, type=Path)
    args = parser.parse_args()
    if args.command == "discover":
        print(json.dumps(discover(os.environ["GITHUB_REPOSITORY"]), separators=(",", ":")))
        return
    if args.pr < 1 or not SHA.fullmatch(args.head):
        raise ValueError("Invalid PR number or head SHA")
    if args.command == "eligible":
        if not eligible(os.environ["GITHUB_REPOSITORY"], args.pr, args.head):
            raise ValueError("PR is no longer an eligible exact Go dependency candidate")
    elif args.command == "refresh":
        value = refresh(args.checkout, args.head)
        args.result.write_text(json.dumps({"pr": args.pr, "head": args.head, "hash": value}))
        print("Exact candidate package built successfully with refreshed vendor hash")
    else:
        publish(os.environ["GITHUB_REPOSITORY"], args.pr, args.head, args.result)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, OSError, subprocess.SubprocessError) as error:
        # Do not log dependency output, GitHub API responses, or artifact data.
        print(f"Go vendor hash update failed ({type(error).__name__}): "
              + (str(error) if isinstance(error, ValueError) and not isinstance(error, json.JSONDecodeError)
                 else "inspect the failed step and verify the candidate"), file=sys.stderr)
        sys.exit(1)
