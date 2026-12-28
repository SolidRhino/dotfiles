#!/usr/bin/env python3
"""Select an exhaustive, non-overlapping set of direct flake inputs per update."""
import argparse
import json
from pathlib import Path
import sys


GROUPS = {
    "foundation": ("nixpkgs", "flake-parts", "home-manager", "nix-darwin", "nixvim"),
    "brew": (
        "nix-homebrew",
        "brew-tap-core",
        "brew-tap-cask",
        "brew-tap-pvetui",
        "brew-tap-snip",
        "brew-tap-fuse-t",
        "brew-tap-rar",
        "brew-tap-setapp",
        "brew-tap-flux-markdown",
        "nix4vscode",
    ),
    # Browser security updates must not wait for unrelated Homebrew inputs.
    # Keep both sources together; the Firefox module asserts matching ESR majors.
    "firefox": ("firefox-darwin", "betterfox"),
    "omp": ("omp-nix",),
    "claude": ("claude-code-nix",),
}


def root_inputs(lock):
    return lock["nodes"][lock["root"]]["inputs"]


def selected(group, lock):
    configured = [name for names in GROUPS.values() for name in names]
    actual = set(root_inputs(lock))
    if len(configured) != len(set(configured)):
        raise ValueError("An input belongs to multiple update groups")
    if set(configured) != actual:
        raise ValueError(
            "Update groups must cover every root input exactly once; "
            f"missing={sorted(actual - set(configured))}; "
            f"unknown={sorted(set(configured) - actual)}"
        )
    return tuple(configured) if group == "all" else GROUPS[group]


def snapshot(lock, ref, ancestors=()):
    # Lock node IDs can change after a selected update. Compare actual content
    # instead of IDs, but preserve follows paths without traversing them:
    # updating a shared root such as nixpkgs intentionally affects followers.
    if isinstance(ref, list):
        return {"follows": ref}
    if ref in ancestors:
        raise ValueError(f"Cyclic lock input: {ref}")
    node = lock["nodes"][ref]
    return {
        **{key: value for key, value in node.items() if key != "inputs"},
        "inputs": {
            name: snapshot(lock, child, (*ancestors, ref))
            for name, child in node.get("inputs", {}).items()
        },
    }


def verify(group, before, after):
    allowed = set(selected(group, before))
    selected(group, after)
    old = root_inputs(before)
    new = root_inputs(after)
    for name in sorted(set(old) - allowed):
        if snapshot(before, old[name]) != snapshot(after, new[name]):
            raise ValueError(f"Unselected input changed: {name}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("inputs", "verify"))
    parser.add_argument("group", choices=(*GROUPS, "all"))
    parser.add_argument("before", type=Path)
    parser.add_argument("after", type=Path, nargs="?")
    args = parser.parse_args()
    before = json.loads(args.before.read_text())
    if args.command == "inputs":
        print("\n".join(selected(args.group, before)))
    elif args.after is None:
        parser.error("verify requires the candidate lockfile")
    else:
        verify(args.group, before, json.loads(args.after.read_text()))


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, OSError) as exc:
        sys.exit(f"Flake update group: {exc}")
