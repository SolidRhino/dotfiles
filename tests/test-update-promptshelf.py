#!/usr/bin/env python3
"""Offline regression tests for the stable-release pin updater."""

import base64
import importlib.util
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import textwrap
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location(
    "updater", Path(__file__).resolve().parents[1] / ".github/scripts/update-promptshelf.py"
)
updater = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(updater)


def sri(digest):
    return "sha256-" + base64.b64encode(bytes.fromhex(digest)).decode()


HEX = "11" * 32
CURRENT = {"version": "0.6.0", **dict.fromkeys(updater.HASH_FIELDS, sri(HEX))}
DRV = "/nix/store/" + "a" * 32 + "-promptshelf-vendor-staging.drv"


def release(version="0.7.0", digest="22" * 32):
    tag = f"v{version}"
    name = f"PromptShelf-v{version}-macos-universal.app.tar.gz"
    return {
        "tag_name": tag, "draft": False, "prerelease": False,
        "assets": [{
            "name": name, "browser_download_url": f"https://github.com/{updater.UPSTREAM}/releases/download/{tag}/{name}",
            "state": "uploaded", "digest": f"sha256:{digest}",
        }],
    }


class ReleaseTests(unittest.TestCase):
    def test_exact_manifest_candidate(self):
        selected = updater.discover(CURRENT, release())
        self.assertTrue(selected["changed"])
        candidate = {**CURRENT, "version": selected["version"], "macosHash": selected["macosHash"]}
        self.assertEqual(updater.selected_pins(CURRENT, release(), candidate), candidate)

    def test_noop(self):
        self.assertFalse(updater.discover(CURRENT, release("0.6.0", HEX))["changed"])

    def test_existing_asset_changed(self):
        with self.assertRaises(ValueError):
            updater.discover(CURRENT, release("0.6.0"))

    def test_downgrade(self):
        with self.assertRaises(ValueError):
            updater.discover(CURRENT, release("0.5.9"))

    def test_version_comparison(self):
        self.assertTrue(updater.discover(CURRENT, release("0.10.0"))["changed"])

    def test_invalid_assets(self):
        for mutate in (
            lambda r: r.update(draft=True),
            lambda r: r.update(prerelease=True),
            lambda r: r.update(tag_name="v0.7.0-rc.1"),
            lambda r: r.update(tag_name="v0.07.0"),
            lambda r: r.update(assets=[]),
            lambda r: r["assets"].append(r["assets"][0]),
            lambda r: r["assets"][0].update(browser_download_url="https://example.com/archive"),
            lambda r: r["assets"][0].update(state="new"),
            lambda r: r["assets"][0].update(digest=None),
            lambda r: r["assets"][0].update(digest="sha256:invalid"),
        ):
            with self.subTest(mutate=mutate), self.assertRaises(ValueError):
                value = release()
                mutate(value)
                updater.discover(CURRENT, value)

    def test_invalid_candidate(self):
        selected = updater.discover(CURRENT, release())
        candidate = {**CURRENT, "version": selected["version"], "macosHash": selected["macosHash"]}
        for change in (
            {"version": "0.6.0"}, {"version": "0.7.0\nmalicious"}, {"version": "0.8.0"},
            {"macosHash": sri(HEX)}, {"sourceHash": "sha256-invalid"},
            {"cargoHash": updater.FAKE_HASH}, {"pnpmHash": "sha256-" + "A" * 42 + "B="},
            {"extra": "field"},
        ):
            with self.subTest(change=change), self.assertRaises(ValueError):
                updater.selected_pins(CURRENT, release(), {**candidate, **change})
        with self.assertRaises(ValueError):
            updater.selected_pins(CURRENT, release("0.6.0", HEX), CURRENT)

    def test_duplicate_manifest_fields(self):
        with tempfile.TemporaryDirectory() as scratch:
            file = Path(scratch) / "pins.json"
            file.write_text('{"version":"0.6.0","version":"0.7.0"}')
            with self.assertRaises(ValueError):
                updater.read_json(file)


