"""Offline regression tests for download checks; no browser or network."""
import hashlib
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
import zipfile


spec = importlib.util.spec_from_file_location(
    "check_firefox_addons", Path(__file__).resolve().parents[1] / "scripts" / "check-firefox-addons.py"
)
addons = importlib.util.module_from_spec(spec)
spec.loader.exec_module(addons)


class AddonTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.xpi = Path(directory.name) / "addon.xpi"
        self.id = "test@example.invalid"
        self.slug = "test-addon"
        self.manifest = {
            "version": "1.2",
            "browser_specific_settings": {
                "gecko": {"id": self.id, "strict_min_version": "140.0"}
            },
        }
        self.metadata = {
            "guid": self.id, "slug": self.slug, "type": "extension",
            "current_version": {
                "version": "1.2",
                "compatibility": {"firefox": {"min": "140.0", "max": "*"}},
                "file": {},
            },
        }

    def write_xpi(self, *, signed=True, files=None):
        with zipfile.ZipFile(self.xpi, "w") as archive:
            archive.writestr("manifest.json", json.dumps(self.manifest))
            if signed:
                archive.writestr("META-INF/mozilla.rsa", "test signature metadata")
            for name, value in (files or {}).items():
                archive.writestr(name, value)
        self.metadata["current_version"]["file"]["hash"] = (
            "sha256:" + hashlib.sha256(self.xpi.read_bytes()).hexdigest()
        )

    def validate(self):
        return addons.validate("153.9.0", self.id, self.slug, self.metadata, self.xpi)

    def test_valid(self):
        self.write_xpi()
        self.assertEqual(self.validate(), "1.2")

    def test_wrong_hash(self):
        self.write_xpi()
        self.metadata["current_version"]["file"]["hash"] = "sha256:bad"
        with self.assertRaisesRegex(ValueError, "hash"):
            self.validate()

    def test_wrong_amo_identity(self):
        self.write_xpi()
        self.metadata["guid"] = "wrong"
        with self.assertRaisesRegex(ValueError, "identity"):
            self.validate()

    def test_wrong_manifest_id(self):
        self.manifest["browser_specific_settings"]["gecko"]["id"] = "wrong"
        self.write_xpi()
        with self.assertRaisesRegex(ValueError, "manifest add-on ID"):
            self.validate()

    def test_incompatible_amo_release(self):
        self.write_xpi()
        self.metadata["current_version"]["compatibility"]["firefox"]["min"] = "154.0"
        with self.assertRaisesRegex(ValueError, "incompatible"):
            self.validate()

    def test_incompatible_manifest(self):
        self.manifest["browser_specific_settings"]["gecko"]["strict_max_version"] = "152.*"
        self.write_xpi()
        with self.assertRaisesRegex(ValueError, "manifest excludes"):
            self.validate()

    def test_unsigned(self):
        self.write_xpi(signed=False)
        with self.assertRaisesRegex(ValueError, "signing metadata"):
            self.validate()

    def test_dictionary_file_pair(self):
        self.id = self.metadata["guid"] = addons.DUTCH_ID
        self.manifest["browser_specific_settings"]["gecko"]["id"] = self.id
        self.metadata["type"] = "dictionary"
        self.manifest["dictionaries"] = {"nl": "dictionaries/nl.dic"}
        self.write_xpi(files={"dictionaries/nl.dic": "1\nwoord"})
        with self.assertRaises(KeyError):
            self.validate()
        self.write_xpi(files={"dictionaries/nl.dic": "1\nwoord", "dictionaries/nl.aff": "SET UTF-8"})
        self.assertEqual(self.validate(), "1.2")

    def test_language_pack(self):
        self.manifest["browser_specific_settings"]["gecko"]["id"] = addons.LANGPACK_ID
        self.manifest["langpack_id"] = "nl"
        self.manifest["languages"] = {"nl": {}}
        self.write_xpi()
        checksum = hashlib.sha512(self.xpi.read_bytes()).hexdigest()
        checksums = checksum + "  linux-x86_64/xpi/nl.xpi"
        self.assertEqual(addons.validate_language_pack("153.9.0", checksums, self.xpi), "1.2")
        with self.assertRaisesRegex(ValueError, "release hash"):
            addons.validate_language_pack("153.9.0", checksums.replace(checksum, "0" * 128), self.xpi)
        with self.assertRaisesRegex(ValueError, "release checksum"):
            addons.validate_language_pack("153.9.0", "", self.xpi)

    def test_version_bounds(self):
        self.assertTrue(addons.compatible("153.9.0", "153.0", "153.*"))
        self.assertFalse(addons.compatible("153.9.0", "154.0", "*"))
        self.assertFalse(addons.compatible("153.9.0", "1.0", "152.*"))


if __name__ == "__main__":
    unittest.main()
