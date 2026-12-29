#!/usr/bin/env python3
"""Offline tests of the trusted Go dependency update workflow's boundaries."""

import base64
import copy
import importlib.util
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch


SCRIPT = Path(__file__).resolve().parents[1] / ".github/scripts/go-vendor-hash.py"
SPEC = importlib.util.spec_from_file_location("go_vendor_hash", SCRIPT)
MOD = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MOD)
REPO = "owner/repo"
SHA = "a" * 40
HASH = "sha256-" + base64.b64encode(b"\x01" * 32).decode()
ORIGINAL_HASH = "sha256-" + base64.b64encode(b"\x02" * 32).decode()
PACKAGE = ('{ pkgs }: pkgs.buildGoModule {\n  vendorHash = "' + ORIGINAL_HASH + '";\n}\n').encode()
DRV = "/nix/store/" + "a" * 32 + "-dotfiles-0.1.0-go-modules.drv"
LOG = (
    f"error: hash mismatch in fixed-output derivation '{DRV}':\n"
    f"         specified: {MOD.FAKE_HASH}\n"
    f"            got:    {HASH}\n"
)
FILES = [{"filename": "tui/go.mod", "status": "modified"}, {"filename": "tui/go.sum", "status": "modified"}]
PR = {
    "number": 5,
    "state": "open",
    "draft": False,
    "changed_files": 2,
    "user": {"login": "dependabot[bot]", "type": "Bot", "id": MOD.DEPENDABOT_ID},
    "head": {"repo": {"full_name": REPO}, "sha": SHA, "ref": "dependabot/go_modules/tui/safe-update"},
    "base": {"repo": {"full_name": REPO}, "ref": "main"},
}


class HashTests(unittest.TestCase):
    def test_hash_replacement_only_changes_value(self):
        output = MOD.replace_hash(PACKAGE, HASH)
        self.assertEqual(output, PACKAGE.replace(ORIGINAL_HASH.encode(), HASH.encode()))
        self.assertEqual(MOD.replace_hash(PACKAGE, ORIGINAL_HASH), PACKAGE)

    def test_invalid_hashes_and_package_shapes(self):
        for value in (None, "sha256-abc", HASH[:-2] + "B=", HASH + "\n", '"; injected'):
            with self.subTest(value=value), self.assertRaises(ValueError):
                MOD.replace_hash(PACKAGE, value)
        for source in (b"", PACKAGE + PACKAGE, PACKAGE.replace(ORIGINAL_HASH.encode(), b"invalid")):
            with self.subTest(source=source), self.assertRaises(ValueError):
                MOD.replace_hash(source, HASH)

    def test_exact_hash_mismatch(self):
        self.assertEqual(MOD.extracted_hash("warning: dirty tree\n" + LOG, DRV), HASH)
        for log in (
            "network error",
            LOG.replace(DRV, DRV.replace("dotfiles", "other-package")),
            LOG.replace(MOD.FAKE_HASH, ORIGINAL_HASH),
            LOG + LOG,
            LOG.replace(HASH, MOD.FAKE_HASH),
            LOG.replace(HASH, "invalid"),
        ):
            with self.subTest(log=log), self.assertRaises(ValueError):
                MOD.extracted_hash(log, DRV)