class ResolverTests(unittest.TestCase):
    def test_sequential_fetchers_use_resolved_source(self):
        def fake_resolve(pins, field):
            if field != "sourceHash":
                self.assertEqual(pins["sourceHash"], sri("33" * 32))
            return sri("33" * 32)
        with patch.object(updater, "resolve_hash", side_effect=fake_resolve) as resolver:
            result = updater.resolve("0.7.0", sri("22" * 32))
        self.assertEqual([call.args[1] for call in resolver.call_args_list],
                         ["sourceHash", "cargoHash", "pnpmHash"])
        self.assertEqual(result["pnpmHash"], sri("33" * 32))

    def test_select_exact_fixed_output(self):
        fake = {"outputs": {"out": {"hash": updater.FAKE_HASH}}}
        key = Path(DRV).name
        graph = {"derivations": {key: fake, "other.drv": {"outputs": {"out": {"hash": sri(HEX)}}}}}
        self.assertEqual(updater.fixed_output_drv(graph), DRV)
        for derivations in ({}, {key: fake, "other.drv": fake}, {"../invalid.drv": fake}):
            with self.subTest(derivations=derivations), self.assertRaises(ValueError):
                updater.fixed_output_drv({"derivations": derivations})

    def test_mismatch_requires_exact_derivation(self):
        log = (f"error: hash mismatch in fixed-output derivation '{DRV}':\n"
               f"         specified: {updater.FAKE_HASH}\n"
               f"            got:    {sri(HEX)}\n")
        self.assertEqual(updater.mismatch_hash(log, DRV), sri(HEX))
        for bad in (log + log, log.replace(DRV, "/nix/store/other.drv"),
                    log.replace(updater.FAKE_HASH, sri("22" * 32)), "error: connection reset"):
            with self.subTest(log=bad), self.assertRaises(ValueError):
                updater.mismatch_hash(bad, DRV)

    def test_real_manifest_has_only_canonical_pins(self):
        manifest = Path(__file__).resolve().parents[1] / updater.PINS
        pins = updater.read_json(manifest)
        self.assertEqual(updater.checked_pins(pins), pins)
        self.assertEqual(json.dumps(pins, indent=2) + "\n", manifest.read_text())


