#!/usr/bin/env python3
"""Read only Firefox policy/profile metadata; never display browsing data."""
import argparse
import configparser
import json
import os
from pathlib import Path
import plistlib
import re
import subprocess
import stat
import sys

# Only declared public add-ons get per-item output; never enumerate undeclared
# add-ons, their metadata, paths, URLs, sync identifiers, or profile contents.
PUBLIC_ADDONS = {
    'langpack-nl@firefox.mozilla.org': 'Dutch language pack',
    'nl-NL@dictionaries.addons.mozilla.org': 'Dutch dictionary',
    'uBlock0@raymondhill.net': 'uBlock Origin',
    '{d634138d-c276-4fc8-924b-40a0ea21d284}': '1Password',
    'ATBC@EasonWong': 'Adaptive Tab Bar Color',
    'sponsorBlocker@ajay.app': 'SponsorBlock',
    'gdpr@cavi.au.dk': 'Consent-O-Matic',
    'deArrow@ajay.app': 'DeArrow',
    'browser-companion@refine.sh': 'Refine',
    '{116f2aed-395e-42cd-8bf1-1b221519911d}': 'Free Game Claimer',
}


def report(level, message):
    print(f'{level:5} Firefox {message}')


def read_policy(path):
    if path is not None:
        return plistlib.loads(path.read_bytes())
    result = subprocess.run(['/usr/bin/defaults', 'export', 'org.mozilla.firefox', '-'],
                            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                            timeout=10, check=True)
    return plistlib.loads(result.stdout)


def compare_policy(expected, path):
    try:
        actual = read_policy(path)
        if not isinstance(actual, dict):
            raise ValueError('invalid defaults')
    except (OSError, ValueError, plistlib.InvalidFileException, subprocess.SubprocessError):
        report('WARN', 'policy preferences unavailable; use about:policies after launching')
        return
    mismatches = [key for key, value in expected.items() if actual.get(key) != value]
    if mismatches:
        # Do not print policy values (some may be personal).
        report('WARN', f'{len(mismatches)} declared policy groups differ in macOS preferences')
    else:
        report('OK', 'declared policy groups match macOS preferences (not runtime status)')


