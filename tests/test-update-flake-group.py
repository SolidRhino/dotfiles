#!/usr/bin/env python3
"""Test grouping and transitive lock isolation without fetching inputs."""
import copy
import importlib.util
import json
from pathlib import Path
import unittest


script = Path(__file__).resolve().parents[1] / "scripts" / "update-flake-group.py"
spec = importlib.util.spec_from_file_location("update_flake_group", script)
groups = importlib.util.module_from_spec(spec)
spec.loader.exec_module(groups)


def lock():
    names = [name for group in groups.GROUPS.values() for name in group]
    nodes = {
        "root": {"inputs": {name: name for name in names}},
        **{name: {"locked": {"rev": f"old-{name}"}} for name in names},
        "child": {"locked": {"rev": "old-child"}},
    }
    nodes["omp-nix"]["inputs"] = {"nixpkgs": ["nixpkgs"], "direct": "child"}
    return {"root": "root", "nodes": nodes}


class GroupTests(unittest.TestCase):
    def test_exact_coverage(self):
        actual = json.loads((script.parents[1] / "flake.lock").read_text())
        self.assertEqual(set(groups.selected("all", actual)), set(groups.root_inputs(actual)))
        self.assertEqual(groups.selected("omp", actual), ("omp-nix",))
        self.assertIn("nix4vscode", groups.selected("brew", actual))
        self.assertIn("flake-parts", groups.selected("foundation", actual))
        self.assertEqual(groups.selected("firefox", actual), ("firefox-darwin", "betterfox"))
        self.assertNotIn("firefox-darwin", groups.selected("brew", actual))
        self.assertNotIn("betterfox", groups.selected("brew", actual))

    def test_future_root_requires_explicit_group(self):
        before = lock()
        before["nodes"]["root"]["inputs"]["new-tool"] = "new-tool"
        with self.assertRaisesRegex(ValueError, "missing=.*new-tool"):
            groups.selected("foundation", before)

    def test_selected_change_and_followers(self):
        before = lock()
        after = copy.deepcopy(before)
        after["nodes"]["nixpkgs"]["locked"]["rev"] = "new-nixpkgs"
        groups.verify("foundation", before, after)
        with self.assertRaisesRegex(ValueError, "Unselected input changed: nixpkgs"):
            groups.verify("omp", before, after)
        groups.verify("all", before, after)

    def test_flake_parts_is_foundation_only(self):
        before = lock()
        after = copy.deepcopy(before)
        after["nodes"]["flake-parts"]["locked"]["rev"] = "new-flake-parts"
        groups.verify("foundation", before, after)
        for group in ("brew", "firefox", "omp", "claude"):
            with self.assertRaisesRegex(ValueError, "Unselected input changed: flake-parts"):
                groups.verify(group, before, after)

    def test_transitive_drift(self):
        before = lock()
        after = copy.deepcopy(before)
        after["nodes"]["child"]["locked"]["rev"] = "new-child"
        with self.assertRaisesRegex(ValueError, "Unselected input changed: omp-nix"):
            groups.verify("brew", before, after)
        groups.verify("omp", before, after)

    def test_firefox_pair_is_isolated_from_brew_and_foundation(self):
        before = lock()
        after = copy.deepcopy(before)
        for name in groups.selected("firefox", before):
            after["nodes"][name]["locked"]["rev"] = f"new-{name}"
        groups.verify("firefox", before, after)
        for other_group in ("brew", "foundation"):
            with self.assertRaisesRegex(ValueError, "Unselected input changed: betterfox"):
                groups.verify(other_group, before, after)
        after["nodes"]["brew-tap-core"]["locked"]["rev"] = "new-brew-tap-core"
        with self.assertRaisesRegex(ValueError, "Unselected input changed: brew-tap-core"):
            groups.verify("firefox", before, after)

    def test_node_rename_is_not_an_update(self):
        before = lock()
        after = copy.deepcopy(before)
        after["nodes"]["renamed"] = after["nodes"].pop("child")
        after["nodes"]["omp-nix"]["inputs"]["direct"] = "renamed"
        groups.verify("claude", before, after)

    def test_follows_rewire_is_an_update(self):
        before = lock()
        after = copy.deepcopy(before)
        after["nodes"]["omp-nix"]["inputs"]["nixpkgs"] = ["home-manager"]
        with self.assertRaisesRegex(ValueError, "Unselected input changed: omp-nix"):
            groups.verify("foundation", before, after)


if __name__ == "__main__":
    unittest.main()
