#!/usr/bin/env python3
"""Offline regression tests for the stable-release pin updater."""

import base64
import importlib.util
import json
from pathlib import Path
import tempfile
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


if __name__ == "__main__":
    unittest.main()