class AttestationTests(unittest.TestCase):
    TREE = "1" * 40
    ATTEMPT = "2"
    SYSTEMS = ("x86_64-linux", "aarch64-linux", "aarch64-darwin")

    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.root = Path(scratch.name) / "promptshelf-validation"
        self.root.mkdir()
        for system in self.SYSTEMS:
            artifact = self.artifact(system)
            artifact.mkdir()
            self.write(artifact, system)

    def write(self, artifact, system, **overrides):
        value = {"system": system, "tree": self.TREE, "attempt": self.ATTEMPT, **overrides}
        (artifact / "attestation.json").write_text(json.dumps(value))

    def gate(self):
        return subprocess.run(
            [sys.executable, "-B", str(Path(updater.__file__).resolve()),
             "verify-attestations", str(self.root), self.TREE, self.ATTEMPT],
            cwd=self.root, capture_output=True, text=True, check=False,
        )

    def assert_refused(self):
        result = self.gate()
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("PromptShelf update refused:", result.stderr)

    def artifact(self, system):
        return self.root / f"promptshelf-validated-2-{system}"

    def test_exact_three_attestations_allow_proposal(self):
        result = self.gate()
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_false_green_missing_macos_blocks_proposal(self):
        # Aggregate matrix success alone says nothing about an unallocated runner.
        artifact = self.artifact("aarch64-darwin")
        (artifact / "attestation.json").unlink()
        artifact.rmdir()
        self.assert_refused()

    def test_writer_cannot_reach_github_without_all_native_attestations(self):
        # Execute the writer's actual YAML literal shell block, without adding
        # PyYAML as a dependency to this standard-library-only test suite.
        repo = Path(__file__).resolve().parents[1]
        workflow = (repo / ".github/workflows/update-promptshelf.yml").read_text()
        match = re.search(
            r"(?m)^  propose:\n(?:(?:    .*|)\n)*?"
            r"      - name: Propose only the exact natively validated pin manifest\n"
            r"(?:        .*\n)*?        run: \|\n((?:          .*\n|\n)+)", workflow,
        )
        self.assertIsNotNone(match, "Could not locate the propose writer shell block")
        writer = textwrap.dedent(match.group(1))

        scratch = self.root.parent
        scripts = scratch / ".github/scripts"
        scripts.mkdir(parents=True)
        (scripts / "update-promptshelf.py").symlink_to(Path(updater.__file__).resolve())
        marker = scratch / "gh-called"
        gh = scratch / "gh"
        gh.write_text('#!/bin/sh\nprintf called > "$GH_MARKER"\nexit 99\n')
        gh.chmod(0o755)
        # No inherited credentials, real repository or GitHub access. The stub
        # terminates even a correctly validated proposal at its first API call.
        env = {
            "PATH": os.pathsep.join((str(scratch), str(Path(sys.executable).parent), os.defpath)),
            "HOME": str(scratch), "RUNNER_TEMP": str(scratch), "GH_MARKER": str(marker),
            "GITHUB_RUN_ATTEMPT": self.ATTEMPT, "GITHUB_REPOSITORY": "fixture/fixture",
            "VALIDATED_TREE": self.TREE, "BASE": self.TREE, "CANDIDATE": "{}",
        }

        def run_writer():
            return subprocess.run(["bash", "-c", writer], cwd=scratch, env=env,
                                  capture_output=True, text=True, check=False)

        # An absent macOS runner must block publication even if GitHub's
        # aggregate matrix conclusion allowed this writer step to start.
        macos = self.artifact("aarch64-darwin")
        (macos / "attestation.json").unlink()
        macos.rmdir()
        result = run_writer()
        self.assertFalse(marker.exists(), "Writer reached GitHub before native proof")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("PromptShelf update refused:", result.stderr)

        # A complete set reaches the stub, proving that the harness can
        # detect both the allowed path and a gate bypass.
        macos.mkdir()
        self.write(macos, "aarch64-darwin")
        result = run_writer()
        self.assertTrue(marker.exists(), result.stderr)
        self.assertEqual(result.returncode, 99, result.stderr)

    def test_missing_attestation_file_blocks_proposal(self):
        (self.artifact("aarch64-linux") / "attestation.json").unlink()
        self.assert_refused()

    def test_wrong_tree_blocks_proposal(self):
        self.write(self.artifact("aarch64-darwin"), "aarch64-darwin", tree="2" * 40)
        self.assert_refused()

    def test_stale_attempt_in_payload_blocks_proposal(self):
        self.write(self.artifact("aarch64-darwin"), "aarch64-darwin", attempt="1")
        self.assert_refused()

    def test_stale_attempt_artifact_blocks_proposal(self):
        self.artifact("aarch64-darwin").rename(self.root / "promptshelf-validated-1-aarch64-darwin")
        self.assert_refused()

    def test_duplicate_platform_artifact_blocks_proposal(self):
        duplicate = self.root / "promptshelf-validated-2-aarch64-darwin-copy"
        duplicate.mkdir()
        self.write(duplicate, "aarch64-darwin")
        self.assert_refused()

    def test_swapped_artifacts_block_proposal(self):
        self.write(self.artifact("aarch64-darwin"), "aarch64-linux")
        self.write(self.artifact("aarch64-linux"), "aarch64-darwin")
        self.assert_refused()

    def test_duplicate_attestation_fields_block_proposal(self):
        path = self.artifact("aarch64-darwin") / "attestation.json"
        path.write_text(path.read_text().replace('"system":', '"system":"aarch64-linux", "system":'))
        self.assert_refused()

    def test_symlink_attestation_blocks_proposal(self):
        path = self.artifact("aarch64-darwin") / "attestation.json"
        target = self.root.parent / (self.root.name + "-target.json")
        self.addCleanup(target.unlink, missing_ok=True)
        path.rename(target)
        path.symlink_to(target)
        self.assert_refused()


if __name__ == "__main__":
    unittest.main()