def read_metadata(path, limit, allow_store_link=False):
    """Never traverse a profile metadata symlink or block on a FIFO/device."""
    if allow_store_link and path.is_symlink():
        path = path.resolve(strict=True)
        if not path.is_relative_to(Path('/nix/store')):
            raise ValueError('unexpected registry link')
    before = path.lstat()
    if not stat.S_ISREG(before.st_mode) or before.st_size > limit:
        raise ValueError('invalid metadata file')
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, 'rb') as file:
        info = os.fstat(file.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_size > limit:
            raise ValueError('invalid metadata file')
        data = file.read(limit + 1)
        if len(data) > limit:
            raise ValueError('oversized metadata')
        return data.decode('utf-8')


def selected_profile(root, home):
    parser = configparser.ConfigParser(interpolation=None)
    try:
        # Reject redirected profile roots (including a symlink ancestor).
        if root.resolve(strict=True) != home.resolve(strict=True) / 'Library/Application Support/Firefox':
            return None
        if (root / 'Profiles').is_symlink():
            return None
        parser.read_string(read_metadata(root / 'profiles.ini', 1024 * 1024, allow_store_link=True))
        defaults = [parser[section] for section in parser.sections()
                    if section.startswith('Profile') and parser[section].get('Default') == '1']
        if (len(defaults) == 1 and defaults[0].get('IsRelative') == '1'
                and defaults[0].get('Path') == 'Profiles/default'):
            profile = root / 'Profiles/default'
            if profile.is_dir() and not profile.is_symlink():
                return profile
    except (OSError, UnicodeError, ValueError, RuntimeError, configparser.Error):
        pass
    return None


def inspect_preferences(profile, expected):
    preferences = expected.get('Preferences', {})
    checks = {key: preferences[key]['Value'] for key in
              ('spellchecker.dictionary', 'layout.spellcheckDefault')
              if isinstance(preferences.get(key), dict) and 'Value' in preferences[key]}
    locales = expected.get('RequestedLocales')
    if isinstance(locales, list) and all(isinstance(item, str) for item in locales):
        checks['intl.locale.requested'] = ','.join(locales)
    if not checks:
        return
    found = {}
    # Iterate stored preferences without collecting any unrelated preference.
    pattern = re.compile(r'^user_pref\(("(?:[^"\\]|\\.)*"),\s*(.*?)\);\s*$')
    try:
        for line in read_metadata(profile / 'prefs.js', 16 * 1024 * 1024).splitlines():
            match = pattern.match(line)
            if match is None:
                continue
            key = json.loads(match[1])
            if key in checks:
                try:
                    found[key] = json.loads(match[2])
                except ValueError:
                    continue
    except (OSError, UnicodeError, ValueError):
        report('WARN', 'stored language/spelling preferences unavailable')
        return
    for key, label in [('spellchecker.dictionary', 'dictionary selection'),
                       ('layout.spellcheckDefault', 'spellcheck setting'),
                       ('intl.locale.requested', 'requested locales')]:
        if key not in checks:
            continue
        if key not in found:
            if key == 'layout.spellcheckDefault' and checks[key] == 1:
                # Firefox's built-in default is 1 (multi-line controls).
                # A default-valued user preference may not be saved to prefs.js.
                report('INFO', 'spellcheck setting not recorded in prefs.js; requested value matches '
                       'Firefox default (not runtime status)')
            else:
                report('WARN', f'{label} not recorded in prefs.js; policy may still apply')
        elif found[key] == checks[key]:
            report('OK', f'{label} matches stored preferences')
        else:
            report('WARN', f'{label} differs in stored preferences')


def inspect_addons(profile, expected):
    settings = expected.get('ExtensionSettings', {})
    if not isinstance(settings, dict):
        return
    requested = [key for key in PUBLIC_ADDONS if key in settings]
    unlabelled = [key for key in settings if key not in PUBLIC_ADDONS and key != '*']
    if not requested and not unlabelled:
        return
    try:
        data = json.loads(read_metadata(profile / 'extensions.json', 32 * 1024 * 1024))
        addons = data['addons']
        if not isinstance(addons, list):
            raise ValueError('invalid add-on cache')
    except (OSError, UnicodeError, ValueError, TypeError, KeyError):
        report('WARN', 'add-on inventory unavailable; open Firefox and check about:addons')
        return
    # The cache can contain other profiles/scopes and private add-ons. Ignore
    # all unknown IDs and never print names, locations, versions or URLs.
    inventory = {key: [] for key in requested + unlabelled}
    for item in addons:
        if isinstance(item, dict) and isinstance(item.get('id'), str) and item['id'] in inventory:
            inventory[item['id']].append(item)
    def status(entries):
        if not entries:
            return 'missing'
        if any(item.get('active') is True and not any(item.get(flag) is True for flag in
               ('userDisabled', 'appDisabled', 'softDisabled')) for item in entries):
            return 'active'
        if any(any(item.get(flag) is True for flag in ('userDisabled', 'appDisabled', 'softDisabled'))
               for item in entries):
            return 'disabled'
        return 'inactive'

    for key in requested:
        label = PUBLIC_ADDONS[key]
        state = status(inventory[key])
        if state == 'missing':
            report('WARN', f'{label} not recorded in profile add-on cache')
        elif state == 'active':
            report('OK', f'{label} recorded active (last saved state)')
        elif state == 'disabled':
            report('WARN', f'{label} recorded disabled (last saved state)')
        else:
            report('WARN', f'{label} recorded installed but not active (last saved state)')
    if unlabelled:
        states = [status(inventory[key]) for key in unlabelled]
        level = 'OK' if all(state == 'active' for state in states) else 'WARN'
        summary = ', '.join(f'{states.count(state)} {state}' for state in
                            ('active', 'disabled', 'inactive', 'missing'))
        report(level, f'{len(unlabelled)} other declared add-ons: {summary} (last saved state)')


def check(home, expected, policy_plist=None):
    compare_policy(expected, policy_plist)
    root = home / 'Library/Application Support/Firefox'
    profile = selected_profile(root, home)
    if profile is None:
        report('WARN', 'managed default profile not available or not selected in profiles.ini; no profile data inspected')
        return
    report('OK', 'managed default profile selected in profiles.ini (not running profile)')
    inspect_preferences(profile, expected)
    inspect_addons(profile, expected)
    report('INFO', 'live policy/add-on state not checked; see about:policies and about:addons')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--home', type=Path, required=True)
    parser.add_argument('--policy-plist', type=Path, help='explicit policy fixture; otherwise use macOS defaults')
    args = parser.parse_args()
    try:
        expected = json.load(sys.stdin)
        if not isinstance(expected, dict):
            raise ValueError('invalid policy')
    except (ValueError, TypeError):
        report('WARN', 'expected policy unavailable')
        return 1
    check(args.home, expected, args.policy_plist)
    return 0


if __name__ == '__main__':
    sys.exit(main())