class CandidateTests(unittest.TestCase):
    def test_accepts_exact_go_update(self):
        self.assertEqual(MOD.candidate(PR, REPO), {"pr": 5, "head": SHA})

    def test_rejects_other_prs_and_wrong_id(self):
        variants = [
            ("state", "closed"), ("draft", True), ("number", 0), ("number", True),
            ("user.login", "other"), ("user.id", 123), ("user.type", "User"),
            ("head.repo.full_name", "other/fork"), ("head.repo", None),
            ("head.sha", "bad!"), ("head.ref", "main"), ("head.ref", "dependabot/github_actions/test"),
            ("head.ref", "dependabot/go_modules/another/module"), ("base.ref", "release"),
            ("base.repo.full_name", "elsewhere/repo"),
        ]
        for dotted, value in variants:
            item = copy.deepcopy(PR)
            target = item
            parts = dotted.split(".")
            for key in parts[:-1]:
                target = target[key]
            target[parts[-1]] = value
            with self.subTest(field=dotted, value=value):
                self.assertIsNone(MOD.candidate(item, REPO))

    def test_rejects_unexpected_files(self):
        self.assertTrue(MOD.allowed_files(FILES, 2))
        for files, count in (
            ([], 0), (FILES, 3), (FILES[:1], 2), ([FILES[0], FILES[0]], 2),
            ([{"filename": "tui/go.mod", "status": "added"}], 1),
            ([{"filename": "tui/go.mod", "status": "removed"}], 1),
            ([{"filename": "tui/go.mod", "status": "renamed", "previous_filename": "evil"}], 1),
            ([{"filename": "tui/main.go", "status": "modified"}], 1),
            ([{"filename": MOD.PACKAGE, "status": "modified"}], 1),
            ([{"filename": ".github/workflows/check.yml", "status": "modified"}], 1),
        ):
            with self.subTest(files=files, count=count):
                self.assertFalse(MOD.allowed_files(files, count))

    def test_checks_current_head_and_full_diff(self):
        with patch.object(MOD, "api", return_value=PR), patch.object(MOD, "pages", return_value=FILES):
            self.assertEqual(MOD.eligible(REPO, 5, SHA), PR["head"]["ref"])
            self.assertIsNone(MOD.eligible(REPO, 5, "b" * 40))
        with patch.object(MOD, "api", return_value=PR), patch.object(MOD, "pages", return_value=FILES[:1]):
            self.assertIsNone(MOD.eligible(REPO, 5, SHA))


class RefreshTests(unittest.TestCase):
    def fixture(self, path):
        for item in MOD.GO_FILES | {MOD.PACKAGE}:
            file = path / item
            file.parent.mkdir(parents=True, exist_ok=True)
            file.write_bytes(PACKAGE if item == MOD.PACKAGE else b"example")
        return path / MOD.PACKAGE

    def test_refresh_validates_package_and_restores_file(self):
        with tempfile.TemporaryDirectory() as work:
            path = Path(work)
            package = self.fixture(path)
            def run_nix(cwd, command, *args, **kwargs):
                if command == "eval":
                    self.assertIn(MOD.FAKE_HASH.encode(), package.read_bytes())
                    return subprocess.CompletedProcess([], 0, stdout=DRV, stderr="")
                if args[-1] == ".#dotfiles.goModules":
                    self.assertIn(MOD.FAKE_HASH.encode(), package.read_bytes())
                    return subprocess.CompletedProcess([], 1, stdout="", stderr=LOG)
                self.assertEqual(args[-1], ".#dotfiles")
                self.assertEqual(package.read_bytes(), MOD.replace_hash(PACKAGE, HASH))
                return subprocess.CompletedProcess([], 0, stdout="", stderr="")
            with patch.object(MOD, "git", side_effect=[SHA, "", MOD.PACKAGE, ""]), patch.object(MOD, "nix", side_effect=run_nix) as calls:
                self.assertEqual(MOD.refresh(path, SHA), HASH)
                self.assertEqual(calls.call_count, 3)
            self.assertEqual(package.read_bytes(), PACKAGE)

    def test_failed_build_restores_and_never_returns_hash(self):
        with tempfile.TemporaryDirectory() as work:
            path = Path(work)
            package = self.fixture(path)
            with patch.object(MOD, "git", side_effect=[SHA, ""]), patch.object(MOD, "nix", side_effect=[
                subprocess.CompletedProcess([], 0, stdout=DRV, stderr=""),
                subprocess.CompletedProcess([], 1, stdout="", stderr=LOG),
                subprocess.CalledProcessError(1, "nix"),
            ]):
                with self.assertRaises(subprocess.CalledProcessError):
                    MOD.refresh(path, SHA)
            self.assertEqual(package.read_bytes(), PACKAGE)

    def test_wrong_head_and_symlink_refused(self):
        with tempfile.TemporaryDirectory() as work:
            path = Path(work)
            package = self.fixture(path)
            with patch.object(MOD, "git", return_value="b" * 40), self.assertRaises(ValueError):
                MOD.refresh(path, SHA)
            package.unlink()
            package.symlink_to(path / "tui/go.mod")
            with patch.object(MOD, "git", side_effect=[SHA, ""]), self.assertRaises(ValueError):
                MOD.refresh(path, SHA)


class PublishTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.result = Path(self.temp.name) / "result.json"
        self.result.write_text(json.dumps({"pr": 5, "head": SHA, "hash": HASH}))
        self.contents = {"type": "file", "encoding": "base64", "content": base64.b64encode(PACKAGE).decode()}

    def test_commit_atomic_and_only_literal_hash(self):
        with patch.object(MOD, "eligible", return_value=PR["head"]["ref"]), patch.object(MOD, "api", side_effect=[
            self.contents,
            {"data": {"createCommitOnBranch": {"commit": {"oid": "b" * 40}}}},
        ]) as api:
            MOD.publish(REPO, 5, SHA, self.result)
            self.assertEqual(api.call_count, 2)
            endpoint, = api.call_args.args
            self.assertEqual(endpoint, "graphql")
            payload = api.call_args.kwargs["payload"]["variables"]["input"]
            self.assertEqual(payload["expectedHeadOid"], SHA)
            self.assertEqual(payload["branch"], {"repositoryNameWithOwner": REPO, "branchName": PR["head"]["ref"]})
            additions = payload["fileChanges"]["additions"]
            self.assertEqual(len(additions), 1)
            self.assertEqual(additions[0]["path"], MOD.PACKAGE)
            self.assertEqual(base64.b64decode(additions[0]["contents"]), MOD.replace_hash(PACKAGE, HASH))

    def test_no_write_when_head_changed_or_hash_already_matches(self):
        with patch.object(MOD, "eligible", return_value=None), patch.object(MOD, "api") as api:
            MOD.publish(REPO, 5, SHA, self.result)
            api.assert_not_called()
        self.contents["content"] = base64.b64encode(MOD.replace_hash(PACKAGE, HASH)).decode()
        with patch.object(MOD, "eligible", return_value=PR["head"]["ref"]), patch.object(MOD, "api", return_value=self.contents) as api:
            MOD.publish(REPO, 5, SHA, self.result)
            self.assertEqual(api.call_count, 1)

    def test_untrusted_or_stale_artifact_refused(self):
        for result in (
            {"pr": 6, "head": SHA, "hash": HASH},
            {"pr": 5, "head": "b" * 40, "hash": HASH},
            {"pr": 5, "head": SHA, "hash": MOD.FAKE_HASH},
            {"pr": 5, "head": SHA, "hash": HASH, "unexpected": "file"},
            {"pr": 5, "head": SHA, "hash": "\n" + HASH},
        ):
            self.result.write_text(json.dumps(result))
            with self.subTest(result=result), patch.object(MOD, "api") as api, self.assertRaises(ValueError):
                MOD.publish(REPO, 5, SHA, self.result)
                api.assert_not_called()

    def test_compare_and_swap_error_never_retries(self):
        with patch.object(MOD, "eligible", return_value=PR["head"]["ref"]), patch.object(MOD, "api", side_effect=[self.contents, subprocess.CalledProcessError(1, "gh")]) as api:
            with self.assertRaises(subprocess.CalledProcessError):
                MOD.publish(REPO, 5, SHA, self.result)
            self.assertEqual(api.call_count, 2)


if __name__ == "__main__":
    unittest.main()
