"""Exercise the doctor helper through its CLI using only isolated fixtures."""
import json
import os
from pathlib import Path
import plistlib
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[1] / 'scripts' / 'firefox-doctor.py'
PRIVATE = 'PRIVATE-DO-NOT-PRINT'


class FirefoxDoctorTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.home = Path(self.temp.name)
        self.root = self.home / 'Library/Application Support/Firefox'
        self.profile = self.root / 'Profiles/default'
        self.profile.mkdir(parents=True)
        self.policy = self.home / 'policy.plist'
        self.expected = {'EnterprisePoliciesEnabled': True, 'RequestedLocales': ['nl', 'en-US'],
                         'Preferences': {'spellchecker.dictionary': {'Value': 'nl,en-US'},
                                         'layout.spellcheckDefault': {'Value': 1}},
                         'ExtensionSettings': {key: {'installation_mode': 'normal_installed'} for key in
                             ['langpack-nl@firefox.mozilla.org', 'nl-NL@dictionaries.addons.mozilla.org',
                              'uBlock0@raymondhill.net', 'sponsorBlocker@ajay.app']}}
        self.policy.write_bytes(plistlib.dumps({**self.expected, 'unrelated': PRIVATE}))
        (self.root / 'profiles.ini').write_text('[Profile0]\nIsRelative=1\nPath=Profiles/default\nDefault=1\n')
        (self.profile / 'prefs.js').write_text('user_pref("spellchecker.dictionary", "nl,en-US");\n'
                                                'user_pref("layout.spellcheckDefault", 0);\n'
                                                f'user_pref("private.example", "{PRIVATE}");\n')
        (self.profile / 'extensions.json').write_text(json.dumps({'addons': [
            {'id': 'langpack-nl@firefox.mozilla.org', 'active': True, 'sourceURI': PRIVATE},
            {'id': 'uBlock0@raymondhill.net', 'active': False, 'userDisabled': True},
            {'id': 'sponsorBlocker@ajay.app', 'active': False},
            {'id': PRIVATE, 'active': True}]}))

    def run_cli(self):
        result = subprocess.run([sys.executable, str(SCRIPT), '--home', str(self.home),
                                 '--policy-plist', str(self.policy)], input=json.dumps(self.expected),
                                text=True, capture_output=True, check=True)
        self.assertNotIn(PRIVATE, result.stdout + result.stderr)
        self.assertNotIn(str(self.home), result.stdout + result.stderr)
        return result.stdout

    def test_saved_statuses_and_policy(self):
        before = {path: path.read_bytes() for path in self.home.rglob('*') if path.is_file()}
        output = self.run_cli()
        self.assertIn('policy groups match macOS preferences (not runtime status)', output)
        self.assertIn('managed default profile selected', output)
        self.assertIn('dictionary selection matches', output)
        self.assertIn('WARN  Firefox spellcheck setting differs', output)
        self.assertIn('WARN  Firefox requested locales not recorded', output)
        self.assertIn('Dutch language pack recorded active', output)
        self.assertIn('Dutch dictionary not recorded', output)
        self.assertIn('uBlock Origin recorded disabled', output)
        self.assertIn('SponsorBlock recorded installed but not active', output)
        self.assertIn('INFO  Firefox live policy/add-on state not checked; see about:policies and about:addons', output)
        self.assertEqual(before, {path: path.read_bytes() for path in self.home.rglob('*') if path.is_file()})

    def test_missing_default_spellcheck_is_informational(self):
        (self.profile / 'prefs.js').write_text('user_pref("spellchecker.dictionary", "nl,en-US");\n')
        output = self.run_cli()
        self.assertIn('INFO  Firefox spellcheck setting not recorded in prefs.js; requested value matches Firefox default', output)
        self.assertNotIn('WARN  Firefox spellcheck setting', output)

    def test_missing_nondefault_spellcheck_is_warning(self):
        self.expected['Preferences']['layout.spellcheckDefault']['Value'] = 2
        self.policy.write_bytes(plistlib.dumps(self.expected))
        (self.profile / 'prefs.js').write_text('user_pref("spellchecker.dictionary", "nl,en-US");\n')
        output = self.run_cli()
        self.assertIn('WARN  Firefox spellcheck setting not recorded in prefs.js', output)

    def test_unavailable_policy_and_mismatched_profile(self):
        self.policy.write_bytes(b'broken')
        (self.root / 'profiles.ini').write_text(f'[Profile0]\nIsRelative=1\nPath={PRIVATE}\nDefault=1\n')
        output = self.run_cli()
        self.assertIn('policy preferences unavailable', output)
        self.assertIn('no profile data inspected', output)
        self.assertNotIn('uBlock Origin', output)

    def test_differing_policy_and_missing_cache(self):
        self.policy.write_bytes(plistlib.dumps({'EnterprisePoliciesEnabled': False}))
        (self.profile / 'extensions.json').unlink()
        output = self.run_cli()
        self.assertIn('4 declared policy groups differ', output)
        self.assertIn('add-on inventory unavailable', output)

    def test_symlink_and_non_regular_metadata(self):
        external = self.home / 'external'
        external.write_text(PRIVATE)
        prefs = self.profile / 'prefs.js'
        prefs.unlink()
        prefs.symlink_to(external)
        cache = self.profile / 'extensions.json'
        cache.unlink()
        os.mkfifo(cache)
        output = self.run_cli()
        self.assertIn('stored language/spelling preferences unavailable', output)
        self.assertIn('add-on inventory unavailable', output)

    def test_oversized_metadata(self):
        for name, size in [('prefs.js', 16 * 1024 * 1024), ('extensions.json', 32 * 1024 * 1024)]:
            with (self.profile / name).open('wb') as file:
                file.truncate(size + 1)
        output = self.run_cli()
        self.assertIn('stored language/spelling preferences unavailable', output)
        self.assertIn('add-on inventory unavailable', output)

    def test_profile_symlink_escape(self):
        profiles = self.root / 'Profiles'
        external = self.home / 'external-profiles'
        profiles.rename(external)
        profiles.symlink_to(external, target_is_directory=True)
        output = self.run_cli()
        self.assertIn('no profile data inspected', output)
        self.assertNotIn('uBlock Origin', output)
        profiles.unlink()
        external.rename(profiles)
        external_root = self.home / 'external-root'
        self.root.rename(external_root)
        self.root.symlink_to(external_root, target_is_directory=True)
        self.assertIn('no profile data inspected', self.run_cli())

    def test_unknown_declared_addons_aggregate(self):
        self.expected['ExtensionSettings'][PRIVATE] = {'installation_mode': 'normal_installed'}
        self.expected['ExtensionSettings']['second-private-id'] = {'installation_mode': 'normal_installed'}
        output = self.run_cli()
        self.assertIn('2 other declared add-ons: 1 active, 0 disabled, 0 inactive, 1 missing', output)
        self.assertNotIn('second-private-id', output)

    def test_malformed_cache(self):
        (self.profile / 'extensions.json').write_text('{')
        self.assertIn('add-on inventory unavailable', self.run_cli())


if __name__ == '__main__':
    unittest.main()
