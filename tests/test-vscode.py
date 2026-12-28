#!/usr/bin/env python3
"""Exercise the reconciliation logic with fake VS Code, never the active profile."""
import importlib.util
import json
from pathlib import Path
import plistlib
import tempfile
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("vscode_sync", Path(__file__).resolve().parents[1] / "scripts" / "vscode-sync.py")
sync = importlib.util.module_from_spec(spec)
spec.loader.exec_module(sync)
PIN = "/nix/store/" + "a" * 32 + "-keep.vsix"
MANIFEST = {
    "editorVersion": "1.151.1",
    "extensions": [{"id": "test.keep", "version": "2.0.0", "vsix": PIN}],
}


class ReconcileTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.cli = Path(self.temp.name) / "code"
        self.cli.touch()
        self.cli.chmod(0o700)

    def test_inventory_and_plan(self):
        current = sync.parse_inventory(["Test.Keep@1.0.0", "test.extra@1.0.0"])
        plan = sync.plan(MANIFEST, current)
        self.assertEqual(plan["install"], [{"id": "test.keep", "from": "1.0.0", "to": "2.0.0"}])
        self.assertEqual(plan["remove"], ["test.extra"])
        with self.assertRaises(ValueError):
            sync.parse_inventory(["not an inventory"])
        with self.assertRaises(ValueError):
            sync.parse_inventory(["test.keep@1.0.0", "Test.Keep@2.0.0"])

    def test_doctor_is_read_only_and_reports_version_and_inventory_drift(self):
        root = Path(self.temp.name) / "extensions"
        root.mkdir()
        (root / "extensions.json").write_text(json.dumps([
            {"identifier": {"id": "test.keep"}, "version": "1.0.0"},
            {"identifier": {"id": "test.extra"}, "version": "1.0.0"},
        ]))
        contents = Path(self.temp.name) / "Visual Studio Code.app" / "Contents"
        binary = contents / "Resources" / "app" / "bin" / "code"
        binary.parent.mkdir(parents=True)
        binary.touch()
        binary.chmod(0o700)
        with (contents / "Info.plist").open("wb") as file:
            plistlib.dump({"CFBundleShortVersionString": "1.150.1"}, file)
        cli = Path(self.temp.name) / "brew-code"
        cli.symlink_to(binary)
        with patch.object(sync.subprocess, "check_output") as check_output, \
                patch.object(sync.subprocess, "run") as run:
            report = sync.doctor(MANIFEST, cli, root)
            self.assertEqual(report["editor"], {"expected": "1.151.1", "actual": "1.150.1"})
            self.assertEqual(report["install"], [{"id": "test.keep", "from": "1.0.0", "to": "2.0.0"}])
            self.assertEqual(report["remove"], ["test.extra"])
            check_output.assert_not_called()
            run.assert_not_called()
            absent = sync.doctor(MANIFEST, cli.parent / "missing", cli.parent / "missing-extensions")
            self.assertIsNone(absent["editor"]["actual"])
            self.assertEqual(absent["install"], [{"id": "test.keep", "from": None, "to": "2.0.0"}])

    def test_doctor_refuses_unindexed_inventory(self):
        root = Path(self.temp.name) / "extensions"
        root.mkdir()
        (root / "test.extra-1.0.0").mkdir()
        with self.assertRaisesRegex(ValueError, "without an inventory"):
            sync.doctor(MANIFEST, self.cli.parent / "missing", root)

    def test_install_before_remove(self):
        before = {"test.keep": "1.0.0", "test.extra": "1.0.0"}
        after = {"test.keep": "2.0.0", "test.extra": "1.0.0"}
        final = {"test.keep": "2.0.0"}
        with patch.object(sync, "installed", side_effect=[before, after, final, final]), \
                patch.object(sync, "verify_archives"), patch.object(sync.subprocess, "run") as run:
            sync.apply(MANIFEST, sync.plan(MANIFEST, before), self.cli)
            self.assertEqual(run.call_args_list[0].args[0],
                             [self.cli, "--force", "--do-not-include-pack-dependencies", "--install-extension", PIN])
            self.assertEqual(run.call_args_list[1].args[0], [self.cli, "--uninstall-extension", "test.extra"])

    def test_no_removal_on_failed_install_or_inventory_drift(self):
        before = {"test.keep": "1.0.0", "test.extra": "1.0.0"}
        approved = sync.plan(MANIFEST, before)
        with patch.object(sync, "installed", return_value={"test.keep": "1.0.0"}), \
                patch.object(sync.subprocess, "run") as run:
            with self.assertRaisesRegex(ValueError, "changed after preview"):
                sync.apply(MANIFEST, approved, self.cli)
            run.assert_not_called()
        with patch.object(sync, "installed", return_value=before), \
                patch.object(sync, "verify_archives"), patch.object(sync.subprocess, "run") as run:
            with self.assertRaisesRegex(ValueError, "did not install"):
                sync.apply(MANIFEST, approved, self.cli)
            self.assertEqual(run.call_count, 1)


if __name__ == "__main__":
    unittest.main()
